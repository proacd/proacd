package controller

import (
	"context"
	"fmt"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	"github.com/proacd/proacd/internal/tunnel"
)

// InClusterName is the name of the Cluster the hub itself runs in.
const InClusterName = "in-cluster"

// TargetCluster is the API of a cluster that applications are deployed to.
type TargetCluster struct {
	Dynamic dynamic.Interface
	Mapper  meta.RESTMapper
	// Discovery tells which Kubernetes version and API versions the cluster has. Helm charts
	// are rendered against them (kubeVersion constraints, .Capabilities.APIVersions).
	Discovery discovery.DiscoveryInterface
}

// ClusterResolver finds the API of a cluster by namespace and name.
type ClusterResolver interface {
	Resolve(ctx context.Context, namespace, name string) (*TargetCluster, error)
}

// InClusterResolver resolves only the cluster the hub runs in.
type InClusterResolver struct {
	target *TargetCluster
}

// NewInClusterResolver builds a resolver from the hub's own client configuration.
func NewInClusterResolver(cfg *rest.Config, mapper meta.RESTMapper) (*InClusterResolver, error) {
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	disc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &InClusterResolver{target: &TargetCluster{Dynamic: dyn, Mapper: mapper, Discovery: disc}}, nil
}

// Resolve implements ClusterResolver.
func (r *InClusterResolver) Resolve(_ context.Context, _, name string) (*TargetCluster, error) {
	if name != InClusterName {
		return nil, fmt.Errorf("cluster %q is not reachable: only %q is available here", name, InClusterName)
	}
	return r.target, nil
}

// HubResolver resolves "in-cluster" locally and every other cluster through its agent.
type HubResolver struct {
	Local ClusterResolver
	Hub   *tunnel.Hub

	mu    sync.Mutex
	cache map[tunnel.Key]*TargetCluster
}

// Resolve implements ClusterResolver.
func (r *HubResolver) Resolve(ctx context.Context, namespace, name string) (*TargetCluster, error) {
	if name == InClusterName && r.Local != nil {
		return r.Local.Resolve(ctx, namespace, name)
	}
	key := tunnel.Key{Namespace: namespace, Name: name}
	if _, ok := r.Hub.Connected(key); !ok {
		return nil, fmt.Errorf("the agent of cluster %q is not connected", name)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.cache[key]; ok {
		return t, nil
	}

	// The transport ignores the host: every request goes to the agent, which
	// sends it to its own API server.
	cfg := &rest.Config{
		Host:      "https://" + name + ".agent.invalid",
		Transport: r.Hub.RoundTripper(key),
		QPS:       50,
		Burst:     100,
		Timeout:   60 * time.Second,
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	mapper, err := apiutil.NewDynamicRESTMapper(cfg, httpClient)
	if err != nil {
		return nil, err
	}
	disc, err := discovery.NewDiscoveryClientForConfigAndClient(cfg, httpClient)
	if err != nil {
		return nil, err
	}
	t := &TargetCluster{Dynamic: dyn, Mapper: mapper, Discovery: disc}
	if r.cache == nil {
		r.cache = map[tunnel.Key]*TargetCluster{}
	}
	r.cache[key] = t
	return t, nil
}
