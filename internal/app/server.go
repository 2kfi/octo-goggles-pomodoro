package app

import (
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "time/tzdata"
)

//go:embed web/*
var webFiles embed.FS

type Server struct {
	mu       sync.Mutex
	rooms    map[string]*Room
	users    map[string]*UserStats
	dataFile string
	location *time.Location
	stop     chan struct{}
	stopped  chan struct{}
}

func New(dataDir string) (*Server, error) {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "./data"
	}
	if err := ensureDir(dataDir); err != nil {
		return nil, err
	}
	location, err := time.LoadLocation("Asia/Amman")
	if err != nil {
		return nil, fmt.Errorf("load Asia/Amman timezone: %w", err)
	}
	s := &Server{
		rooms:    make(map[string]*Room),
		users:    make(map[string]*UserStats),
		dataFile: filepath.Join(dataDir, "users.json"),
		location: location,
		stop:     make(chan struct{}),
		stopped:  make(chan struct{}),
	}
	if err := s.loadUsers(); err != nil {
		return nil, err
	}
	go s.runTicker()
	return s, nil
}

func ensureDir(path string) error {
	return ensureDataDir(path)
}

func (s *Server) Close() {
	select {
	case <-s.stop:
		return
	default:
		close(s.stop)
	}
	<-s.stopped
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.Handle("GET /assets/", s.assetHandler())
	mux.HandleFunc("GET /api/healthz", s.handleHealth)
	mux.HandleFunc("POST /api/rooms", s.handleCreateRoom)
	mux.HandleFunc("GET /api/rooms/{pin}", s.handleGetRoom)
	mux.HandleFunc("GET /api/rooms/{pin}/events", s.handleEvents)
	mux.HandleFunc("POST /api/rooms/{pin}/join", s.handleJoinRoom)
	mux.HandleFunc("POST /api/rooms/{pin}/chat", s.handleChat)
	mux.HandleFunc("POST /api/rooms/{pin}/timer", s.handleTimer)
	mux.HandleFunc("POST /api/rooms/{pin}/members/{memberID}/heartbeat", s.handleHeartbeat)
	mux.HandleFunc("POST /api/rooms/{pin}/members/{memberID}/leave", s.handleLeaveRoom)
	mux.HandleFunc("POST /api/rooms/{pin}/members/{memberID}/task", s.handleTask)
	mux.HandleFunc("POST /api/rooms/{pin}/members/{memberID}/name", s.handleName)
	mux.HandleFunc("GET /api/me/{uid}", s.handleStats)
	return securityHeaders(mux)
}

func (s *Server) assetHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/assets/"))
		if name == "." || filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			http.NotFound(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		data, err := webFiles.ReadFile("web/" + name)
		if err != nil && acceptsGzip(r.Header.Get("Accept-Encoding")) {
			data, err = webFiles.ReadFile("web/" + name + ".gz")
			if err == nil {
				w.Header().Set("Content-Encoding", "gzip")
			}
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if contentType := mime.TypeByExtension(filepath.Ext(name)); contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(data)
	})
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Accept-Encoding")
	data, err := webFiles.ReadFile("web/index.html")
	if err != nil && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		data, err = webFiles.ReadFile("web/index.html.gz")
		if err == nil {
			w.Header().Set("Content-Encoding", "gzip")
		}
	}
	if err != nil {
		http.Error(w, "application shell unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func acceptsGzip(header string) bool {
	for _, value := range strings.Split(header, ",") {
		parts := strings.Split(strings.TrimSpace(value), ";")
		if !strings.EqualFold(strings.TrimSpace(parts[0]), "gzip") {
			continue
		}
		for _, parameter := range parts[1:] {
			if strings.EqualFold(strings.TrimSpace(parameter), "q=0") {
				return false
			}
		}
		return true
	}
	return false
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": "octo-goggles"})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; font-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write JSON response: %v", err)
	}
}
