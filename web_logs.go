package main

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type logsView struct {
	Active  string
	Now     string
	Lines   int
	Count   int
	Content string
}

// logsPage renders the in-memory log tail as a normal page with navigation.
// /logs.txt keeps the plain-text form used by scripts and agents.
func (s *Server) logsPage(w http.ResponseWriter, r *http.Request) {
	lines := logTailLines(r)
	rows := s.logs.Lines(lines)
	view := logsView{
		Active:  "logs",
		Now:     time.Now().Format("2006-01-02 15:04:05 MST"),
		Lines:   lines,
		Count:   len(rows),
		Content: strings.Join(rows, "\n"),
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "logs.html", view); err != nil {
		log.Printf("rendering logs: %v", err)
	}
}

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
