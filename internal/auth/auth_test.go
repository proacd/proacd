package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

func project(roles ...gitopsv1alpha1.ProjectRole) *gitopsv1alpha1.Project {
	return &gitopsv1alpha1.Project{Spec: gitopsv1alpha1.ProjectSpec{Roles: roles}}
}

func TestAllowed(t *testing.T) {
	p := project(
		gitopsv1alpha1.ProjectRole{Name: "dev", Groups: []string{"devs"}, Permissions: []string{PermSync}, Environments: []string{"dev", "stg"}},
		gitopsv1alpha1.ProjectRole{Name: "release", Groups: []string{"release"}, Permissions: []string{PermApprove}, Environments: []string{"prod"}},
		gitopsv1alpha1.ProjectRole{Name: "lead", Groups: []string{"leads"}, Permissions: []string{PermAdmin}},
		gitopsv1alpha1.ProjectRole{Name: "viewer", Groups: []string{"everyone"}, Permissions: []string{PermView}},
	)
	az := Authorizer{AdminGroups: []string{"platform"}}

	tests := []struct {
		name   string
		groups []string
		perm   string
		envs   []string
		want   bool
	}{
		{"role grants its permission in its environment", []string{"devs"}, PermSync, []string{"dev"}, true},
		{"role is limited to its environments", []string{"devs"}, PermSync, []string{"prod"}, false},
		{"a restricted role does not cover targets without environment", []string{"devs"}, PermSync, nil, false},
		{"any permission lets the user view", []string{"devs"}, PermView, []string{"dev"}, true},
		{"a permission is not another", []string{"devs"}, PermApprove, []string{"dev"}, false},
		{"approve in prod", []string{"release"}, PermApprove, []string{"prod"}, true},
		{"approve does not cross environments", []string{"release"}, PermApprove, []string{"stg"}, false},
		{"project admin has everything", []string{"leads"}, PermApprove, []string{"prod"}, true},
		{"project admin covers targets without environment", []string{"leads"}, PermSync, nil, true},
		{"viewer only views", []string{"everyone"}, PermSync, nil, false},
		{"viewer views", []string{"everyone"}, PermView, nil, true},
		{"global admin", []string{"platform"}, PermAdmin, nil, true},
		{"stranger", []string{"other"}, PermView, nil, false},
		{"no groups", nil, PermView, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := az.Allowed(Identity{Groups: tt.groups}, p, tt.perm, tt.envs...); got != tt.want {
				t.Errorf("Allowed = %v, want %v", got, tt.want)
			}
		})
	}

	if az.Allowed(Identity{Groups: []string{"devs"}}, nil, PermView) {
		t.Error("a missing project grants nothing")
	}
	if !az.Allowed(Identity{Groups: []string{"platform"}}, nil, PermAdmin) {
		t.Error("global admins do not need a project")
	}
}

func TestInGroups(t *testing.T) {
	id := Identity{Groups: []string{"a"}}
	if !InGroups(id, nil) || !InGroups(id, []string{"b", "a"}) || InGroups(id, []string{"b"}) {
		t.Error("InGroups gave a wrong answer")
	}
}

// idp is a minimal OIDC provider: discovery document, keys and a token signer.
type idp struct {
	srv *httptest.Server
	key *rsa.PrivateKey
}

func newIDP(t *testing.T) *idp {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &idp{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": p.srv.URL, "jwks_uri": p.srv.URL + "/keys",
			"authorization_endpoint": p.srv.URL + "/auth", "token_endpoint": p.srv.URL + "/token",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

func (p *idp) sign(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (p *idp) claims(extra map[string]any) map[string]any {
	c := map[string]any{
		"iss": p.srv.URL, "sub": "user-1", "aud": "proacd",
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
		"email": "ana@example.com", "name": "Ana",
	}
	maps.Copy(c, extra)
	return c
}

func TestOIDCVerifier(t *testing.T) {
	p := newIDP(t)
	ctx := context.Background()
	v, err := NewOIDCVerifier(ctx, OIDCConfig{Issuer: p.srv.URL, ClientID: "proacd", GroupsClaim: "roles"})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("a valid token", func(t *testing.T) {
		id, err := v.Verify(ctx, p.sign(t, p.key, p.claims(map[string]any{"roles": []string{"devs", "release"}})))
		if err != nil {
			t.Fatal(err)
		}
		if id.Subject != "user-1" || id.Email != "ana@example.com" || len(id.Groups) != 2 || id.Groups[1] != "release" {
			t.Errorf("identity = %+v", id)
		}
		if id.Display() != "ana@example.com" {
			t.Errorf("Display = %q", id.Display())
		}
	})

	t.Run("a single group sent as a string", func(t *testing.T) {
		id, err := v.Verify(ctx, p.sign(t, p.key, p.claims(map[string]any{"roles": "devs"})))
		if err != nil || len(id.Groups) != 1 || id.Groups[0] != "devs" {
			t.Errorf("id=%+v err=%v", id, err)
		}
	})

	t.Run("the groups claim is the configured one", func(t *testing.T) {
		id, err := v.Verify(ctx, p.sign(t, p.key, p.claims(map[string]any{"groups": []string{"admins"}})))
		if err != nil || len(id.Groups) != 0 {
			t.Errorf("id=%+v err=%v", id, err)
		}
	})

	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	bad := map[string]string{
		"signed with another key": p.sign(t, otherKey, p.claims(nil)),
		"expired":                 p.sign(t, p.key, p.claims(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()})),
		"for another client":      p.sign(t, p.key, p.claims(map[string]any{"aud": "someone-else"})),
		"from another issuer":     p.sign(t, p.key, p.claims(map[string]any{"iss": "https://evil.example.com"})),
		"not a token":             "garbage",
	}
	for name, tok := range bad {
		t.Run("rejects a token "+name, func(t *testing.T) {
			if _, err := v.Verify(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("err = %v", err)
			}
		})
	}

	if _, err := NewOIDCVerifier(ctx, OIDCConfig{Issuer: p.srv.URL}); err == nil {
		t.Error("a client ID is required")
	}
}
