package main

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"plantpi/internal/store"
)

func (s *Server) eventRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /history/events", s.addEvent)
	mux.HandleFunc("POST /history/events/delete", s.deleteEvent)
}

// backToHistory returns to the view the form was submitted from, so adding a
// note while looking at 7 days of moisture does not bounce you to the
// default chart.
func backToHistory(r *http.Request, outcome string) string {
	params := url.Values{}
	for _, key := range []string{"view", "range"} {
		if value := r.FormValue(key); value != "" {
			params.Set(key, value)
		}
	}
	params.Set("event", outcome)
	return "/history?" + params.Encode()
}

func (s *Server) addEvent(w http.ResponseWriter, r *http.Request) {
	if s.history == nil {
		http.Error(w, "no history store", http.StatusServiceUnavailable)
		return
	}
	when := time.Now()
	// The form offers a time because you rarely record a thing at the
	// moment you do it: you repot a plant and reach for the laptop after
	// washing your hands.
	if raw := r.FormValue("at"); raw != "" {
		parsed, err := time.ParseInLocation("2006-01-02T15:04", raw, time.Local)
		if err != nil {
			http.Redirect(w, r, backToHistory(r, "badtime"), http.StatusSeeOther)
			return
		}
		when = parsed
	}
	if _, err := s.history.SaveEvent(when, r.FormValue("note")); err != nil {
		if errors.Is(err, store.ErrEmptyNote) {
			http.Redirect(w, r, backToHistory(r, "empty"), http.StatusSeeOther)
			return
		}
		log.Printf("history: saving event: %v", err)
		http.Error(w, "could not save the event", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, backToHistory(r, "added"), http.StatusSeeOther)
}

func (s *Server) deleteEvent(w http.ResponseWriter, r *http.Request) {
	if s.history == nil {
		http.Error(w, "no history store", http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, backToHistory(r, ""), http.StatusSeeOther)
		return
	}
	if err := s.history.DeleteEvent(id); err != nil {
		log.Printf("history: deleting event: %v", err)
		http.Error(w, "could not delete the event", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, backToHistory(r, "deleted"), http.StatusSeeOther)
}
