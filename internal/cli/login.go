package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const refreshMargin = time.Minute

// serverConfig is what the hub tells clients about signing in.
type serverConfig struct {
	Issuer        string `json:"issuer"`
	ClientID      string `json:"clientId"`
	PasswordLogin bool   `json:"passwordLogin"`
}

func (c *serverConfig) hasOIDC() bool { return c.Issuer != "" && c.ClientID != "" }

// fetchConfig asks the hub which identity provider to use.
func fetchConfig(ctx context.Context, hc *http.Client, server string) (*serverConfig, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/api/v1/config", nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reaching %s: %w", server, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", server, resp.Status)
	}
	var cfg serverConfig
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoginOptions configure Login.
type LoginOptions struct {
	Server string
	// Open shows the sign in page to the user. Defaults to the system browser.
	Open func(url string) error
	// Out receives instructions for the user.
	Out io.Writer
	// Scopes are requested from the identity provider. Defaults to openid, profile, email, groups and offline_access.
	Scopes []string
	// Timeout limits the wait for the browser. Default 5 minutes.
	Timeout time.Duration
}

// Login signs the user in with the authorization code flow and PKCE, using a
// redirect to a port on this machine.
func Login(ctx context.Context, store *Store, o LoginOptions) (*Session, error) {
	server := strings.TrimRight(o.Server, "/")
	cfg, err := fetchConfig(ctx, http.DefaultClient, server)
	if err != nil {
		return nil, err
	}
	if !cfg.hasOIDC() {
		return nil, errors.New("the server has no OIDC provider configured")
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discovering the identity provider: %w", err)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer func() { _ = lis.Close() }()
	oauthCfg := &oauth2.Config{
		ClientID:    cfg.ClientID,
		Endpoint:    provider.Endpoint(),
		RedirectURL: fmt.Sprintf("http://%s/callback", lis.Addr().String()),
		Scopes:      o.Scopes,
	}
	if len(oauthCfg.Scopes) == 0 {
		oauthCfg.Scopes = []string{oidc.ScopeOpenID, "profile", "email", "groups", oidc.ScopeOfflineAccess}
	}

	state, verifier := randomString(), oauth2.GenerateVerifier()
	authURL := oauthCfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))

	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var res result
		switch {
		case q.Get("state") != state:
			res.err = errors.New("the sign in answer does not match this request")
		case q.Get("error") != "":
			res.err = fmt.Errorf("the identity provider refused the sign in: %s", q.Get("error"))
		case q.Get("code") == "":
			res.err = errors.New("the identity provider sent no code")
		default:
			res.code = q.Get("code")
		}
		if res.err != nil {
			http.Error(w, "Sign in failed. You can close this tab.", http.StatusBadRequest)
		} else {
			_, _ = io.WriteString(w, "Signed in to ProaCD. You can close this tab.")
		}
		select {
		case done <- res:
		default:
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(lis) }()
	defer func() { _ = srv.Close() }()

	if o.Out != nil {
		_, _ = fmt.Fprintf(o.Out, "Open this address to sign in:\n\n  %s\n\n", authURL)
	}
	open := o.Open
	if open == nil {
		open = openBrowser
	}
	_ = open(authURL) // the address is printed, so a failure here is not fatal

	timeout := o.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	var res result
	select {
	case res = <-done:
	case <-time.After(timeout):
		return nil, errors.New("timed out waiting for the sign in")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if res.err != nil {
		return nil, res.err
	}

	tok, err := oauthCfg.Exchange(ctx, res.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("exchanging the code: %w", err)
	}
	sess, err := sessionFrom(ctx, provider, cfg, server, tok)
	if err != nil {
		return nil, err
	}
	if err := store.Save(sess); err != nil {
		return nil, err
	}
	return sess, nil
}

func sessionFrom(ctx context.Context, provider *oidc.Provider, cfg *serverConfig, server string, tok *oauth2.Token) (*Session, error) {
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, errors.New("the identity provider returned no ID token")
	}
	idTok, err := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("checking the ID token: %w", err)
	}
	return &Session{
		Server: server, Issuer: cfg.Issuer, ClientID: cfg.ClientID,
		IDToken: raw, RefreshToken: tok.RefreshToken, Expiry: idTok.Expiry,
	}, nil
}

// Token returns a valid ID token, refreshing it when it is about to expire.
func Token(ctx context.Context, store *Store) (*Session, error) {
	sess, err := store.Load()
	if err != nil {
		return nil, err
	}
	if sess.Issuer == "" {
		// A session of a user with a password: it cannot be renewed without the password.
		if time.Now().After(sess.Expiry) {
			return nil, errors.New("the session expired: run `proa login` again")
		}
		return sess, nil
	}
	if time.Until(sess.Expiry) > refreshMargin {
		return sess, nil
	}
	if sess.RefreshToken == "" {
		return nil, errors.New("the session expired: run `proa login` again")
	}
	provider, err := oidc.NewProvider(ctx, sess.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discovering the identity provider: %w", err)
	}
	cfg := &oauth2.Config{ClientID: sess.ClientID, Endpoint: provider.Endpoint()}
	tok, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: sess.RefreshToken}).Token()
	if err != nil {
		return nil, errors.New("the session expired: run `proa login` again")
	}
	next, err := sessionFrom(ctx, provider, &serverConfig{Issuer: sess.Issuer, ClientID: sess.ClientID}, sess.Server, tok)
	if err != nil {
		return nil, err
	}
	if next.RefreshToken == "" {
		next.RefreshToken = sess.RefreshToken // providers that do not rotate refresh tokens
	}
	if err := store.Save(next); err != nil {
		return nil, err
	}
	return next, nil
}

func randomString() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system has no randomness; nothing safe can be done
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
