// Package tunnel connects the hub to the agents running in other clusters.
//
// The agent dials the hub, so a cluster only needs outbound access and the hub
// never stores credentials of the clusters it manages. Once connected, the hub
// sends the Kubernetes API requests it needs over that connection and the agent
// executes them with its own service account.
package tunnel

import (
	"errors"
	"fmt"
)

// Frame types.
const (
	typeHello    = "hello"
	typeRequest  = "request"
	typeResponse = "response"
)

// maxBody is the largest request or response body that crosses the tunnel.
const maxBody = 32 << 20

// ErrNotConnected is returned when no agent is connected for a cluster.
var ErrNotConnected = errors.New("the cluster agent is not connected")

// Key identifies a Cluster resource.
type Key struct {
	Namespace string
	Name      string
}

func (k Key) String() string { return fmt.Sprintf("%s/%s", k.Namespace, k.Name) }

// frame is the only message that travels over the connection, encoded as JSON.
type frame struct {
	Type string `json:"type"`
	ID   uint64 `json:"id,omitempty"`

	// hello, sent by the agent right after it connects.
	AgentVersion      string `json:"agentVersion,omitempty"`
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`

	// request, sent by the hub.
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"` // path and query

	// response, sent by the agent.
	Status int `json:"status,omitempty"`

	// request and response.
	Header map[string][]string `json:"header,omitempty"`
	Body   []byte              `json:"body,omitempty"`

	// Error is set on a response when the agent could not reach the API server.
	Error string `json:"error,omitempty"`
}
