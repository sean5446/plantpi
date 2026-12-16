package main

import (
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// settingsView backs the one page that holds everything about how this plantpi
// is set up: the stored settings you can change, and the log tail that tells
// you what it did with them. They used to be two tabs, which meant leaving the
// settings page to find out whether a change had taken.
type settingsView struct {
	Active   string
	Now      string
	Settings Settings
	Error    string
	Message  string
	Lines    int
	LogCount int
	Log      string
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	lines := logTailLines(r)
	rows := s.logs.Lines(lines)
	view := settingsView{
		Active:   "settings",
		Now:      time.Now().Format("2006-01-02 15:04:05 MST"),
		Settings: s.settings.Get(),
		Error:    query.Get("err"),
		Lines:    lines,
		LogCount: len(rows),
		Log:      strings.Join(rows, "\n"),
	}
	if query.Get("saved") == "1" {
		view.Message = "Settings saved."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "settings.html", view); err != nil {
		log.Printf("rendering settings: %v", err)
	}
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/settings?err=invalid+form", http.StatusSeeOther)
		return
	}
	st, err := settingsFromForm(r.Form)
	if err == nil {
		err = s.settings.Apply(st)
	}
	if err != nil {
		http.Redirect(w, r, "/settings?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings?saved=1", http.StatusSeeOther)
}

// redirectToSettings keeps the old /config and /logs addresses working. They
// were in the README and in anyone's bookmarks, and a 404 after an upgrade is
// a poor way to learn the tabs were merged. Deliberately not a permanent
// redirect: browsers cache those indefinitely, which is awkward to undo on a
// device you reach over the LAN.
func redirectToSettings(w http.ResponseWriter, r *http.Request) {
	target := "/settings"
	if query := r.URL.RawQuery; query != "" {
		target += "?" + query
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// intervalField is one row of the sampling-intervals form. A tiny type so the
// six rows share one piece of markup rather than six near-identical copies
// that drift apart the moment one of them is edited.
type intervalField struct {
	Label template.HTML
	Name  string
	Value int
}

func newIntervalField(label, name string, seconds int) intervalField {
	return intervalField{Label: template.HTML(label), Name: name, Value: seconds}
}
