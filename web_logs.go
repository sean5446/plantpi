package main

import (
	"net/http"
	"strconv"
	"strings"
)

// logsText serves the same tail as text/plain for curl and automation.
func (s *Server) logsText(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if rows := s.logs.Lines(logTailLines(r)); len(rows) > 0 {
		_, _ = w.Write([]byte(strings.Join(rows, "\n") + "\n"))
	}
}

func logTailLines(r *http.Request) int {
	lines := 200
	if n, err := strconv.Atoi(r.URL.Query().Get("lines")); err == nil && n > 0 {
		lines = min(n, 1000)
	}
	return lines
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}` + "\n"))
}
