package main

import "encoding/json"

func (s *store) SaveSettings(st Settings) error {
	if s == nil {
		return nil
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings (id, value) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET value=excluded.value`, string(raw))
	return err
}

func (s *store) LoadSettings(defaults Settings) Settings {
	if s == nil {
		return defaults
	}
	var raw string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE id = 1`).Scan(&raw); err != nil {
		return defaults
	}
	var st Settings
	if json.Unmarshal([]byte(raw), &st) != nil {
		return defaults
	}
	// Fill in fields from older databases rather than failing at startup.
	if st.On == "" {
		st.On = defaults.On
	}
	if st.Off == "" {
		st.Off = defaults.Off
	}
	for _, field := range []struct {
		value    *int
		fallback int
	}{
		{&st.DHT, defaults.DHT}, {&st.Light, defaults.Light},
		{&st.Spectrum, defaults.Spectrum}, {&st.Soil, defaults.Soil},
		{&st.History, defaults.History},
	} {
		if *field.value == 0 {
			*field.value = field.fallback
		}
	}
	return st
}
