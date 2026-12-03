package gateway

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

//go:embed static/index.html
var webAssets embed.FS

// startWeb піднімає HTTP-сервер із веб-консоллю диспетчера.
func (s *Server) startWeb() error {
	ln, err := net.Listen("tcp", s.cfg.WebAddr)
	if err != nil {
		return fmt.Errorf("не вдалося відкрити веб-консоль %s: %w", s.cfg.WebAddr, err)
	}

	s.httpSrv = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := s.httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logf("[ПОМИЛКА] HTTP-сервер веб-консолі: %v", err)
		}
	}()

	s.logf("[СЕРВЕР] Веб-консоль диспетчера: http://localhost:%s", portOf(ln.Addr()))
	return nil
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/events", s.handleEvents)
	mux.HandleFunc("/api/command", s.handleWebCommand)
	mux.HandleFunc("/api/telemetry", s.handleWebTelemetry)
	mux.HandleFunc("/api/stats", s.handleStats)
	return mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := webAssets.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "web console is unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

// handleEvents відкриває потік Server-Sent Events для веб-клієнта.
// Кожен веб-клієнт стає повноцінним учасником реєстру: отримує
// широкомовні повідомлення та телеметрію нарівні з TCP-клієнтами.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported", http.StatusInternalServerError)
		return
	}

	sid := strings.TrimSpace(r.URL.Query().Get("sid"))
	if sid == "" || len(sid) > 64 {
		http.Error(w, "invalid sid", http.StatusBadRequest)
		return
	}

	key := "web:" + sid
	display := "web/" + shortID(sid)

	p := newPeer(key, display, "web", nil, nil)
	s.register(p)
	defer s.unregister(p)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "retry: 2000\n\n")
	flusher.Flush()

	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case line := <-p.send:
			line = strings.ReplaceAll(line, "\n", " ")
			if _, err := fmt.Fprintf(w, "data: %s\n\n", line); err != nil {
				return
			}
			flusher.Flush()
		case <-keepAlive.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		case <-p.done:
			return
		}
	}
}

type webCommandRequest struct {
	SID  string `json:"sid"`
	Line string `json:"line"`
}

// handleWebCommand приймає команду протоколу від веб-консолі.
func (s *Server) handleWebCommand(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer r.Body.Close()

	var req webCommandRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}

	req.SID = strings.TrimSpace(req.SID)
	req.Line = strings.TrimSpace(req.Line)
	if req.SID == "" || req.Line == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sid and line are required"})
		return
	}
	if len(req.Line) > maxLineLen {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "line is too long"})
		return
	}

	p := s.lookup("web:" + req.SID)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
		return
	}

	s.handleLine(p, req.Line)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type telemetryRequest struct {
	Message string `json:"message"`
}

// handleWebTelemetry дозволяє веб-консолі зімітувати датчик: сервер
// відправляє справжню UDP-датаграму на власний UDP-порт, після чого
// вона проходить той самий шлях, що й телеметрія реального сенсора.
func (s *Server) handleWebTelemetry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer r.Body.Close()

	var req telemetryRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}

	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message is required"})
		return
	}
	if len(msg) > 1024 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message is too long"})
		return
	}

	target := s.udpTarget()
	conn, err := net.DialTimeout("udp", target, 2*time.Second)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	defer conn.Close()

	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte(msg)); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent", "target": target})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.mu.RLock()
	total := len(s.clients)
	web := 0
	for _, p := range s.clients {
		if p.kind == "web" {
			web++
		}
	}
	s.mu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"clients":       total,
		"tcp":           total - web,
		"web":           web,
		"uptime_sec":    int(time.Since(s.startedAt).Seconds()),
		"shutting_down": s.shuttingDown.Load(),
	})
}

func (s *Server) lookup(key string) *peer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clients[key]
}

func (s *Server) udpTarget() string {
	addr := s.udpConn.LocalAddr()
	if udp, ok := addr.(*net.UDPAddr); ok {
		return net.JoinHostPort("127.0.0.1", fmt.Sprintf("%d", udp.Port))
	}
	return addr.String()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func shortID(s string) string {
	if len(s) <= 8 {
		return s
	}
	return s[:8]
}
