package tunnel

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-logr/logr"
)

var testKey = Key{Namespace: "default", Name: "dev"}

const testToken = "secret"

// fakeKube records what reaches the API server and answers a few paths.
type fakeKube struct {
	mu      sync.Mutex
	headers []http.Header
}

func (f *fakeKube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.headers = append(f.headers, r.Header.Clone())
	f.mu.Unlock()
	switch {
	case r.URL.Path == "/api/v1/namespaces/x/configmaps/found":
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"ConfigMap"}`)
	case r.URL.Path == "/api/v1/namespaces/x/configmaps" && r.Method == http.MethodPost:
		b, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(append([]byte("echo:"), b...))
	default:
		http.NotFound(w, r)
	}
}

type env struct {
	hub  *Hub
	kube *fakeKube
	srv  *httptest.Server
}

// start runs a hub and one agent connected to it, and waits until the agent is registered.
func start(t *testing.T) *env {
	t.Helper()
	e := &env{kube: &fakeKube{}}
	e.hub = NewHub(func(_ context.Context, k Key, tok string) bool { return k == testKey && tok == testToken })
	e.srv = httptest.NewServer(e.hub)
	kubeSrv := httptest.NewServer(e.kube)
	t.Cleanup(func() { e.srv.Close(); kubeSrv.Close() })

	e.connect(t, testToken, kubeSrv.URL, "v-test")
	return e
}

// connect starts an agent and returns once the hub shows it as connected.
func (e *env) connect(t *testing.T, token, kubeURL, version string) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a := &Agent{
		HubURL: e.srv.URL, Namespace: testKey.Namespace, Cluster: testKey.Name, Token: token,
		APIServer: kubeURL, Transport: http.DefaultTransport, Version: version,
		KubernetesVersion: func(context.Context) (string, error) { return "v1.99.0", nil },
		Log:               logr.Discard(),
	}
	go func() { _ = a.Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := e.hub.Connected(testKey); ok && info.AgentVersion == version {
			return cancel
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the agent did not connect")
	return cancel
}

func (e *env) do(t *testing.T, method, path, body string, header http.Header) (*http.Response, string, error) {
	t.Helper()
	req, _ := http.NewRequest(method, "http://cluster.invalid"+path, strings.NewReader(body))
	maps.Copy(req.Header, header)
	resp, err := (&http.Client{Transport: e.hub.RoundTripper(testKey)}).Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b), nil
}

func TestRoundTrip(t *testing.T) {
	e := start(t)

	info, _ := e.hub.Connected(testKey)
	if info.KubernetesVersion != "v1.99.0" || info.AgentVersion != "v-test" {
		t.Errorf("info = %+v", info)
	}

	resp, body, err := e.do(t, http.MethodGet, "/api/v1/namespaces/x/configmaps/found", "", nil)
	if err != nil || resp.StatusCode != 200 || body != `{"kind":"ConfigMap"}` {
		t.Fatalf("GET: %v %v %q", err, resp, body)
	}
	if resp.Header.Get("Content-Type") != "application/json" {
		t.Errorf("content type = %q", resp.Header.Get("Content-Type"))
	}

	resp, body, err = e.do(t, http.MethodPost, "/api/v1/namespaces/x/configmaps", "payload", nil)
	if err != nil || resp.StatusCode != 201 || body != "echo:payload" {
		t.Fatalf("POST: %v %v %q", err, resp, body)
	}

	resp, _, err = e.do(t, http.MethodGet, "/api/v1/namespaces/x/configmaps/missing", "", nil)
	if err != nil || resp.StatusCode != 404 {
		t.Fatalf("a 404 from the API server must reach the caller as a response: %v %v", err, resp)
	}
}

func TestConcurrentRequests(t *testing.T) {
	e := start(t)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			_, body, err := e.do(t, http.MethodPost, "/api/v1/namespaces/x/configmaps", "p", nil)
			if err != nil || body != "echo:p" {
				t.Errorf("err=%v body=%q", err, body)
			}
		})
	}
	wg.Wait()
}

func TestRejectedAndForwardedHeaders(t *testing.T) {
	e := start(t)
	_, _, err := e.do(t, http.MethodGet, "/api/v1/namespaces/x/configmaps/found", "", http.Header{
		"Impersonate-User": []string{"admin"},
		"Authorization":    []string{"Bearer stolen"},
		"Accept":           []string{"application/json"},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.kube.mu.Lock()
	defer e.kube.mu.Unlock()
	got := e.kube.headers[len(e.kube.headers)-1]
	if got.Get("Impersonate-User") != "" || got.Get("Authorization") != "" {
		t.Errorf("identity headers must not be forwarded: %v", got)
	}
	if got.Get("Accept") != "application/json" {
		t.Errorf("Accept = %q", got.Get("Accept"))
	}
}

func TestForbiddenRequests(t *testing.T) {
	e := start(t)
	tests := []struct{ name, method, path string }{
		{"unknown prefix", http.MethodGet, "/metrics"},
		{"exec", http.MethodPost, "/api/v1/namespaces/x/pods/p/exec"},
		{"logs", http.MethodGet, "/api/v1/namespaces/x/pods/p/log"},
		{"watch", http.MethodGet, "/api/v1/configmaps?watch=true"},
		{"traversal", http.MethodGet, "/api/../metrics"},
		{"bad method", http.MethodHead, "/api/v1/namespaces"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := e.do(t, tt.method, tt.path, "", nil)
			if err == nil || !strings.Contains(err.Error(), "agent:") {
				t.Fatalf("expected the agent to refuse, got %v", err)
			}
		})
	}
}

func TestNotConnected(t *testing.T) {
	hub := NewHub(func(context.Context, Key, string) bool { return true })
	req, _ := http.NewRequest(http.MethodGet, "http://cluster.invalid/api", nil)
	_, err := hub.RoundTripper(testKey).RoundTrip(req)
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := hub.Connected(testKey); ok {
		t.Error("nothing is connected")
	}
}

func TestAuthentication(t *testing.T) {
	e := start(t)
	dial := func(query, auth string) *http.Response {
		h := http.Header{}
		if auth != "" {
			h.Set("Authorization", auth)
		}
		_, resp, err := websocket.Dial(context.Background(), e.srv.URL+"?"+query, &websocket.DialOptions{HTTPHeader: h})
		if err == nil {
			t.Fatal("the connection must be refused")
		}
		return resp
	}
	for name, tc := range map[string]struct{ query, auth string }{
		"wrong token":   {"namespace=default&cluster=dev", "Bearer nope"},
		"no token":      {"namespace=default&cluster=dev", ""},
		"other cluster": {"namespace=default&cluster=prod", "Bearer secret"},
		"no cluster":    {"", "Bearer secret"},
	} {
		if resp := dial(tc.query, tc.auth); resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: response = %v", name, resp)
		}
	}
}

func TestReconnectReplacesTheSession(t *testing.T) {
	e := start(t)
	kube2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "second") }))
	defer kube2.Close()

	e.connect(t, "secret", kube2.URL, "v-second")

	_, body, err := e.do(t, http.MethodGet, "/api/v1/namespaces", "", nil)
	if err != nil || body != "second" {
		t.Fatalf("the newest agent must answer: err=%v body=%q", err, body)
	}
}

func TestDisconnectIsReportedAndRecovers(t *testing.T) {
	e := start(t)
	kube := httptest.NewServer(e.kube)
	defer kube.Close()
	cancel := e.connect(t, "secret", kube.URL, "v-gone")

	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, ok := e.hub.Connected(testKey); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the hub still shows the agent as connected")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The event channel must have been told about the changes.
	select {
	case k := <-e.hub.Events():
		if k != testKey {
			t.Errorf("event for %v", k)
		}
	default:
		t.Error("expected an event")
	}
}
