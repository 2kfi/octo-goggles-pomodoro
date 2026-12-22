package app

import "time"

type TimerConfig struct {
	Pomodoro  int  `json:"pomodoro"`
	Short     int  `json:"short"`
	Long      int  `json:"long"`
	Every     int  `json:"every"`
	AutoBreak bool `json:"auto_break"`
	AutoFocus bool `json:"auto_focus"`
}

func defaultTimerConfig() TimerConfig {
	return TimerConfig{
		Pomodoro:  25,
		Short:     5,
		Long:      15,
		Every:     4,
		AutoBreak: true,
		AutoFocus: true,
	}
}

type Member struct {
	ID       string    `json:"id"`
	UID      string    `json:"-"`
	Name     string    `json:"name"`
	Task     string    `json:"task"`
	LastSeen time.Time `json:"-"`
	LastChat time.Time `json:"-"`
}

type ChatMessage struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Text string `json:"text"`
	At   int64  `json:"at"`
}

type UserStats struct {
	Name    string         `json:"name"`
	Streak  int            `json:"streak"`
	Longest int            `json:"longest"`
	Last    string         `json:"last"`
	Days    map[string]int `json:"days"`
	Counts  map[string]int `json:"cnt"`
}

type MemberView struct {
	ID     string `json:"id"`
	Avatar string `json:"avatar"`
	Name   string `json:"name"`
	Task   string `json:"task"`
	Streak int    `json:"streak"`
}

type RoomSnapshot struct {
	Type    string        `json:"t"`
	Now     int64         `json:"now"`
	PIN     string        `json:"pin"`
	Index   int           `json:"idx"`
	Mode    string        `json:"mode"`
	Running bool          `json:"running"`
	End     int64         `json:"end"`
	Left    int64         `json:"left"`
	Total   int64         `json:"total"`
	Config  TimerConfig   `json:"cfg"`
	Host    string        `json:"host"`
	Members []MemberView  `json:"members"`
	Chat    []ChatMessage `json:"chat"`
}

type Room struct {
	PIN               string
	Index             int
	Running           bool
	EndAt             int64
	Remaining         int64
	Config            TimerConfig
	Members           map[string]*Member
	Host              string
	Chat              []ChatMessage
	FocusParticipants map[string]struct{}
	Subscribers       map[chan struct{}]struct{}
	EmptySince        time.Time
}

func newRoom(pin string) *Room {
	r := &Room{
		PIN:               pin,
		Config:            defaultTimerConfig(),
		Members:           make(map[string]*Member),
		Chat:              make([]ChatMessage, 0, 8),
		FocusParticipants: make(map[string]struct{}),
		Subscribers:       make(map[chan struct{}]struct{}),
		EmptySince:        time.Now(),
	}
	r.Remaining = r.duration(0)
	return r
}

func (r *Room) cycle() []string {
	cycle := make([]string, 0, r.Config.Every*2)
	for i := 0; i < r.Config.Every-1; i++ {
		cycle = append(cycle, "pomodoro", "short")
	}
	return append(cycle, "pomodoro", "long")
}

func (r *Room) duration(index int) int64 {
	cycle := r.cycle()
	mode := cycle[index%len(cycle)]
	minutes := r.Config.Pomodoro
	switch mode {
	case "short":
		minutes = r.Config.Short
	case "long":
		minutes = r.Config.Long
	}
	return int64(minutes) * 60_000
}

func (r *Room) mode() string {
	cycle := r.cycle()
	return cycle[r.Index%len(cycle)]
}

func (r *Room) goTo(index int, now int64) {
	r.Index = index % len(r.cycle())
	r.FocusParticipants = make(map[string]struct{})
	r.Remaining = r.duration(r.Index)
	if r.Running {
		r.EndAt = now + r.Remaining
	} else {
		r.EndAt = 0
	}
	if r.Running && r.mode() == "pomodoro" {
		r.captureParticipants()
	}
}

func (r *Room) captureParticipants() {
	r.FocusParticipants = make(map[string]struct{}, len(r.Members))
	for _, member := range r.Members {
		r.FocusParticipants[member.UID] = struct{}{}
	}
}
