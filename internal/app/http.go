package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var errBadJSON = errors.New("invalid JSON request body")

func decodeJSON(r *http.Request, target any) error {
	if r.ContentLength > 16<<10 {
		return errBadJSON
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	if err := decoder.Decode(target); err != nil {
		return errBadJSON
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errBadJSON
	}
	return nil
}

func pathValue(r *http.Request, key string) string {
	return strings.TrimSpace(r.PathValue(key))
}

func (s *Server) roomLocked(pin string) *Room {
	return s.rooms[pin]
}

func (s *Server) handleCreateRoom(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for attempts := 0; attempts < 20; attempts++ {
		pin, err := randomPIN()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not generate room code"})
			return
		}
		if _, exists := s.rooms[pin]; !exists {
			s.rooms[pin] = newRoom(pin)
			writeJSON(w, http.StatusCreated, map[string]string{"pin": pin})
			return
		}
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "could not allocate a room"})
}

func (s *Server) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	room := s.roomLocked(pathValue(r, "pin"))
	if room == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "room not found"})
		return
	}
	writeJSON(w, http.StatusOK, s.snapshotLocked(room))
}

type joinRequest struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
}

func (s *Server) handleJoinRoom(w http.ResponseWriter, r *http.Request) {
	var request joinRequest
	if decodeJSON(r, &request) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send a valid JSON object"})
		return
	}
	request.UID = strings.TrimSpace(request.UID)
	request.Name = cleanText(request.Name, 20)
	if request.UID == "" || len(request.UID) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a profile ID is required"})
		return
	}
	if request.Name == "" {
		request.Name = "Guest"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	room := s.roomLocked(pathValue(r, "pin"))
	if room == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "room not found"})
		return
	}
	profile := s.userLocked(request.UID)
	profile.Name = request.Name
	now := time.Now()

	// Reuse the existing membership for this browser profile. A page refresh,
	// EventSource reconnect, or repeated join request must not create another
	// visible "Guest" in the room.
	var memberID string
	removedHost := false
	for id, existing := range room.Members {
		if existing.UID != request.UID {
			continue
		}
		if memberID == "" {
			memberID = id
			existing.Name = request.Name
			existing.LastSeen = now
			continue
		}
		if room.Host == id {
			removedHost = true
		}
		delete(room.Members, id)
	}
	if memberID == "" {
		var err error
		memberID, err = randomHex(12)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create room membership"})
			return
		}
		room.Members[memberID] = &Member{ID: memberID, UID: request.UID, Name: request.Name, LastSeen: now}
	}
	if removedHost {
		room.Host = memberID
	}
	if room.Host == "" {
		room.Host = memberID
	}
	room.EmptySince = time.Time{}
	if err := s.saveUsersLocked(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save profile"})
		return
	}
	s.publishLocked(room)
	writeJSON(w, http.StatusCreated, map[string]any{
		"member_id": memberID,
		"state":     s.snapshotLocked(room),
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	pin := pathValue(r, "pin")
	subscriber := make(chan struct{}, 1)
	s.mu.Lock()
	room := s.roomLocked(pin)
	if room == nil {
		s.mu.Unlock()
		http.Error(w, "room not found", http.StatusNotFound)
		return
	}
	room.Subscribers[subscriber] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if active := s.roomLocked(pin); active != nil {
			delete(active.Subscribers, subscriber)
		}
		s.mu.Unlock()
	}()

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	writeState := func() bool {
		s.mu.Lock()
		active := s.roomLocked(pin)
		if active == nil {
			s.mu.Unlock()
			return false
		}
		state := s.snapshotLocked(active)
		s.mu.Unlock()
		data, err := json.Marshal(state)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !writeState() {
		return
	}
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-subscriber:
			if !writeState() {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) withMember(w http.ResponseWriter, r *http.Request, action func(*Room, *Member)) {
	pin := pathValue(r, "pin")
	memberID := pathValue(r, "memberID")
	s.mu.Lock()
	defer s.mu.Unlock()
	room := s.roomLocked(pin)
	if room == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "room not found"})
		return
	}
	member := room.Members[memberID]
	if member == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "room membership expired; rejoin the room"})
		return
	}
	member.LastSeen = time.Now()
	action(room, member)
}

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	s.withMember(w, r, func(room *Room, _ *Member) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
}

func (s *Server) handleLeaveRoom(w http.ResponseWriter, r *http.Request) {
	pin := pathValue(r, "pin")
	memberID := pathValue(r, "memberID")
	s.mu.Lock()
	defer s.mu.Unlock()
	room := s.roomLocked(pin)
	if room == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "room not found"})
		return
	}
	if room.Members[memberID] == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	delete(room.Members, memberID)
	if room.Host == memberID {
		room.Host = ""
		for id := range room.Members {
			room.Host = id
			break
		}
	}
	if len(room.Members) == 0 {
		room.EmptySince = time.Now()
	}
	s.publishLocked(room)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type textRequest struct {
	Text string `json:"text"`
}

func (s *Server) handleTask(w http.ResponseWriter, r *http.Request) {
	var request textRequest
	if decodeJSON(r, &request) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send a valid JSON object"})
		return
	}
	s.withMember(w, r, func(room *Room, member *Member) {
		member.Task = cleanText(request.Text, 80)
		s.publishLocked(room)
		writeJSON(w, http.StatusOK, s.snapshotLocked(room))
	})
}

type nameRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleName(w http.ResponseWriter, r *http.Request) {
	var request nameRequest
	if decodeJSON(r, &request) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send a valid JSON object"})
		return
	}
	name := cleanText(request.Name, 20)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name cannot be empty"})
		return
	}
	s.withMember(w, r, func(room *Room, member *Member) {
		member.Name = name
		s.userLocked(member.UID).Name = name
		if err := s.saveUsersLocked(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save profile"})
			return
		}
		s.publishLocked(room)
		writeJSON(w, http.StatusOK, s.snapshotLocked(room))
	})
}

type chatRequest struct {
	MemberID string `json:"member_id"`
	Text     string `json:"text"`
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	var request chatRequest
	if decodeJSON(r, &request) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send a valid JSON object"})
		return
	}
	text := cleanText(request.Text, 200)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message cannot be empty"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	room := s.roomLocked(pathValue(r, "pin"))
	if room == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "room not found"})
		return
	}
	member := room.Members[request.MemberID]
	if member == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "room membership expired; rejoin the room"})
		return
	}
	now := time.Now()
	if !member.LastChat.IsZero() && now.Sub(member.LastChat) < 5*time.Second {
		remaining := 5 - now.Sub(member.LastChat).Seconds()
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "slow down before sending another message", "wait": remaining})
		return
	}
	member.LastChat = now
	member.LastSeen = now
	room.Chat = append(room.Chat, ChatMessage{ID: member.ID, Name: member.Name, Text: text, At: now.UnixMilli()})
	if len(room.Chat) > 50 {
		room.Chat = append([]ChatMessage(nil), room.Chat[len(room.Chat)-50:]...)
	}
	s.publishLocked(room)
	writeJSON(w, http.StatusCreated, s.snapshotLocked(room))
}

type timerRequest struct {
	MemberID string      `json:"member_id"`
	Action   string      `json:"action"`
	Mode     string      `json:"mode"`
	Config   TimerConfig `json:"config"`
}

func (s *Server) handleTimer(w http.ResponseWriter, r *http.Request) {
	var request timerRequest
	if decodeJSON(r, &request) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send a valid JSON object"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	room := s.roomLocked(pathValue(r, "pin"))
	if room == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "room not found"})
		return
	}
	member := room.Members[request.MemberID]
	if member == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "room membership expired; rejoin the room"})
		return
	}
	member.LastSeen = time.Now()
	if member.ID != room.Host {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the room host can control the shared timer"})
		return
	}
	if err := applyTimerAction(room, request, time.Now().UnixMilli()); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.publishLocked(room)
	writeJSON(w, http.StatusOK, s.snapshotLocked(room))
}

func applyTimerAction(room *Room, request timerRequest, now int64) error {
	switch request.Action {
	case "start":
		if !room.Running {
			if room.mode() == "pomodoro" && len(room.FocusParticipants) == 0 {
				room.captureParticipants()
			}
			room.Running = true
			room.EndAt = now + room.Remaining
		}
	case "pause":
		if room.Running {
			room.Remaining = room.EndAt - now
			if room.Remaining < 0 {
				room.Remaining = 0
			}
			room.Running = false
			room.EndAt = 0
		}
	case "reset":
		room.Running = false
		room.EndAt = 0
		room.FocusParticipants = make(map[string]struct{})
		room.Remaining = room.duration(room.Index)
	case "skip":
		room.goTo(room.Index+1, now)
	case "mode":
		index := room.Index
		switch request.Mode {
		case "pomodoro":
			index = 0
		case "short":
			index = 1
		case "long":
			index = len(room.cycle()) - 1
		default:
			return errors.New("unknown timer mode")
		}
		room.goTo(index, now)
	case "config":
		config := request.Config
		if config.Pomodoro < 1 || config.Pomodoro > 180 || config.Short < 1 || config.Short > 180 || config.Long < 1 || config.Long > 180 || config.Every < 2 || config.Every > 8 {
			return errors.New("timer durations must be 1–180 minutes and long break interval 2–8")
		}
		changed := room.Config.Pomodoro != config.Pomodoro || room.Config.Short != config.Short || room.Config.Long != config.Long || room.Config.Every != config.Every
		room.Config = config
		if changed {
			room.Index %= len(room.cycle())
			room.Running = false
			room.EndAt = 0
			room.FocusParticipants = make(map[string]struct{})
			room.Remaining = room.duration(room.Index)
		}
	default:
		return errors.New("unknown timer action")
	}
	return nil
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	uid := pathValue(r, "uid")
	if uid == "" || len(uid) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid profile ID"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.statsLocked(uid))
}

func cleanText(value string, max int) string {
	value = strings.TrimSpace(strings.ToValidUTF8(value, ""))
	value = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, value)
	runes := []rune(value)
	if len(runes) > max {
		value = string(runes[:max])
	}
	return value
}
