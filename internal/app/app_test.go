package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFocusCycle(t *testing.T) {
	room := newRoom("123456")
	got := room.cycle()
	want := []string{"pomodoro", "short", "pomodoro", "short", "pomodoro", "short", "pomodoro", "long"}
	if len(got) != len(want) {
		t.Fatalf("cycle length = %d, want %d", len(got), len(want))
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("cycle[%d] = %q, want %q", index, got[index], want[index])
		}
	}
}

func TestRoomGoToResetsTimerAndCapturesFocusCohort(t *testing.T) {
	room := newRoom("123456")
	room.Members["one"] = &Member{ID: "one", UID: "profile-one"}
	room.Members["two"] = &Member{ID: "two", UID: "profile-two"}
	room.Running = true
	room.goTo(0, 1_000)
	if room.EndAt != 1_501_000 {
		t.Fatalf("focus end = %d, want 1501000", room.EndAt)
	}
	if len(room.FocusParticipants) != 2 {
		t.Fatalf("focus cohort size = %d, want 2", len(room.FocusParticipants))
	}
	room.goTo(1, 2_000)
	if room.mode() != "short" {
		t.Fatalf("mode after switching = %q, want short", room.mode())
	}
	if len(room.FocusParticipants) != 0 {
		t.Fatalf("break session should not retain focus cohort")
	}
}

func TestCreditStreakAndSameDaySessions(t *testing.T) {
	application, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()

	application.mu.Lock()
	application.creditLocked("user-a", 25, "2026-12-20")
	application.creditLocked("user-a", 25, "2026-12-20")
	application.creditLocked("user-a", 25, "2026-12-21")
	entry := application.users["user-a"]
	application.mu.Unlock()

	if entry.Streak != 2 || entry.Longest != 2 {
		t.Fatalf("streak/longest = %d/%d, want 2/2", entry.Streak, entry.Longest)
	}
	if entry.Days["2026-12-20"] != 50 || entry.Counts["2026-12-20"] != 2 {
		t.Fatalf("same-day totals = %d minutes / %d sessions, want 50 / 2", entry.Days["2026-12-20"], entry.Counts["2026-12-20"])
	}
}

func TestRoomCreationJoinAndHostAuthorization(t *testing.T) {
	application, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	created := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms", map[string]any{})
	pin, ok := created["pin"].(string)
	if !ok || len(pin) != 6 {
		t.Fatalf("created room pin = %#v", created["pin"])
	}
	joined := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/join", map[string]any{"uid": "test-profile", "name": "Test Pilot"})
	memberID, ok := joined["member_id"].(string)
	if !ok || memberID == "" {
		t.Fatalf("join response missing member ID: %#v", joined)
	}

	started := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/timer", map[string]any{"member_id": memberID, "action": "start"})
	if started["running"] != true {
		t.Fatalf("host was not able to start timer: %#v", started)
	}

	requestBody, _ := json.Marshal(map[string]any{"member_id": "not-the-host", "action": "pause"})
	response, err := server.Client().Post(server.URL+"/api/rooms/"+pin+"/timer", "application/json", bytes.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown member status = %d, want %d", response.StatusCode, http.StatusUnauthorized)
	}

	health, err := server.Client().Get(server.URL + "/api/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer health.Body.Close()
	if health.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want 200", health.StatusCode)
	}
}

func TestJoinCollapsesDuplicateMembershipsForSameProfile(t *testing.T) {
	application, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	created := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms", map[string]any{})
	pin := created["pin"].(string)
	application.mu.Lock()
	room := application.rooms[pin]
	room.Members["old-tab-one"] = &Member{ID: "old-tab-one", UID: "same-profile", Name: "Guest", LastSeen: time.Now()}
	room.Members["old-tab-two"] = &Member{ID: "old-tab-two", UID: "same-profile", Name: "Guest", LastSeen: time.Now()}
	room.Host = "old-tab-two"
	application.mu.Unlock()

	joined := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/join", map[string]any{"uid": "same-profile", "name": "Arkan"})
	memberID := joined["member_id"].(string)
	state := joined["state"].(map[string]any)
	members := state["members"].([]any)
	if len(members) != 1 {
		t.Fatalf("room has %d members after cleanup, want 1", len(members))
	}
	if state["host"] != memberID {
		t.Fatalf("host = %v, want surviving member %v", state["host"], memberID)
	}
}

func TestSendingChatDoesNotCreateAnotherRoomMember(t *testing.T) {
	application, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	created := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms", map[string]any{})
	pin := created["pin"].(string)
	joined := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/join", map[string]any{"uid": "chat-profile", "name": "Chat User"})
	memberID := joined["member_id"].(string)

	snapshot := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/chat", map[string]any{"member_id": memberID, "text": "Hello study room"})
	members := snapshot["members"].([]any)
	if len(members) != 1 {
		t.Fatalf("chat created extra room members: got %d, want 1", len(members))
	}
	chat := snapshot["chat"].([]any)
	if len(chat) != 1 {
		t.Fatalf("chat message count = %d, want 1", len(chat))
	}
}

func TestHomeAndAssetsServeCurrentLightFrontend(t *testing.T) {
	application, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	home, err := server.Client().Get(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer home.Body.Close()
	if home.StatusCode != http.StatusOK {
		t.Fatalf("home status = %d, want 200", home.StatusCode)
	}
	if got := home.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("home unexpectedly returned precompressed content without negotiation: %q", got)
	}
	homeBody, err := io.ReadAll(home.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(homeBody), "Octo-Goggles — Focus, together.") ||
		!strings.Contains(string(homeBody), "/assets/app.js") {
		t.Fatal("home did not serve the current frontend shell")
	}

	styles, err := server.Client().Get(server.URL + "/assets/styles.css")
	if err != nil {
		t.Fatal(err)
	}
	defer styles.Body.Close()
	stylesBody, err := io.ReadAll(styles.Body)
	if err != nil {
		t.Fatal(err)
	}
	css := string(stylesBody)
	if !strings.Contains(css, "color-scheme: light") {
		t.Fatal("current light-only stylesheet was not served")
	}
	if strings.Contains(css, "prefers-color-scheme: dark") {
		t.Fatal("stylesheet must not enable a dark system theme")
	}

	script, err := server.Client().Get(server.URL + "/assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	defer script.Body.Close()
	scriptBody, err := io.ReadAll(script.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(scriptBody), "make it yours") && !strings.Contains(string(scriptBody), "octo.settings.v2") {
		t.Fatal("current application JavaScript was not served")
	}
}

func performJSON(t *testing.T, client *http.Client, method, url string, payload any) map[string]any {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		t.Fatalf("%s %s returned %s", method, url, response.Status)
	}
	var result map[string]any
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestTimerConfigValidation(t *testing.T) {
	room := newRoom("123456")
	err := applyTimerAction(room, timerRequest{Action: "config", Config: TimerConfig{Pomodoro: 0, Short: 5, Long: 15, Every: 4}}, time.Now().UnixMilli())
	if err == nil {
		t.Fatal("expected invalid duration to be rejected")
	}
}

func TestRepeatedJoinReusesMembershipForSameProfile(t *testing.T) {
	application, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	created := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms", map[string]any{})
	pin := created["pin"].(string)
	payload := map[string]any{"uid": "stable-browser-profile", "name": "Same Person"}
	first := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/join", payload)
	second := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/join", payload)

	if first["member_id"] != second["member_id"] {
		t.Fatalf("repeated join created a second membership: %v != %v", first["member_id"], second["member_id"])
	}
	state, ok := second["state"].(map[string]any)
	if !ok {
		t.Fatalf("join response has no room state: %#v", second)
	}
	members, ok := state["members"].([]any)
	if !ok || len(members) != 1 {
		t.Fatalf("room has %d members after repeated join, want exactly one", len(members))
	}
}

func TestLeaveRoomRemovesMemberAndTransfersHost(t *testing.T) {
	application, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	server := httptest.NewServer(application.Handler())
	defer server.Close()

	created := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms", map[string]any{})
	pin := created["pin"].(string)
	first := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/join", map[string]any{"uid": "first-profile", "name": "First"})
	second := performJSON(t, server.Client(), http.MethodPost, server.URL+"/api/rooms/"+pin+"/join", map[string]any{"uid": "second-profile", "name": "Second"})
	firstID := first["member_id"].(string)
	secondID := second["member_id"].(string)

	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/rooms/"+pin+"/members/"+firstID+"/leave", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("leave status = %d, want 200", response.StatusCode)
	}
	state := performJSON(t, server.Client(), http.MethodGet, server.URL+"/api/rooms/"+pin, map[string]any{})
	members := state["members"].([]any)
	if len(members) != 1 {
		t.Fatalf("room has %d members after leave, want 1", len(members))
	}
	if state["host"] != secondID {
		t.Fatalf("host after original host leaves = %v, want %v", state["host"], secondID)
	}
}
