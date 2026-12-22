package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
