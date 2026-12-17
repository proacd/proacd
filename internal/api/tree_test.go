package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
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
	down := newHubWith(t, resolver(func() (*controller.TargetCluster, error) { return nil, errors.New("agent not connected") }))
	if code, out := down.do(t, "GET", "/api/v1/namespaces/proj-shop/applications/web/tree", down.as(t, "dana"), nil); code != http.StatusBadGateway {
		t.Errorf("an unreachable cluster: %d %v", code, out)
	}
	none := newHub(t)
	if code, _ := none.do(t, "GET", "/api/v1/namespaces/proj-shop/applications/web/tree", none.as(t, "dana"), nil); code != http.StatusNotImplemented {
		t.Errorf("a hub with no resolver: %d", code)
	}
}
