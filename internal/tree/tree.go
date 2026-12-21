// Package tree reads what an Application runs in its cluster as a tree: the resources it manages, and
// under the workloads the objects they created, down to the Pods.
package tree

import (
	"context"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/engine"
)

const (
	kindPod         = "Pod"
	kindSecret      = "Secret"
	kindReplicaSet  = "ReplicaSet"
	kindJob         = "Job"
	kindDeployment  = "Deployment"
	kindStatefulSet = "StatefulSet"
	kindDaemonSet   = "DaemonSet"
	groupApps       = "apps"
	// maxDepth keeps a loop of owner references from running away; real trees are three levels deep.
	maxDepth = 5
	// maxNodes bounds what one call returns.
	maxNodes = 2000
)

// Node is one object of the tree.
type Node struct {
	Group     string `json:"group,omitempty"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	// Health is Healthy, Progressing, Degraded or Missing (not in the cluster).
	Health string `json:"health"`
	// Info is a short line that says more: "2/2 ready", "CrashLoopBackOff, 5 restarts".
	Info      string  `json:"info,omitempty"`
	CreatedAt string  `json:"createdAt,omitempty"`
	Children  []*Node `json:"children,omitempty"`
}

// childKinds are what workloads own. They are listed once per namespace, not asked for one by one.
var childKinds = []schema.GroupVersionKind{
	{Group: groupApps, Version: "v1", Kind: kindReplicaSet},
	{Version: "v1", Kind: kindPod},
	{Group: "batch", Version: "v1", Kind: kindJob},
}

// owners are the kinds that can have children worth showing.
var owners = map[string]bool{kindDeployment: true, kindReplicaSet: true, kindStatefulSet: true, kindDaemonSet: true, kindJob: true, "CronJob": true}

type reader struct {
	target *controller.TargetCluster
	// byOwner maps the UID of an object to what it owns, in the namespaces already listed.
	byOwner map[types.UID][]*unstructured.Unstructured
	listed  map[string]bool
	nodes   int
}

// Build returns the tree of the given resources, in the same order.
func Build(ctx context.Context, target *controller.TargetCluster, refs []gitopsv1alpha1.ResourceRef) ([]*Node, error) {
	r := &reader{target: target, byOwner: map[types.UID][]*unstructured.Unstructured{}, listed: map[string]bool{}}
	out := make([]*Node, 0, len(refs))
	for _, ref := range refs {
		n, err := r.root(ctx, ref)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func (r *reader) root(ctx context.Context, ref gitopsv1alpha1.ResourceRef) (*Node, error) {
	node := &Node{Group: ref.Group, Version: ref.Version, Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name}
	mapping, err := r.target.Mapper.RESTMapping(schema.GroupKind{Group: ref.Group, Kind: ref.Kind}, ref.Version)
	if err != nil {
		// The kind is not served (any more): the object cannot be there.
		node.Health = engine.Missing
		node.Info = "kind not found in the cluster"
		return node, nil //nolint:nilerr // a missing kind is a finding, not a failure
	}
	var res = r.target.Dynamic.Resource(mapping.Resource)
	var obj *unstructured.Unstructured
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		obj, err = res.Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	} else {
		obj, err = res.Get(ctx, ref.Name, metav1.GetOptions{})
	}
	if apierrors.IsNotFound(err) {
		node.Health = engine.Missing
		return node, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s %s: %w", ref.Kind, ref.Name, err)
	}
	if owners[ref.Kind] && ref.Namespace != "" {
		if err := r.list(ctx, ref.Namespace); err != nil {
			return nil, err
		}
	}
	r.fill(node, obj, 0)
	return node, nil
}

// list reads the kinds workloads own in one namespace.
func (r *reader) list(ctx context.Context, namespace string) error {
	if r.listed[namespace] {
		return nil
	}
	r.listed[namespace] = true
	for _, gvk := range childKinds {
		mapping, err := r.target.Mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		if err != nil {
			continue // a cluster without Jobs has none
		}
		list, err := r.target.Dynamic.Resource(mapping.Resource).Namespace(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return fmt.Errorf("listing %s in %s: %w", gvk.Kind, namespace, err)
		}
		for i := range list.Items {
			item := &list.Items[i]
			for _, o := range item.GetOwnerReferences() {
				r.byOwner[o.UID] = append(r.byOwner[o.UID], item)
			}
		}
	}
	return nil
}

func (r *reader) fill(n *Node, obj *unstructured.Unstructured, depth int) {
	r.nodes++
	n.Health = engine.Health(obj)
	n.Info = info(obj)
	if t := obj.GetCreationTimestamp(); !t.IsZero() {
		n.CreatedAt = t.UTC().Format("2006-01-02T15:04:05Z")
	}
	if depth >= maxDepth {
		return
	}
	kids := slices.Clone(r.byOwner[obj.GetUID()])
	slices.SortFunc(kids, func(a, b *unstructured.Unstructured) int { return strings.Compare(a.GetName(), b.GetName()) })
	for _, k := range kids {
		if r.nodes >= maxNodes {
			return
		}
		if retired(k) {
			continue
		}
		gvk := k.GroupVersionKind()
		child := &Node{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind, Namespace: k.GetNamespace(), Name: k.GetName()}
		r.fill(child, k, depth+1)
		n.Children = append(n.Children, child)
	}
}

// retired tells an old ReplicaSet that a Deployment scaled to zero and keeps for rollbacks: it is noise here.
func retired(obj *unstructured.Unstructured) bool {
	if obj.GetKind() != kindReplicaSet {
		return false
	}
	want, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	have, _, _ := unstructured.NestedInt64(obj.Object, "status", "replicas")
	return found && want == 0 && have == 0
}
