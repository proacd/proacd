package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
)

type resolver func() (*controller.TargetCluster, error)

func (f resolver) Resolve(context.Context, string, string) (*controller.TargetCluster, error) {
	return f()
}

// namespaces records where each cluster was looked for.
type namespaces []string

func (n *namespaces) Resolve(_ context.Context, namespace, _ string) (*controller.TargetCluster, error) {
	*n = append(*n, namespace)
	return nil, errors.New("not connected")
}

func TestApplicationTree(t *testing.T) {
	svc := schema.GroupVersionKind{Version: "v1", Kind: "Service"}
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(svc, meta.RESTScopeNamespace)
	m, _ := mapper.RESTMapping(svc.GroupKind(), svc.Version)
	live := &unstructured.Unstructured{Object: map[string]any{}}
	live.SetGroupVersionKind(svc)
	live.SetName("web")
	live.SetNamespace("shop")
	target := &controller.TargetCluster{
		Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{m.Resource: "ServiceList"}, live),
		Mapper:  mapper,
	}
	h := newHubWith(t, resolver(func() (*controller.TargetCluster, error) { return target, nil }))
	var app gitopsv1alpha1.Application
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: "proj-shop", Name: "web"}, &app); err != nil {
		t.Fatal(err)
	}
	app.Status.Resources = []gitopsv1alpha1.ResourceRef{{Version: "v1", Kind: "Service", Namespace: "shop", Name: "web"}}
	if err := h.c.Update(t.Context(), &app); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/namespaces/proj-shop/applications/web/tree"

	code, out := h.do(t, "GET", path, h.as(t, "dana"), nil)
	nodes, _ := out["nodes"].([]any)
	if code != http.StatusOK || len(nodes) != 1 || nodes[0].(map[string]any)["health"] != "Healthy" {
		t.Fatalf("a viewer reads the tree: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", path, "", nil); code != http.StatusUnauthorized {
		t.Errorf("without a token: %d", code)
	}
	if code, _ := h.do(t, "GET", "/api/v1/namespaces/proj-shop/applications/nope/tree", h.as(t, "dana"), nil); code != http.StatusNotFound {
		t.Errorf("an application that does not exist: %d", code)
	}
}

func TestApplicationTreeCannotBeSeenWithoutAccess(t *testing.T) {
	h := newHubWith(t, resolver(func() (*controller.TargetCluster, error) { return nil, errors.New("must not be called") }))
	// Take dana's access to the project away: the tree is then as hidden as the application.
	var p gitopsv1alpha1.Project
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: hubNS, Name: "shop"}, &p); err != nil {
		t.Fatal(err)
	}
	p.Spec.Roles = p.Spec.Roles[:1]
	if err := h.c.Update(t.Context(), &p); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.do(t, "GET", "/api/v1/namespaces/proj-shop/applications/web/tree", h.as(t, "dana"), nil); code != http.StatusNotFound {
		t.Errorf("no access: %d", code)
	}
}

func TestApplicationTreeFailures(t *testing.T) {
	// Clusters live with the hub, not in the namespace of the project of the application.
	var looked namespaces
	elsewhere := newHubWith(t, &looked)
	elsewhere.do(t, "GET", "/api/v1/namespaces/proj-shop/applications/web/tree", elsewhere.as(t, "dana"), nil)
	if len(looked) != 1 || looked[0] != controller.HubNamespace {
		t.Errorf("the cluster was looked for in %v, want %q", looked, controller.HubNamespace)
	}

	down := newHubWith(t, resolver(func() (*controller.TargetCluster, error) { return nil, errors.New("agent not connected") }))
	if code, out := down.do(t, "GET", "/api/v1/namespaces/proj-shop/applications/web/tree", down.as(t, "dana"), nil); code != http.StatusBadGateway {
		t.Errorf("an unreachable cluster: %d %v", code, out)
	}
	none := newHub(t)
	if code, _ := none.do(t, "GET", "/api/v1/namespaces/proj-shop/applications/web/tree", none.as(t, "dana"), nil); code != http.StatusNotImplemented {
		t.Errorf("a hub with no resolver: %d", code)
	}
}

func TestApplicationResourceYAML(t *testing.T) {
	svcGVK := schema.GroupVersionKind{Version: "v1", Kind: "Service"}
	secGVK := schema.GroupVersionKind{Version: "v1", Kind: "Secret"}
	cmGVK := schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}
	mapper := meta.NewDefaultRESTMapper(nil)
	lists := map[schema.GroupVersionResource]string{}
	for _, gvk := range []schema.GroupVersionKind{svcGVK, secGVK, cmGVK} {
		mapper.Add(gvk, meta.RESTScopeNamespace)
		m, _ := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		lists[m.Resource] = gvk.Kind + "List"
	}
	object := func(gvk schema.GroupVersionKind, name string, fields map[string]any) *unstructured.Unstructured {
		o := &unstructured.Unstructured{Object: fields}
		o.SetGroupVersionKind(gvk)
		o.SetName(name)
		o.SetNamespace("shop")
		o.SetManagedFields([]metav1.ManagedFieldsEntry{{Manager: "kubectl"}})
		return o
	}
	target := &controller.TargetCluster{
		Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), lists,
			object(svcGVK, "web", map[string]any{"spec": map[string]any{"type": "ClusterIP"}}),
			object(secGVK, "creds", map[string]any{"data": map[string]any{"password": "aHVudGVyMg=="}, "stringData": map[string]any{"token": "s3cr3t"}}),
			object(cmGVK, "other", map[string]any{"data": map[string]any{"k": "v"}}),
		),
		Mapper: mapper,
	}
	h := newHubWith(t, resolver(func() (*controller.TargetCluster, error) { return target, nil }))
	var app gitopsv1alpha1.Application
	if err := h.c.Get(t.Context(), client.ObjectKey{Namespace: "proj-shop", Name: "web"}, &app); err != nil {
		t.Fatal(err)
	}
	app.Status.Resources = []gitopsv1alpha1.ResourceRef{
		{Version: "v1", Kind: "Service", Namespace: "shop", Name: "web"},
		{Version: "v1", Kind: "Secret", Namespace: "shop", Name: "creds"},
		{Version: "v1", Kind: "Service", Namespace: "shop", Name: "gone"},
	}
	if err := h.c.Update(t.Context(), &app); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/namespaces/proj-shop/applications/web/resource"
	get := func(query string) (int, map[string]any) {
		return h.do(t, "GET", path+"?"+query, h.as(t, "dana"), nil)
	}

	code, out := get("version=v1&kind=Service&namespace=shop&name=web")
	y, _ := out["yaml"].(string)
	if code != http.StatusOK || !strings.Contains(y, "type: ClusterIP") || strings.Contains(y, "managedFields") {
		t.Errorf("the live YAML, without managedFields: %d %v", code, out)
	}
	code, out = get("version=v1&kind=Secret&namespace=shop&name=creds")
	y, _ = out["yaml"].(string)
	if code != http.StatusOK || !strings.Contains(y, "password:") || strings.Contains(y, "aHVudGVyMg") || strings.Contains(y, "s3cr3t") {
		t.Errorf("the values of a Secret are hidden, its keys are not: %d %v", code, out)
	}
	if code, _ = get("version=v1&kind=ConfigMap&namespace=shop&name=other"); code != http.StatusNotFound {
		t.Errorf("an object that is not in the tree must not be read: %d", code)
	}
	if code, _ = get("version=v1&kind=Service&namespace=shop&name=gone"); code != http.StatusNotFound {
		t.Errorf("an object that left the cluster: %d", code)
	}
	if code, _ = get("kind=Service"); code != http.StatusBadRequest {
		t.Errorf("without version and name: %d", code)
	}
	if code, _ = h.do(t, "GET", path+"?version=v1&kind=Service&namespace=shop&name=web", "", nil); code != http.StatusUnauthorized {
		t.Errorf("without a token: %d", code)
	}
}
