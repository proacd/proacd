package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

const ns = "proacd-system"

func newLocal(t *testing.T, objs ...client.Object) (*Local, client.Client, *time.Time) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := gitopsv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	now := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	return &Local{Client: c, Namespace: ns, Key: []byte(strings.Repeat("k", 32)), TTL: time.Hour, Now: func() time.Time { return now }}, c, &now
}

func user(name string, groups ...string) *gitopsv1alpha1.User {
	return &gitopsv1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec:       gitopsv1alpha1.UserSpec{DisplayName: "Dana D", Email: "dana@example.com", Groups: groups},
	}
}

func password(name, pw string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name + "-password", Namespace: ns},
		Data:       map[string][]byte{"password": []byte(pw)},
	}
}

func TestLoginAndVerify(t *testing.T) {
	l, _, _ := newLocal(t, user("dana", "nginx-devs"), password("dana", "s3cret-pass"))
	s, err := l.Login(context.Background(), "dana", "s3cret-pass")
	if err != nil {
		t.Fatal(err)
	}
	if s.Identity.Subject != "dana" || s.Identity.Email != "dana@example.com" {
		t.Fatalf("identity = %+v", s.Identity)
	}
	id, err := l.Verify(context.Background(), s.Token)
	if err != nil {
		t.Fatal(err)
	}
	if id.Subject != "dana" || len(id.Groups) != 1 || id.Groups[0] != "nginx-devs" {
		t.Fatalf("verified identity = %+v", id)
	}
}

func TestLoginRefusesWithoutSayingWhy(t *testing.T) {
	off := user("off")
	off.Spec.Disabled = true
	l, _, _ := newLocal(t, user("dana"), password("dana", "s3cret-pass"), off, password("off", "s3cret-pass"), user("nopw"))
	for name, creds := range map[string][2]string{
		"wrong password": {"dana", "nope"},
		"unknown user":   {"ghost", "s3cret-pass"},
		"disabled user":  {"off", "s3cret-pass"},
		"no password":    {"nopw", "anything"},
	} {
		if _, err := l.Login(context.Background(), creds[0], creds[1]); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s: error = %v, want ErrInvalidCredentials", name, err)
		}
	}
}

func TestTooManyFailuresLockTheUserOutForAWhile(t *testing.T) {
	l, _, now := newLocal(t, user("dana"), password("dana", "s3cret-pass"))
	for range maxFailures {
		_, _ = l.Login(context.Background(), "dana", "wrong")
	}
	_, err := l.Login(context.Background(), "dana", "s3cret-pass")
	if _, ok := errors.AsType[*ThrottledError](err); !ok {
		t.Fatalf("error = %v, want ThrottledError: even the right password waits", err)
	}
	*now = now.Add(lockout + time.Second)
	if _, err := l.Login(context.Background(), "dana", "s3cret-pass"); err != nil {
		t.Fatalf("after the lockout: %v", err)
	}
}

func TestSessionEnds(t *testing.T) {
	ctx := context.Background()
	newSession := func(t *testing.T) (*Local, client.Client, *time.Time, string) {
		l, c, now := newLocal(t, user("dana", "nginx-devs"), password("dana", "s3cret-pass"))
		s, err := l.Login(ctx, "dana", "s3cret-pass")
		if err != nil {
			t.Fatal(err)
		}
		return l, c, now, s.Token
	}

	t.Run("when it expires", func(t *testing.T) {
		l, _, now, tok := newSession(t)
		*now = now.Add(2 * time.Hour)
		if _, err := l.Verify(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("when the password changes", func(t *testing.T) {
		l, c, _, tok := newSession(t)
		secret := password("dana", "another-pass")
		if err := c.Update(ctx, secret); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Verify(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("when the user is disabled", func(t *testing.T) {
		l, c, _, tok := newSession(t)
		u := user("dana")
		if err := c.Get(ctx, client.ObjectKeyFromObject(u), u); err != nil {
			t.Fatal(err)
		}
		u.Spec.Disabled = true
		if err := c.Update(ctx, u); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Verify(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("when the user is deleted", func(t *testing.T) {
		l, c, _, tok := newSession(t)
		if err := c.Delete(ctx, user("dana")); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Verify(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("the groups come from the user, not from the token", func(t *testing.T) {
		l, c, _, tok := newSession(t)
		u := user("dana")
		if err := c.Get(ctx, client.ObjectKeyFromObject(u), u); err != nil {
			t.Fatal(err)
		}
		u.Spec.Groups = []string{"nginx-release"}
		if err := c.Update(ctx, u); err != nil {
			t.Fatal(err)
		}
		id, err := l.Verify(ctx, tok)
		if err != nil || len(id.Groups) != 1 || id.Groups[0] != "nginx-release" {
			t.Fatalf("identity = %+v, error = %v", id, err)
		}
	})
}

func TestForgedTokensAreRefused(t *testing.T) {
	ctx := context.Background()
	l, _, _ := newLocal(t, user("dana"), password("dana", "s3cret-pass"))
	s, err := l.Login(ctx, "dana", "s3cret-pass")
	if err != nil {
		t.Fatal(err)
	}
	other := &Local{Client: l.Client, Namespace: ns, Key: []byte(strings.Repeat("x", 32)), TTL: time.Hour, Now: l.Now}
	forged, _ := other.Login(ctx, "dana", "s3cret-pass")
	body, _, _ := strings.Cut(strings.TrimPrefix(s.Token, tokenPrefix), ".")
	for name, tok := range map[string]string{
		"signed with another key": forged.Token,
		"signature removed":       tokenPrefix + body + ".",
		"not a session":           "eyJhbGciOiJSUzI1NiJ9.e30.abc",
		"empty":                   "",
	} {
		if _, err := l.Verify(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestChainTriesEveryVerifier(t *testing.T) {
	ctx := context.Background()
	l, _, _ := newLocal(t, user("dana"), password("dana", "s3cret-pass"))
	s, _ := l.Login(ctx, "dana", "s3cret-pass")
	chain := Chain{rejecting{}, l}
	if _, err := chain.Verify(ctx, s.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := (Chain{rejecting{}}).Verify(ctx, s.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("error = %v", err)
	}
}

type rejecting struct{}

func (rejecting) Verify(context.Context, string) (Identity, error) {
	return Identity{}, ErrUnauthenticated
}

func TestGeneratedPasswords(t *testing.T) {
	a, err := GeneratePassword()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := GeneratePassword()
	if len(a) != generatedLength || a == b {
		t.Fatalf("passwords %q and %q", a, b)
	}
	if strings.ContainsAny(a, "0O1lI") {
		t.Fatalf("%q has characters that look alike", a)
	}
}

func TestSessionKeyIsCreatedOnceAndShared(t *testing.T) {
	_, c, _ := newLocal(t)
	first, err := LoadOrCreateKey(context.Background(), c, ns)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreateKey(context.Background(), c, ns)
	if err != nil || string(first) != string(second) || len(first) < 32 {
		t.Fatalf("keys differ or are short: %v", err)
	}
}
