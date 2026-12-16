package tunnel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	helloTimeout = 10 * time.Second
	pingInterval = 20 * time.Second
	pingTimeout  = 10 * time.Second
	writeTimeout = 30 * time.Second
)

// Info describes a connected agent.
type Info struct {
	AgentVersion      string
	KubernetesVersion string
	ConnectedAt       time.Time
	LastSeen          time.Time
}

// Verifier decides whether a token may connect as a cluster.
type Verifier func(ctx context.Context, key Key, token string) bool

// Hub accepts agent connections and sends API requests to them.
type Hub struct {
	verify Verifier

	mu       sync.RWMutex
	sessions map[Key]*session
	events   chan Key
}

// NewHub creates a hub. Agents are accepted only when verify says so.
func NewHub(verify Verifier) *Hub {
	return &Hub{verify: verify, sessions: map[Key]*session{}, events: make(chan Key, 64)}
}

// Events delivers a key whenever an agent connects or disconnects.
// Events are dropped when nobody keeps up; consumers should also resync on a timer.
func (h *Hub) Events() <-chan Key { return h.events }

func (h *Hub) emit(k Key) {
	select {
	case h.events <- k:
	default:
	}
}

// Connected reports the agent of a cluster, if one is connected.
func (h *Hub) Connected(k Key) (Info, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	s, ok := h.sessions[k]
	if !ok {
		return Info{}, false
	}
	return s.snapshot(), true
}

// RoundTripper sends HTTP requests to the API server of a cluster through its agent.
// The session is looked up on every call, so the value stays valid across reconnections.
func (h *Hub) RoundTripper(k Key) http.RoundTripper {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		h.mu.RLock()
		s := h.sessions[k]
		h.mu.RUnlock()
		if s == nil {
			return nil, fmt.Errorf("%w: %s", ErrNotConnected, k)
		}
		return s.roundTrip(req)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// ServeHTTP handles an agent connection: GET with the query parameters
// "namespace" and "cluster" and the header "Authorization: Bearer <token>".
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := Key{Namespace: r.URL.Query().Get("namespace"), Name: r.URL.Query().Get("cluster")}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if key.Namespace == "" || key.Name == "" || !ok || token == "" {
		http.Error(w, "namespace, cluster and a bearer token are required", http.StatusUnauthorized)
		return
	}
	if !h.verify(r.Context(), key, token) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept already answered
	}
	conn.SetReadLimit(maxBody * 2)

	helloCtx, cancel := context.WithTimeout(r.Context(), helloTimeout)
	var hello frame
	err = wsjson.Read(helloCtx, conn, &hello)
	cancel()
	if err != nil || hello.Type != typeHello {
		_ = conn.Close(websocket.StatusPolicyViolation, "a hello frame must come first")
		return
	}

	s := newSession(conn, hello)
	h.mu.Lock()
	old := h.sessions[key]
	h.sessions[key] = s
	h.mu.Unlock()
	if old != nil {
		old.close(websocket.StatusPolicyViolation, "replaced by a new connection")
	}
	h.emit(key)

	// The request context ends when the handler returns, which is when the session is over.
	s.run(r.Context())

	h.mu.Lock()
	if h.sessions[key] == s {
		delete(h.sessions, key)
	}
	h.mu.Unlock()
	h.emit(key)
}

// session is one connected agent.
type session struct {
	conn    *websocket.Conn
	writeMu sync.Mutex

	mu      sync.Mutex
	pending map[uint64]chan *frame
	info    Info

	nextID atomic.Uint64
	done   chan struct{}
	once   sync.Once
}

func newSession(conn *websocket.Conn, hello frame) *session {
	now := time.Now()
	return &session{
		conn:    conn,
		pending: map[uint64]chan *frame{},
		done:    make(chan struct{}),
		info: Info{
			AgentVersion: hello.AgentVersion, KubernetesVersion: hello.KubernetesVersion,
			ConnectedAt: now, LastSeen: now,
		},
	}
}

func (s *session) snapshot() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

func (s *session) touch() {
	s.mu.Lock()
	s.info.LastSeen = time.Now()
	s.mu.Unlock()
}

func (s *session) close(code websocket.StatusCode, reason string) {
	s.once.Do(func() {
		close(s.done)
		_ = s.conn.Close(code, reason)
	})
}

// run reads responses and keeps the connection alive until it breaks.
func (s *session) run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer s.close(websocket.StatusNormalClosure, "")

	go func() {
		t := time.NewTicker(pingInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.done:
				return
			case <-t.C:
				pctx, pcancel := context.WithTimeout(ctx, pingTimeout)
				err := s.conn.Ping(pctx)
				pcancel()
				if err != nil {
					s.close(websocket.StatusGoingAway, "ping failed")
					return
				}
				s.touch()
			}
		}
	}()

	for {
		var f frame
		if err := wsjson.Read(ctx, s.conn, &f); err != nil {
			return
		}
		s.touch()
		if f.Type != typeResponse {
			continue
		}
		s.mu.Lock()
		ch := s.pending[f.ID]
		delete(s.pending, f.ID)
		s.mu.Unlock()
		if ch != nil {
			ch <- &f
		}
	}
}

func (s *session) roundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		b, err := io.ReadAll(io.LimitReader(req.Body, maxBody+1))
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(b) > maxBody {
			return nil, errors.New("the request body is too large for the tunnel")
		}
		body = b
	}

	id := s.nextID.Add(1)
	ch := make(chan *frame, 1)
	s.mu.Lock()
	s.pending[id] = ch
	s.mu.Unlock()
	forget := func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}

	out := frame{
		Type: typeRequest, ID: id, Method: req.Method, Path: req.URL.RequestURI(),
		Header: req.Header, Body: body,
	}
	if err := s.write(req.Context(), out); err != nil {
		forget()
		return nil, fmt.Errorf("sending the request to the agent: %w", err)
	}

	select {
	case f := <-ch:
		if f.Error != "" {
			return nil, fmt.Errorf("agent: %s", f.Error)
		}
		return &http.Response{
			Status:        fmt.Sprintf("%d %s", f.Status, http.StatusText(f.Status)),
			StatusCode:    f.Status,
			Proto:         "HTTP/1.1",
			ProtoMajor:    1,
			ProtoMinor:    1,
			Header:        http.Header(f.Header),
			Body:          io.NopCloser(bytes.NewReader(f.Body)),
			ContentLength: int64(len(f.Body)),
			Request:       req,
		}, nil
	case <-req.Context().Done():
		forget()
		return nil, req.Context().Err()
	case <-s.done:
		forget()
		return nil, fmt.Errorf("%w: the connection closed", ErrNotConnected)
	}
}

func (s *session) write(ctx context.Context, f frame) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return wsjson.Write(wctx, s.conn, f)
}
