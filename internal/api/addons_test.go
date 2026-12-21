package api

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	fakediscovery "k8s.io/client-go/discovery/fake"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
)

func TestClustersSayWhetherTheyHaveExternalSecrets(t *testing.T) {
	var asked atomic.Int32
	target := &controller.TargetCluster{
		Discovery: &fakediscovery.FakeDiscovery{Fake: &clienttesting.Fake{Resources: []*metav1.APIResourceList{{GroupVersion: "external-secrets.io/v1"}}}},
		Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
			map[schema.GroupVersionResource]string{{Group: "apps", Version: "v1", Resource: "deployments"}: "DeploymentList"}),
	}
	h := newHubWith(t, resolver(func() (*controller.TargetCluster, error) {
		asked.Add(1)
		if asked.Load() > 100 {
			return nil, errors.New("too many")
		}
		return target, nil
	}))
	admin := h.as(t, "admin")
	state := func() map[string]string {
		_, out := h.do(t, "GET", "/api/v1/clusters", admin, nil)
		states := map[string]string{}
		for _, it := range out["items"].([]any) {
			m := it.(map[string]any)
			meta := m["metadata"].(map[string]any)
			addons, _ := m["addons"].(map[string]any)
			es, _ := addons["externalSecrets"].(map[string]any)
			states[meta["name"].(string)], _ = es["state"].(string)
		}
		return states
	}

	got := state()
	// The hub cluster answers; "dev" and "prod" have no agent connected, so nothing is asked of them.
	if got[controller.InClusterName] != string(controller.AddonInstalled) || got["dev"] != string(controller.AddonUnknown) || got["prod"] != string(controller.AddonUnknown) {
		t.Errorf("states = %v", got)
	}
	before := asked.Load()
	state()
	if asked.Load() != before {
		t.Errorf("the hub asked the cluster again within %s: %d -> %d", addonsTTL, before, asked.Load())
	}
}

func addonsTarget(withESO bool, _ map[string]string) *controller.TargetCluster {
	var res []*metav1.APIResourceList
	if withESO {
		res = []*metav1.APIResourceList{{GroupVersion: "external-secrets.io/v1"}}
	}
	return &controller.TargetCluster{
		Discovery: &fakediscovery.FakeDiscovery{Fake: &clienttesting.Fake{Resources: res}},
		Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
			map[schema.GroupVersionResource]string{{Group: "apps", Version: "v1", Resource: "deployments"}: "DeploymentList"}),
	}
}

func TestEnableExternalSecrets(t *testing.T) {
	const path = "/api/v1/clusters/" + controller.InClusterName + "/addons/external-secrets"
	appKey := types.NamespacedName{Namespace: "proj-proacd-addons", Name: "external-secrets-" + controller.InClusterName}

	t.Run("an administrator has it installed, once, and a developer cannot", func(t *testing.T) {
		h := newHubWith(t, resolver(func() (*controller.TargetCluster, error) { return addonsTarget(false, nil), nil }))
		// The namespace of the project is made by its controller, which these tests do not run.
		if err := h.c.Create(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "proj-proacd-addons"}}); err != nil {
			t.Fatal(err)
		}
		if code, _ := h.do(t, "POST", path, h.as(t, "dana"), nil); code != http.StatusForbidden {
			t.Errorf("developer: status = %d", code)
		}
		admin := h.as(t, "admin")
		if code, out := h.do(t, "POST", path, admin, nil); code != http.StatusCreated {
			t.Fatalf("enable: %d %v", code, out)
		}
		var app gitopsv1alpha1.Application
		if err := h.c.Get(t.Context(), appKey, &app); err != nil {
			t.Fatal(err)
		}
		if app.Spec.Source.Builtin != "external-secrets" || app.Spec.Source.Repository != "" || app.Spec.Destination.Cluster != controller.InClusterName ||
			app.Spec.SyncPolicy == nil || !app.Spec.SyncPolicy.CreateNamespace || app.Spec.DeletionPolicy == "Delete" {
			t.Errorf("spec = %+v", app.Spec)
		}
		var project gitopsv1alpha1.Project
		if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: hubNS, Name: "proacd-addons"}, &project); err != nil {
			t.Fatal(err)
		}
		if code, _ := h.do(t, "POST", path, admin, nil); code != http.StatusOK {
			t.Errorf("second time: status = %d", code)
		}
		if code, _ := h.do(t, "DELETE", path, admin, nil); code != http.StatusNoContent {
			t.Errorf("stop keeping: status = %d", code)
		}
		if err := h.c.Get(t.Context(), appKey, &app); err == nil {
			t.Error("the application is still there")
		}
	})

	t.Run("an operator that somebody else installed is not taken over", func(t *testing.T) {
		h := newHubWith(t, resolver(func() (*controller.TargetCluster, error) { return addonsTarget(true, nil), nil }))
		if code, out := h.do(t, "POST", path, h.as(t, "admin"), nil); code != http.StatusConflict {
			t.Errorf("status = %d, %v", code, out)
		}
	})

	t.Run("a cluster that does not answer cannot be asked to install it", func(t *testing.T) {
		h := newHubWith(t, resolver(func() (*controller.TargetCluster, error) { return nil, errors.New("agent not connected") }))
		if code, _ := h.do(t, "POST", path, h.as(t, "admin"), nil); code != http.StatusConflict {
			t.Errorf("status = %d", code)
		}
	})
}
