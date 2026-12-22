package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func (s *Server) loadUsers() error {
	data, err := os.ReadFile(s.dataFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read user data: %w", err)
	}
	if len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, &s.users); err != nil {
		return fmt.Errorf("decode user data: %w", err)
	}
	if s.users == nil {
		s.users = make(map[string]*UserStats)
	}
	for _, entry := range s.users {
		if entry.Days == nil {
			entry.Days = make(map[string]int)
		}
		if entry.Counts == nil {
			entry.Counts = make(map[string]int)
		}
	}
	return nil
}

func (s *Server) saveUsersLocked() error {
	data, err := json.Marshal(s.users)
	if err != nil {
		return fmt.Errorf("encode user data: %w", err)
	}
	tmp := s.dataFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temporary user data: %w", err)
	}
	if err := os.Rename(tmp, s.dataFile); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace user data: %w", err)
	}
	return nil
}

func (s *Server) userLocked(uid string) *UserStats {
	entry := s.users[uid]
	if entry == nil {
		entry = &UserStats{
			Name:   "Guest",
			Days:   make(map[string]int),
			Counts: make(map[string]int),
		}
		s.users[uid] = entry
	}
	if entry.Days == nil {
		entry.Days = make(map[string]int)
	}
	if entry.Counts == nil {
		entry.Counts = make(map[string]int)
	}
	return entry
}

func (s *Server) activeStreakLocked(uid string) int {
	entry := s.users[uid]
	if entry == nil || entry.Last == "" {
		return 0
	}
	today := time.Now().In(s.location).Format("2006-01-02")
	yesterday := time.Now().In(s.location).AddDate(0, 0, -1).Format("2006-01-02")
	if entry.Last == today || entry.Last == yesterday {
		return entry.Streak
	}
	return 0
}

func (s *Server) creditLocked(uid string, minutes int, today string) {
	entry := s.userLocked(uid)
	yesterday := mustParseDate(today).AddDate(0, 0, -1).Format("2006-01-02")
	if entry.Last != today {
		if entry.Last == yesterday {
			entry.Streak++
		} else {
			entry.Streak = 1
		}
		entry.Last = today
	}
	entry.Days[today] += minutes
	entry.Counts[today]++
	if entry.Streak > entry.Longest {
		entry.Longest = entry.Streak
	}
	if err := s.saveUsersLocked(); err != nil {
		// Focus credit stays in memory; the next successful write will persist it.
		fmt.Printf("warning: persist focus credit: %v\n", err)
	}
}

func mustParseDate(value string) time.Time {
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Now()
	}
	return parsed
}

func (s *Server) statsLocked(uid string) map[string]any {
	entry := s.userLocked(uid)
	return map[string]any{
		"today":   time.Now().In(s.location).Format("2006-01-02"),
		"streak":  s.activeStreakLocked(uid),
		"longest": entry.Longest,
		"days":    entry.Days,
		"cnt":     entry.Counts,
	}
}

func ensureDataDir(path string) error {
	return os.MkdirAll(filepath.Clean(path), 0o750)
}
