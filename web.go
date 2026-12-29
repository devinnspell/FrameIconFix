package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed page.html
var page []byte

//go:embed icon.png
var appIcon []byte

// site serves the window's contents to this PC only, behind a random address.
type site struct {
	app      *App
	host     string
	prefix   string
	url      string
	mu       sync.Mutex
	lastSeen time.Time
	closedAt time.Time
	quit     bool
}

func newSite(app *App) (*site, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	random := make([]byte, 24)
	rand.Read(random)
	s := &site{app: app, host: l.Addr().String(), prefix: "/" + base64.RawURLEncoding.EncodeToString(random) + "/"}
	s.url = "http://" + s.host + s.prefix
	server := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go server.Serve(l)
	return s, nil
}

// finished is true once the app should exit: Quit was pressed, or the window
// was closed (and didn't come back, as a reload would) with background off.
func (s *site) finished() bool {
	s.mu.Lock()
	if !s.closedAt.IsZero() && s.lastSeen.After(s.closedAt.Add(500*time.Millisecond)) {
		s.closedAt = time.Time{}
	}
	quit := s.quit
	closed := !s.closedAt.IsZero() && time.Since(s.closedAt) > 4*time.Second
	s.mu.Unlock()
	if quit {
		return true
	}
	return closed && !s.app.isBusy() && !startupEnabled() && steamVR == 0
}

// inBackground is true once the window was closed and the app is staying on.
func (s *site) inBackground() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.quit && !s.closedAt.IsZero() && time.Since(s.closedAt) > 4*time.Second
}

func (s *site) askQuit() {
	s.mu.Lock()
	s.quit = true
	s.mu.Unlock()
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; connect-src 'self'; "+
		"style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'none'")
	path, ok := strings.CutPrefix(r.URL.Path, s.prefix)
	if r.Host != s.host || !ok {
		http.Error(w, "", http.StatusNotFound)
		return
	}
	key := r.URL.Query().Get("key")
	send := func(kind string, body []byte) { h.Set("Content-Type", kind); w.Write(body) }
	failure := ""
	switch r.Method + " " + path {
	case "GET ":
		send("text/html; charset=utf-8", page)
		return
	case "GET favicon.png":
		send("image/png", appIcon)
		return
	case "GET ping":
		return
	case "GET icon":
		icon := s.app.picture(key)
		send(icon.mime, icon.data)
		return
	case "GET state":
		s.mu.Lock()
		s.lastSeen = time.Now()
		s.mu.Unlock()
		body, _ := json.Marshal(s.app.snapshot())
		send("application/json", body)
		return
	case "POST closed":
		s.mu.Lock()
		s.closedAt = time.Now()
		s.mu.Unlock()
	case "POST quit":
		s.askQuit()
	case "POST setup", "POST remove":
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1000))
		failure = s.app.startConsole(path, strings.TrimSpace(string(body)))
	case "POST startup":
		body, _ := io.ReadAll(io.LimitReader(r.Body, 10))
		if err := setStartup(string(body) == "on"); err != nil {
			failure = "Windows wouldn't save that setting. " + err.Error()
		}
	case "POST choose":
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxIcon))
		if err != nil {
			failure = "That image is over 2 MB. Choose a smaller one."
		} else if !s.app.choose(key, append([]byte{}, body...)) {
			failure = "That file can't be used. Choose a PNG, ICO, JPG or WebP image."
		}
	case "POST reset":
		s.app.choose(key, nil)
	default:
		http.Error(w, "", http.StatusNotFound)
		return
	}
	body, _ := json.Marshal(map[string]string{"error": failure})
	send("application/json", body)
}
