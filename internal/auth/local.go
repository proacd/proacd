package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

const (
	// AdminGroup is the group of the first administrator, which ProaCD creates on its own.
	AdminGroup = "proacd-admins"

	// MinPasswordLength is the shortest password ProaCD accepts from a Secret you provide.
	MinPasswordLength = 8

	passwordSuffix    = "-password"
	defaultPasswordKy = "password"
	tokenPrefix       = "proacd."
	passwordAlphabet  = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	generatedLength   = 24

	maxFailures = 5
	lockout     = time.Minute
	forgetAfter = 15 * time.Minute
	maxTracked  = 1024
)

// ErrInvalidCredentials is returned for an unknown user, a disabled user and a wrong password alike,
// so that an answer never tells which user names exist.
var ErrInvalidCredentials = errors.New("invalid user name or password")

// ThrottledError is returned when a user name had too many failed attempts.
type ThrottledError struct{ RetryAfter time.Duration }

func (e *ThrottledError) Error() string {
	return fmt.Sprintf("too many failed attempts, try again in %s", e.RetryAfter.Round(time.Second))
}

// PasswordSecret returns the Secret name and key that hold the password of a user.
func PasswordSecret(u *gitopsv1alpha1.User) (name, key string) {
	name, key = u.Name+passwordSuffix, defaultPasswordKy
	if ref := u.Spec.PasswordSecretRef; ref != nil {
		name = ref.Name
		if ref.Key != "" {
			key = ref.Key
		}
	}
	return name, key
}

// GeneratePassword returns a random password that is easy to read and type: no characters that look alike.
func GeneratePassword() (string, error) {
	out := make([]byte, generatedLength)
	limit := big.NewInt(int64(len(passwordAlphabet)))
	for i := range out {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		out[i] = passwordAlphabet[n.Int64()]
	}
	return string(out), nil
}

// Session is what a successful sign in returns.
type Session struct {
	Token     string
	ExpiresAt time.Time
	Identity  Identity
}

// Local signs in the User resources of the hub with a user name and a password.
//
// A session is a token signed with a key only the hub knows. It names the user and carries a
// fingerprint of the password, so changing the password, disabling the user or deleting it ends
// every session at once. Groups are read from the User on each call, never from the token.
type Local struct {
	// Client reads Users and Secrets, without a cache that could be stale about a password change.
	Client client.Reader
	// Namespace is where the Users and their Secrets live.
	Namespace string
	// Key signs the tokens.
	Key []byte
	// TTL is how long a session lasts.
	TTL time.Duration
	// Now is the clock; tests replace it.
	Now func() time.Time

	mu    sync.Mutex
	tries map[string]*attempts
}

type attempts struct {
	fails int
	until time.Time
	last  time.Time
}

type claims struct {
	User     string `json:"u"`
	Expires  int64  `json:"e"`
	Password string `json:"p"`
}

func (l *Local) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Login checks the password and starts a session.
func (l *Local) Login(ctx context.Context, username, password string) (Session, error) {
	username = strings.TrimSpace(username)
	if wait := l.blocked(username); wait > 0 {
		return Session{}, &ThrottledError{RetryAfter: wait}
	}
	user, err := l.user(ctx, username)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// Spend the same time as for a real user, so that the answer time does not give the name away.
			l.same(password, "not-a-password")
			l.fail(username)
			return Session{}, ErrInvalidCredentials
		}
		return Session{}, err
	}
	stored, err := l.password(ctx, user)
	if err != nil {
		l.same(password, "not-a-password")
		l.fail(username)
		var missing *passwordError
		if errors.As(err, &missing) {
			return Session{}, ErrInvalidCredentials
		}
		return Session{}, err
	}
	if !l.same(password, stored) || user.Spec.Disabled {
		l.fail(username)
		return Session{}, ErrInvalidCredentials
	}
	l.clear(username)

	exp := l.now().Add(l.TTL)
	payload, err := json.Marshal(claims{User: user.Name, Expires: exp.Unix(), Password: l.fingerprint(stored)})
	if err != nil {
		return Session{}, err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	token := tokenPrefix + body + "." + base64.RawURLEncoding.EncodeToString(l.sign(body))
	return Session{Token: token, ExpiresAt: exp, Identity: identityOf(user)}, nil
}

// Verify turns a session token into the identity of the user, or fails with ErrUnauthenticated.
// A token that is not a ProaCD session is refused at once, so that it can be tried against another verifier.
func (l *Local) Verify(ctx context.Context, raw string) (Identity, error) {
	rest, ok := strings.CutPrefix(raw, tokenPrefix)
	if !ok {
		return Identity{}, ErrUnauthenticated
	}
	body, sig, ok := strings.Cut(rest, ".")
	if !ok {
		return Identity{}, ErrUnauthenticated
	}
	mac, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(mac, l.sign(body)) {
		return Identity{}, ErrUnauthenticated
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return Identity{}, ErrUnauthenticated
	}
	var c claims
	if err := json.Unmarshal(payload, &c); err != nil || l.now().Unix() >= c.Expires {
		return Identity{}, ErrUnauthenticated
	}
	user, err := l.user(ctx, c.User)
	if err != nil || user.Spec.Disabled {
		return Identity{}, ErrUnauthenticated
	}
	stored, err := l.password(ctx, user)
	if err != nil || subtle.ConstantTimeCompare([]byte(c.Password), []byte(l.fingerprint(stored))) != 1 {
		return Identity{}, ErrUnauthenticated
	}
	return identityOf(user), nil
}

func identityOf(u *gitopsv1alpha1.User) Identity {
	return Identity{Subject: u.Name, Email: u.Spec.Email, Name: u.Spec.DisplayName, Groups: slices.Clone(u.Spec.Groups)}
}

func (l *Local) user(ctx context.Context, name string) (*gitopsv1alpha1.User, error) {
	var u gitopsv1alpha1.User
	if name == "" || strings.ContainsAny(name, "/ ") {
		return nil, apierrors.NewNotFound(gitopsv1alpha1.GroupVersion.WithResource("users").GroupResource(), name)
	}
	if err := l.Client.Get(ctx, types.NamespacedName{Namespace: l.Namespace, Name: name}, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// passwordError says that a user has no usable password yet: nobody can sign in as them.
type passwordError struct{ msg string }

func (e *passwordError) Error() string { return e.msg }

func (l *Local) password(ctx context.Context, u *gitopsv1alpha1.User) (string, error) {
	name, key := PasswordSecret(u)
	var secret corev1.Secret
	if err := l.Client.Get(ctx, types.NamespacedName{Namespace: l.Namespace, Name: name}, &secret); err != nil {
		if apierrors.IsNotFound(err) {
			return "", &passwordError{fmt.Sprintf("secret %q not found", name)}
		}
		return "", err
	}
	pw := string(secret.Data[key])
	if len(pw) < MinPasswordLength {
		return "", &passwordError{fmt.Sprintf("secret %q has no key %q of at least %d characters", name, key, MinPasswordLength)}
	}
	return pw, nil
}

// same compares two passwords in constant time, whatever their lengths.
func (l *Local) same(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func (l *Local) sign(data string) []byte {
	m := hmac.New(sha256.New, l.Key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func (l *Local) fingerprint(password string) string {
	return hex.EncodeToString(l.sign("password:" + password))[:16]
}

// blocked returns how long a user name must wait, or zero.
func (l *Local) blocked(username string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if a := l.tries[strings.ToLower(username)]; a != nil && l.now().Before(a.until) {
		return a.until.Sub(l.now())
	}
	return 0
}

func (l *Local) fail(username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tries == nil {
		l.tries = map[string]*attempts{}
	}
	now := l.now()
	if len(l.tries) >= maxTracked {
		for k, a := range l.tries {
			if now.Sub(a.last) > forgetAfter {
				delete(l.tries, k)
			}
		}
	}
	key := strings.ToLower(username)
	a := l.tries[key]
	if a == nil {
		if len(l.tries) >= maxTracked {
			return // full of recent names: stop tracking new ones instead of growing
		}
		a = &attempts{}
		l.tries[key] = a
	}
	if now.Sub(a.last) > forgetAfter {
		a.fails = 0
	}
	a.last = now
	if a.fails++; a.fails >= maxFailures {
		a.fails = 0
		a.until = now.Add(lockout)
	}
}

func (l *Local) clear(username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.tries, strings.ToLower(username))
}

// Chain tries each verifier in turn and accepts the first identity.
type Chain []Verifier

// Verify implements Verifier.
func (c Chain) Verify(ctx context.Context, raw string) (Identity, error) {
	for _, v := range c {
		if id, err := v.Verify(ctx, raw); err == nil {
			return id, nil
		}
	}
	return Identity{}, ErrUnauthenticated
}

// SessionKeySecret is the Secret that holds the key that signs sessions.
const SessionKeySecret = "proacd-session-key"

// LoadOrCreateKey returns the key that signs sessions, creating it on first use. It is kept in a
// Secret so that every replica of the hub, and every restart, accepts the same sessions.
func LoadOrCreateKey(ctx context.Context, c client.Client, namespace string) ([]byte, error) {
	const field = "key"
	ref := types.NamespacedName{Namespace: namespace, Name: SessionKeySecret}
	for range 2 {
		var secret corev1.Secret
		err := c.Get(ctx, ref, &secret)
		if err == nil && len(secret.Data[field]) >= 32 {
			return secret.Data[field], nil
		}
		if err != nil && !apierrors.IsNotFound(err) {
			return nil, err
		}
		if err == nil {
			return nil, fmt.Errorf("secret %q has no key %q of at least 32 bytes", SessionKeySecret, field)
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		secret = corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: ref.Namespace, Name: ref.Name},
			Type:       corev1.SecretTypeOpaque,
			Data:       map[string][]byte{field: key},
		}
		if err := c.Create(ctx, &secret); err == nil {
			return key, nil
		} else if !apierrors.IsAlreadyExists(err) {
			return nil, err
		}
		// Another replica created it first: read theirs.
	}
	return nil, fmt.Errorf("could not load the session key")
}
