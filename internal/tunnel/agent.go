package tunnel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-logr/logr"
)

const (
	minBackoff        = time.Second
	maxBackoff        = 30 * time.Second
	stableAfter       = 30 * time.Second
	maxParallel       = 16
	apiRequestTimeout = 60 * time.Second
)

// allowedPrefixes are the only API paths an agent will serve. They are the
// resource and discovery endpoints; nothing else is reachable through the hub.
var allowedPrefixes = []string{"/api", "/apis", "/version", "/openapi/", "/healthz", "/readyz"}

// allowedMethods are the only verbs an agent will send to the API server.
var allowedMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// forwardedRequestHeaders are the only request headers passed on to the API
// server. Impersonation and authorization headers are never forwarded: the
// agent always acts as its own service account.
var forwardedRequestHeaders = []string{"Accept", "Content-Type", "User-Agent", "If-Match", "If-None-Match"}

var returnedResponseHeaders = []string{"Content-Type", "Etag"}

// Agent keeps a connection to the hub and executes the API requests it receives.
type Agent struct {
	// HubURL is the address of the hub's agent endpoint, for example https://hub.example.com/connect.
	HubURL    string
	Namespace string
	Cluster   string
	Token     string

	// APIServer is the base URL of the local Kubernetes API server.
	APIServer string
	// Transport reaches the local API server, with the agent's own credentials.
	Transport http.RoundTripper

	Version string
	// KubernetesVersion reports the version of the local cluster. Optional.
	KubernetesVersion func(ctx context.Context) (string, error)

	Log logr.Logger
}

// Run connects to the hub and reconnects, with a growing delay, until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	if a.HubURL == "" || a.Namespace == "" || a.Cluster == "" || a.Token == "" {
		return errors.New("the hub URL, namespace, cluster and token are required")
	}
	backoff := minBackoff
	for {
		started := time.Now()
		err := a.connect(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(started) > stableAfter {
			backoff = minBackoff
		}
		a.Log.Info("Disconnected from the hub", "error", fmt.Sprint(err), "retryIn", backoff.String())

		wait := backoff/2 + rand.N(backoff/2+1)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (a *Agent) connect(ctx context.Context) error {
	u, err := url.Parse(a.HubURL)
	if err != nil {
		return fmt.Errorf("hub URL: %w", err)
	}
	q := u.Query()
	q.Set("namespace", a.Namespace)
	q.Set("cluster", a.Cluster)
	u.RawQuery = q.Encode()

	conn, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + a.Token}},
	})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return errors.New("the hub rejected the token")
		}
		return err
	}
	conn.SetReadLimit(maxBody * 2)
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

	hello := frame{Type: typeHello, AgentVersion: a.Version}
	if a.KubernetesVersion != nil {
		if v, err := a.KubernetesVersion(ctx); err == nil {
			hello.KubernetesVersion = v
		}
	}
	if err := wsjson.Write(ctx, conn, hello); err != nil {
		return err
	}
	a.Log.Info("Connected to the hub", "cluster", a.Namespace+"/"+a.Cluster)

	var (
		writeMu sync.Mutex
		wg      sync.WaitGroup
		sem     = make(chan struct{}, maxParallel)
	)
	defer wg.Wait()

	for {
		var f frame
		if err := wsjson.Read(ctx, conn, &f); err != nil {
			return err
		}
		if f.Type != typeRequest {
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			resp := a.handle(ctx, f)
			writeMu.Lock()
			defer writeMu.Unlock()
			wctx, cancel := context.WithTimeout(ctx, writeTimeout)
			defer cancel()
			if err := wsjson.Write(wctx, conn, resp); err != nil {
				a.Log.Info("Could not send a response to the hub", "error", err.Error())
				_ = conn.Close(websocket.StatusInternalError, "write failed")
			}
		}()
	}
}

// handle executes one request against the local API server.
func (a *Agent) handle(ctx context.Context, f frame) frame {
	out := frame{Type: typeResponse, ID: f.ID}

	if err := checkRequest(f); err != nil {
		out.Error = err.Error()
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, apiRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, f.Method, strings.TrimRight(a.APIServer, "/")+f.Path, bytes.NewReader(f.Body))
	if err != nil {
		out.Error = err.Error()
		return out
	}
	for _, h := range forwardedRequestHeaders {
		if v := f.Header[h]; len(v) > 0 {
			req.Header[h] = v
		}
	}

	client := &http.Client{
		Transport:     a.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if len(body) > maxBody {
		out.Error = "the response is too large for the tunnel"
		return out
	}

	out.Status = resp.StatusCode
	out.Body = body
	out.Header = map[string][]string{}
	for _, h := range returnedResponseHeaders {
		if v := resp.Header.Values(h); len(v) > 0 {
			out.Header[h] = v
		}
	}
	return out
}

// checkRequest rejects anything that is not an ordinary API call.
func checkRequest(f frame) error {
	if !slices.Contains(allowedMethods, f.Method) {
		return fmt.Errorf("method %q is not allowed", f.Method)
	}
	u, err := url.ParseRequestURI(f.Path)
	if err != nil || u.Host != "" || u.Scheme != "" {
		return fmt.Errorf("invalid path %q", f.Path)
	}
	if path.Clean(u.Path) != u.Path && path.Clean(u.Path)+"/" != u.Path {
		return fmt.Errorf("path %q is not normalized", u.Path)
	}
	for _, p := range allowedPrefixes {
		if u.Path == p || strings.HasPrefix(u.Path, strings.TrimSuffix(p, "/")+"/") {
			// Streaming and upgrade endpoints cannot cross a request and response tunnel.
			if q := u.Query(); q.Get("watch") == "true" || q.Get("watch") == "1" {
				return errors.New("watch requests are not supported")
			}
			for _, sub := range []string{"/exec", "/attach", "/portforward", "/proxy", "/log"} {
				if strings.HasSuffix(u.Path, sub) || strings.Contains(u.Path, sub+"/") {
					return fmt.Errorf("the %s subresource is not allowed", sub)
				}
			}
			return nil
		}
	}
	return fmt.Errorf("path %q is not allowed", u.Path)
}
