package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

// Client calls the REST API of the hub.
type Client struct {
	Server string
	// Token returns the ID token to send. It is called for every request, so it can refresh.
	Token func(ctx context.Context) (string, error)
	HTTP  *http.Client
}

// APIError is an error answer of the hub.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status) }

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Server, "/")+path, body)
	if err != nil {
		return err
	}
	token, err := c.Token(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		if resp.StatusCode == http.StatusUnauthorized {
			msg += " (run `proa login` again)"
		}
		return &APIError{Status: resp.StatusCode, Message: msg}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// Me is the answer of GET /api/v1/me.
type Me struct {
	Identity struct {
		Subject string   `json:"subject"`
		Email   string   `json:"email"`
		Name    string   `json:"name"`
		Groups  []string `json:"groups"`
	} `json:"identity"`
	Admin    bool `json:"admin"`
	Projects []struct {
		Namespace   string   `json:"namespace"`
		Name        string   `json:"name"`
		Permissions []string `json:"permissions"`
	} `json:"projects"`
}

// Me describes the signed in user.
func (c *Client) Me(ctx context.Context) (*Me, error) {
	var out Me
	return &out, c.do(ctx, http.MethodGet, "/api/v1/me", nil, &out)
}

// Applications lists the applications the user may see.
func (c *Client) Applications(ctx context.Context) ([]gitopsv1alpha1.Application, error) {
	var out struct {
		Items []gitopsv1alpha1.Application `json:"items"`
	}
	return out.Items, c.do(ctx, http.MethodGet, "/api/v1/applications", nil, &out)
}

// Application reads one application.
func (c *Client) Application(ctx context.Context, namespace, name string) (*gitopsv1alpha1.Application, error) {
	var out gitopsv1alpha1.Application
	return &out, c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/namespaces/%s/applications/%s", esc(namespace), esc(name)), nil, &out)
}

// Sync asks for one sync of an application.
func (c *Client) Sync(ctx context.Context, namespace, name string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/v1/namespaces/%s/applications/%s/sync", esc(namespace), esc(name)), nil, nil)
}

// Rollback syncs an application to an earlier sync of its history. With pause, automatic sync is turned off first.
func (c *Client) Rollback(ctx context.Context, namespace, name string, id int64, pause bool) error {
	path := fmt.Sprintf("/api/v1/namespaces/%s/applications/%s/rollback", esc(namespace), esc(name))
	return c.do(ctx, http.MethodPost, path, map[string]any{"id": id, "pauseAutoSync": pause}, nil)
}

// PauseApplication stops the automatic sync of an application, or resumes it.
func (c *Client) PauseApplication(ctx context.Context, namespace, name string, paused bool) error {
	path := fmt.Sprintf("/api/v1/namespaces/%s/applications/%s/pause", esc(namespace), esc(name))
	return c.do(ctx, http.MethodPost, path, map[string]bool{"paused": paused}, nil)
}

// TreeNode is one object of what an application runs in its cluster.
type TreeNode struct {
	Group     string      `json:"group,omitempty"`
	Version   string      `json:"version"`
	Kind      string      `json:"kind"`
	Namespace string      `json:"namespace,omitempty"`
	Name      string      `json:"name"`
	Health    string      `json:"health"`
	Children  []*TreeNode `json:"children,omitempty"`
}

// Tree reads what an application runs in its cluster, with what the workloads own.
func (c *Client) Tree(ctx context.Context, namespace, name string) ([]*TreeNode, error) {
	var out struct {
		Nodes []*TreeNode `json:"nodes"`
	}
	path := fmt.Sprintf("/api/v1/namespaces/%s/applications/%s/tree", esc(namespace), esc(name))
	return out.Nodes, c.do(ctx, http.MethodGet, path, nil, &out)
}

// Resource reads the YAML of one object of an application, as it is in the cluster.
func (c *Client) Resource(ctx context.Context, namespace, name string, n TreeNode) (string, error) {
	q := url.Values{"group": {n.Group}, "version": {n.Version}, "kind": {n.Kind}, "namespace": {n.Namespace}, "name": {n.Name}}
	var out struct {
		YAML string `json:"yaml"`
	}
	path := fmt.Sprintf("/api/v1/namespaces/%s/applications/%s/resource?%s", esc(namespace), esc(name), q.Encode())
	return out.YAML, c.do(ctx, http.MethodGet, path, nil, &out)
}

// Pipelines lists the pipelines the user may see.
func (c *Client) Pipelines(ctx context.Context) ([]gitopsv1alpha1.Pipeline, error) {
	var out struct {
		Items []gitopsv1alpha1.Pipeline `json:"items"`
	}
	return out.Items, c.do(ctx, http.MethodGet, "/api/v1/pipelines", nil, &out)
}

// Pipeline reads one pipeline.
func (c *Client) Pipeline(ctx context.Context, namespace, name string) (*gitopsv1alpha1.Pipeline, error) {
	var out gitopsv1alpha1.Pipeline
	return &out, c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/namespaces/%s/pipelines/%s", esc(namespace), esc(name)), nil, &out)
}

// Approve approves the pending change of a stage.
func (c *Client) Approve(ctx context.Context, namespace, name, stage, proposal, tag, commit string) error {
	path := fmt.Sprintf("/api/v1/namespaces/%s/pipelines/%s/stages/%s/approve", esc(namespace), esc(name), esc(stage))
	body := map[string]string{"proposal": proposal}
	if tag != "" {
		body["tag"] = tag
	}
	if commit != "" {
		body["commit"] = commit
	}
	return c.do(ctx, http.MethodPost, path, body, nil)
}

// PromoteNow skips the wait before a stage receives its pending change.
func (c *Client) PromoteNow(ctx context.Context, namespace, name, stage, proposal string) error {
	path := fmt.Sprintf("/api/v1/namespaces/%s/pipelines/%s/stages/%s/promote", esc(namespace), esc(name), esc(stage))
	return c.do(ctx, http.MethodPost, path, map[string]string{"proposal": proposal}, nil)
}

// Pause freezes a pipeline, or resumes it.
func (c *Client) Pause(ctx context.Context, namespace, name string, paused bool) error {
	path := fmt.Sprintf("/api/v1/namespaces/%s/pipelines/%s/pause", esc(namespace), esc(name))
	return c.do(ctx, http.MethodPost, path, map[string]bool{"paused": paused}, nil)
}

// Clusters lists the registered clusters.
func (c *Client) Clusters(ctx context.Context) ([]gitopsv1alpha1.Cluster, error) {
	var out struct {
		Items []gitopsv1alpha1.Cluster `json:"items"`
	}
	return out.Items, c.do(ctx, http.MethodGet, "/api/v1/clusters", nil, &out)
}

func esc(s string) string { return url.PathEscape(s) }
