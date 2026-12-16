// Package auth identifies users and decides what they may do.
//
// Users are not stored in ProaCD: an OIDC provider proves who they are and
// which groups they belong to, and Project resources map those groups to
// roles. Nothing here talks to Kubernetes, so the rules are easy to test.
package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

// Permissions a project role can grant.
const (
	PermView    = "view"
	PermSync    = "sync"
	PermPromote = "promote"
	PermApprove = "approve"
	PermAdmin   = "admin"
)

// Permissions lists every valid permission.
var Permissions = []string{PermView, PermSync, PermPromote, PermApprove, PermAdmin}

// ErrUnauthenticated is returned when a token is missing, invalid or expired.
var ErrUnauthenticated = errors.New("unauthenticated")

// Identity is a user as the identity provider describes them.
type Identity struct {
	Subject string   `json:"subject"`
	Email   string   `json:"email,omitempty"`
	Name    string   `json:"name,omitempty"`
	Groups  []string `json:"groups,omitempty"`
}

// Display returns the best human readable name of the user.
func (i Identity) Display() string {
	switch {
	case i.Email != "":
		return i.Email
	case i.Name != "":
		return i.Name
	}
	return i.Subject
}

// Verifier turns a bearer token into an identity.
type Verifier interface {
	Verify(ctx context.Context, rawToken string) (Identity, error)
}

// OIDCConfig configures the OIDC verifier.
type OIDCConfig struct {
	// Issuer is the URL of the identity provider.
	Issuer string
	// ClientID is the audience the ID tokens must have.
	ClientID string
	// GroupsClaim is the claim that lists the groups of a user. Default "groups".
	GroupsClaim string
}

// OIDCVerifier checks ID tokens issued by an OIDC provider.
type OIDCVerifier struct {
	verifier    *oidc.IDTokenVerifier
	groupsClaim string
}

// NewOIDCVerifier discovers the provider and builds a verifier. It needs the
// provider to be reachable once, at startup; keys are refreshed afterwards.
func NewOIDCVerifier(ctx context.Context, cfg OIDCConfig) (*OIDCVerifier, error) {
	if cfg.Issuer == "" || cfg.ClientID == "" {
		return nil, errors.New("the OIDC issuer and client ID are required")
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discovering the OIDC provider: %w", err)
	}
	claim := cfg.GroupsClaim
	if claim == "" {
		claim = "groups"
	}
	return &OIDCVerifier{
		verifier:    provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		groupsClaim: claim,
	}, nil
}

// Verify implements Verifier.
func (v *OIDCVerifier) Verify(ctx context.Context, raw string) (Identity, error) {
	tok, err := v.verifier.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}
	var claims map[string]any
	if err := tok.Claims(&claims); err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}
	id := Identity{Subject: tok.Subject}
	id.Email, _ = claims["email"].(string)
	id.Name, _ = claims["name"].(string)
	// Many providers allow any email to be set by the user; the address is only
	// used to display a name and is never used to grant access.
	switch g := claims[v.groupsClaim].(type) {
	case []any:
		for _, x := range g {
			if s, ok := x.(string); ok && s != "" {
				id.Groups = append(id.Groups, s)
			}
		}
	case string:
		// Some providers send a single group as a string.
		if g != "" {
			id.Groups = []string{g}
		}
	}
	return id, nil
}

// Authorizer decides what an identity may do.
type Authorizer struct {
	// AdminGroups hold every permission in every project.
	AdminGroups []string
}

// Allowed reports whether the identity holds a permission in a project.
//
// envs are the environments the target belongs to. A role limited to some
// environments grants the permission only when one of envs is among them; a
// role without environments grants it everywhere, including targets that
// belong to no environment.
func (a Authorizer) Allowed(id Identity, project *gitopsv1alpha1.Project, perm string, envs ...string) bool {
	if a.IsAdmin(id) {
		return true
	}
	if project == nil {
		return false
	}
	for _, role := range project.Spec.Roles {
		if !overlaps(role.Groups, id.Groups) || !grants(role.Permissions, perm) {
			continue
		}
		if len(role.Environments) == 0 || overlaps(role.Environments, envs) {
			return true
		}
	}
	return false
}

// IsAdmin reports whether the identity belongs to a global admin group.
func (a Authorizer) IsAdmin(id Identity) bool { return overlaps(a.AdminGroups, id.Groups) }

// InGroups reports whether the identity belongs to one of the groups.
// An empty list means nobody is excluded.
func InGroups(id Identity, groups []string) bool {
	return len(groups) == 0 || overlaps(groups, id.Groups)
}

// grants says whether a role's permissions include perm. Admin includes all;
// every permission other than view also lets the user view.
func grants(have []string, perm string) bool {
	if slices.Contains(have, PermAdmin) || slices.Contains(have, perm) {
		return true
	}
	return perm == PermView && len(have) > 0
}

func overlaps(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, strings.TrimSpace(x)) {
			return true
		}
	}
	return false
}
