// Package cli implements the proa command line tool.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Session is what the CLI keeps between commands.
type Session struct {
	Server       string    `json:"server"`
	Issuer       string    `json:"issuer"`
	ClientID     string    `json:"clientId"`
	IDToken      string    `json:"idToken"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	Expiry       time.Time `json:"expiry"`
}

// ErrNotLoggedIn is returned when there is no saved session.
var ErrNotLoggedIn = errors.New("not logged in: run `proa login --server <url>`")

// Store saves the session in a file only the user can read.
type Store struct{ Path string }

// DefaultStore keeps the session in the user's config directory.
func DefaultStore() (*Store, error) {
	if p := os.Getenv("PROA_CONFIG"); p != "" {
		return &Store{Path: p}, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return &Store{Path: filepath.Join(dir, "proacd", "session.json")}, nil
}

// Load reads the saved session.
func (s *Store) Load() (*Session, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotLoggedIn
	}
	if err != nil {
		return nil, err
	}
	var sess Session
	if err := json.Unmarshal(b, &sess); err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.Path, err)
	}
	return &sess, nil
}

// Save writes the session, readable by the owner only.
func (s *Store) Save(sess *Session) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return err
	}
	// Write to a temporary file first, so a crash never leaves half a session.
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// Delete forgets the session.
func (s *Store) Delete() error {
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
