package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
)

// The drive's own data sits in the private area, out of the public domain's
// reach, and is hidden from the file listing.
const (
	driveDataDir = ".loft/"
	settingsKey  = privatePrefix + driveDataDir + "settings.json"
)

// Upload categories match the drive's sidebar sections. The browser sorts each
// file into one and asks for that category's visibility.
var uploadCategories = []string{"images", "videos", "audio", "documents", "archives", "other"}

type Settings struct {
	PrivateByDefault map[string]bool `json:"privateByDefault"`
}

// Images and videos are public so they can be linked; everything else is private.
func defaultSettings() Settings {
	s := Settings{PrivateByDefault: map[string]bool{}}
	for _, c := range uploadCategories {
		s.PrivateByDefault[c] = c != "images" && c != "videos"
	}
	return s
}

// normalized fills in categories a stored file doesn't mention (it may predate
// them) and rejects names that aren't categories.
func (s Settings) normalized() (Settings, error) {
	out := defaultSettings()
	for c, private := range s.PrivateByDefault {
		if _, ok := out.PrivateByDefault[c]; !ok {
			return out, fmt.Errorf("unknown file type %q", c)
		}
		out.PrivateByDefault[c] = private
	}
	return out, nil
}

type SettingsStore struct {
	r2 *R2

	mu     sync.Mutex
	loaded bool
	cached Settings
}

func (st *SettingsStore) Get(ctx context.Context) (Settings, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.loaded {
		return st.cached, nil
	}
	s := defaultSettings()
	resp, err := st.r2.Get(ctx, settingsKey, "")
	switch {
	case IsNotFound(err):
	case err != nil:
		return s, err
	default:
		var stored Settings
		err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&stored)
		resp.Body.Close()
		if err != nil {
			return s, fmt.Errorf("reading settings: %w", err)
		}
		if s, err = stored.normalized(); err != nil {
			return s, err
		}
	}
	st.cached, st.loaded = s, true
	return s, nil
}

func (st *SettingsStore) Set(ctx context.Context, s Settings) (Settings, error) {
	s, err := s.normalized()
	if err != nil {
		return s, err
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.r2.Put(ctx, settingsKey, "application/json", bytes.NewReader(data), int64(len(data))); err != nil {
		return s, err
	}
	st.cached, st.loaded = s, true
	return s, nil
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.settings.Get(r.Context())
	if err != nil {
		httpErrorFrom(w, err)
		return
	}
	writeJSON(w, settings)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var body Settings
	if !readJSON(w, r, &body) {
		return
	}
	if _, err := body.normalized(); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	settings, err := s.settings.Set(r.Context(), body)
	if err != nil {
		httpErrorFrom(w, err)
		return
	}
	writeJSON(w, settings)
}
