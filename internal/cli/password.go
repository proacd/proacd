package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// PasswordOptions configure PasswordLogin.
type PasswordOptions struct {
	Server   string
	Username string
	Password string
}

// PasswordLogin signs in a user of the hub with a password, and saves the session token the hub
// answers with. The password itself is never saved.
func PasswordLogin(ctx context.Context, store *Store, o PasswordOptions) (*Session, error) {
	server := strings.TrimRight(o.Server, "/")
	body, err := json.Marshal(map[string]string{"username": o.Username, "password": o.Password})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/api/v1/login", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reaching %s: %w", server, err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, errors.New("wrong user name or password")
	case http.StatusTooManyRequests:
		wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return nil, fmt.Errorf("too many failed attempts: try again in %d seconds", max(wait, 1))
	default:
		return nil, fmt.Errorf("%s answered %s", server, resp.Status)
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out); err != nil || out.Token == "" {
		return nil, errors.New("the server sent no session token")
	}
	// No issuer: this is how a session with a password is told from one of an identity provider.
	sess := &Session{Server: server, IDToken: out.Token, Expiry: out.ExpiresAt}
	if err := store.Save(sess); err != nil {
		return nil, err
	}
	return sess, nil
}
