package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

func randomHex(bytes int) (string, error) {
	value := make([]byte, bytes)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func randomPIN() (string, error) {
	value := make([]byte, 4)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	number := (int(value[0])<<24 | int(value[1])<<16 | int(value[2])<<8 | int(value[3])) % 900_000
	return fmt.Sprintf("%06d", number+100_000), nil
}

func (s *Server) snapshotLocked(room *Room) RoomSnapshot {
	now := time.Now().UnixMilli()
	left := room.Remaining
	if room.Running {
		left = room.EndAt - now
		if left < 0 {
			left = 0
		}
	}
	members := make([]MemberView, 0, len(room.Members))
	for _, member := range room.Members {
		sum := sha256.Sum256([]byte(member.UID))
		members = append(members, MemberView{
			ID:     member.ID,
			Avatar: hex.EncodeToString(sum[:8]),
			Name:   member.Name,
			Task:   member.Task,
			Streak: s.activeStreakLocked(member.UID),
		})
	}
	chat := append([]ChatMessage(nil), room.Chat...)
	return RoomSnapshot{
		Type:    "state",
		Now:     now,
		PIN:     room.PIN,
		Index:   room.Index,
		Mode:    room.mode(),
		Running: room.Running,
		End:     room.EndAt,
		Left:    left,
		Total:   room.duration(room.Index),
		Config:  room.Config,
		Host:    room.Host,
		Members: members,
		Chat:    chat,
	}
}

func (s *Server) publishLocked(room *Room) {
	for subscriber := range room.Subscribers {
		select {
		case subscriber <- struct{}{}:
		default:
		}
	}
}

func (s *Server) runTicker() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer close(s.stopped)
	for {
		select {
		case <-s.stop:
			return
		case now := <-ticker.C:
			s.tick(now)
		}
	}
}

func (s *Server) tick(now time.Time) {
	nowMS := now.UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()

	for pin, room := range s.rooms {
		changed := false
		for id, member := range room.Members {
			if now.Sub(member.LastSeen) > 65*time.Second {
				delete(room.Members, id)
				changed = true
			}
		}
		if room.Host != "" {
			if _, exists := room.Members[room.Host]; !exists {
				room.Host = ""
			}
		}
		if room.Host == "" && len(room.Members) > 0 {
			for id := range room.Members {
				room.Host = id
				break
			}
			changed = true
		}
		if len(room.Members) == 0 {
			if room.EmptySince.IsZero() {
				room.EmptySince = now
			}
			if now.Sub(room.EmptySince) > 10*time.Minute {
				delete(s.rooms, pin)
				continue
			}
		} else {
			room.EmptySince = time.Time{}
		}

		if room.Running && nowMS >= room.EndAt {
			if room.mode() == "pomodoro" {
				today := now.In(s.location).Format("2006-01-02")
				for uid := range room.FocusParticipants {
					s.creditLocked(uid, room.Config.Pomodoro, today)
				}
			}
			nextIndex := (room.Index + 1) % len(room.cycle())
			nextMode := room.cycle()[nextIndex]
			shouldAuto := room.Config.AutoBreak
			if nextMode == "pomodoro" {
				shouldAuto = room.Config.AutoFocus
			}
			if !shouldAuto {
				room.Running = false
				room.EndAt = 0
			}
			room.goTo(nextIndex, nowMS)
			if shouldAuto && nextMode == "pomodoro" {
				room.captureParticipants()
			}
			changed = true
		}
		if changed {
			s.publishLocked(room)
		}
	}
}
