package main

import (
	"log"
	"net/http"
	"net/url"
	"time"
)

type configView struct {
	Active   string
	Now      string
	Settings Settings
	Error    string
	Message  string
}

func (s *Server) configPage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	view := configView{
		Active:   "config",
		Now:      time.Now().Format("2006-01-02 15:04:05 MST"),
		Settings: s.settings.Get(),
		Error:    query.Get("err"),
	}
	if query.Get("saved") == "1" {
		view.Message = "Settings saved."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "config.html", view); err != nil {
		log.Printf("rendering config: %v", err)
	}
}

func (s *Server) saveConfig(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/config?err=invalid+form", http.StatusSeeOther)
		return
	}
	st, err := settingsFromForm(r.Form)
	if err == nil {
		err = s.settings.Apply(st)
	}
	if err != nil {
		http.Redirect(w, r, "/config?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/config?saved=1", http.StatusSeeOther)
}
