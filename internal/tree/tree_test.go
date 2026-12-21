package tree

import (
	"context"
	"maps"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/controller"
)

var (
	deployGVK  = schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	rsGVK      = schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "ReplicaSet"}
	podGVK     = schema.GroupVersionKind{Version: "v1", Kind: "Pod"}
	jobGVK     = schema.GroupVersionKind{Group: "batch", Version: "v1", Kind: "Job"}
	serviceGVK = schema.GroupVersionKind{Version: "v1", Kind: "Service"}
	nsGVK      = schema.GroupVersionKind{Version: "v1", Kind: "Namespace"}
)

func object(gvk schema.GroupVersionKind, name, uid string, owner string, fields map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{}}
	u.SetGroupVersionKind(gvk)
	u.SetName(name)
	if gvk != nsGVK {
		u.SetNamespace("shop")
	}
	u.SetUID(types.UID(uid))
	if owner != "" {
		u.SetOwnerReferences([]metav1.OwnerReference{{UID: types.UID(owner), Name: owner, Kind: "x", APIVersion: "v1"}})
	}
	maps.Copy(u.Object, fields)
	return u
}

func target(objs ...runtime.Object) *controller.TargetCluster {
	mapper := meta.NewDefaultRESTMapper(nil)
	for _, gvk := range []schema.GroupVersionKind{deployGVK, rsGVK, podGVK, jobGVK, serviceGVK} {
		mapper.Add(gvk, meta.RESTScopeNamespace)
	}
	mapper.Add(nsGVK, meta.RESTScopeRoot)
	lists := map[schema.GroupVersionResource]string{}
	for _, gvk := range []schema.GroupVersionKind{deployGVK, rsGVK, podGVK, jobGVK, serviceGVK, nsGVK} {
		m, _ := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		lists[m.Resource] = gvk.Kind + "List"
	}
	return &controller.TargetCluster{Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), lists, objs...), Mapper: mapper}
}

func ref(gvk schema.GroupVersionKind, name string) gitopsv1alpha1.ResourceRef {
	ns := "shop"
	if gvk == nsGVK {
		ns = ""
	}
	return gitopsv1alpha1.ResourceRef{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind, Namespace: ns, Name: name}
}

func TestBuildFollowsOwners(t *testing.T) {
	pod := func(name, owner string, ready bool, restarts int64, waiting string) *unstructured.Unstructured {
		state := map[string]any{"running": map[string]any{}}
		if waiting != "" {
			state = map[string]any{"waiting": map[string]any{"reason": waiting}}
		}
		cond := "False"
		if ready {
			cond = "True"
		}
		return object(podGVK, name, name, owner, map[string]any{"status": map[string]any{
			"phase":             "Running",
			"conditions":        []any{map[string]any{"type": "Ready", "status": cond}},
			"containerStatuses": []any{map[string]any{"ready": ready, "restartCount": restarts, "state": state}},
		}})
	}
	tc := target(
		object(deployGVK, "web", "d1", "", map[string]any{
			"spec":   map[string]any{"replicas": int64(2)},
			"status": map[string]any{"replicas": int64(2), "readyReplicas": int64(1), "availableReplicas": int64(1), "updatedReplicas": int64(2)},
		}),
		object(rsGVK, "web-new", "rs-new", "d1", map[string]any{"spec": map[string]any{"replicas": int64(2)}, "status": map[string]any{"replicas": int64(2), "readyReplicas": int64(1)}}),
		object(rsGVK, "web-old", "rs-old", "d1", map[string]any{"spec": map[string]any{"replicas": int64(0)}, "status": map[string]any{"replicas": int64(0)}}),
		pod("web-new-a", "rs-new", true, 0, ""),
		pod("web-new-b", "rs-new", false, 5, "CrashLoopBackOff"),
		object(serviceGVK, "web", "s1", "", nil),
	)
	nodes, err := Build(context.Background(), tc, []gitopsv1alpha1.ResourceRef{
		ref(deployGVK, "web"), ref(serviceGVK, "web"), ref(deployGVK, "gone"), ref(nsGVK, "shop"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 4 {
		t.Fatalf("%d roots", len(nodes))
	}
	d := nodes[0]
	if d.Health != "Progressing" || d.Info != "1/2 ready" {
		t.Errorf("deployment = %s %q", d.Health, d.Info)
	}
	if len(d.Children) != 1 || d.Children[0].Name != "web-new" {
		t.Fatalf("the retired ReplicaSet is left out: %+v", d.Children)
	}
	pods := d.Children[0].Children
	if len(pods) != 2 || pods[0].Name != "web-new-a" || pods[1].Name != "web-new-b" {
		t.Fatalf("pods = %+v", pods)
	}
	if pods[0].Health != "Healthy" || pods[0].Info != "Running, 1/1 ready" {
		t.Errorf("ready pod = %s %q", pods[0].Health, pods[0].Info)
	}
	if pods[1].Health == "Healthy" || pods[1].Info != "CrashLoopBackOff, 0/1 ready, 5 restarts" {
		t.Errorf("crashing pod = %s %q", pods[1].Health, pods[1].Info)
	}
	if nodes[1].Health != "Healthy" || len(nodes[1].Children) != 0 {
		t.Errorf("service = %+v", nodes[1])
	}
	if nodes[2].Health != "Missing" {
		t.Errorf("a resource that is not in the cluster is Missing: %+v", nodes[2])
	}
	if nodes[3].Health != "Missing" {
		t.Errorf("namespace = %+v", nodes[3])
	}
}

func TestBuildWithAnUnknownKind(t *testing.T) {
	nodes, err := Build(context.Background(), target(), []gitopsv1alpha1.ResourceRef{{Group: "example.com", Version: "v1", Kind: "Widget", Namespace: "shop", Name: "w"}})
	if err != nil || len(nodes) != 1 || nodes[0].Health != "Missing" {
		t.Fatalf("%+v %v", nodes, err)
	}
}

func TestInfoOfExternalSecrets(t *testing.T) {
	es := func(status, reason, message string) *unstructured.Unstructured {
		o := &unstructured.Unstructured{Object: map[string]any{}}
		o.SetAPIVersion("external-secrets.io/v1")
		o.SetKind("ExternalSecret")
		if status != "" {
			_ = unstructured.SetNestedSlice(o.Object, []any{map[string]any{"type": "Ready", "status": status, "reason": reason, "message": message}}, "status", "conditions")
		}
		return o
	}
	long := strings.Repeat("permission denied ", 20)
	for name, tc := range map[string]struct {
		obj  *unstructured.Unstructured
		want string
	}{
		"synced":      {es("True", "SecretSynced", "Secret was synced"), "ready"},
		"not checked": {es("", "", ""), "not checked yet"},
		"failed":      {es("False", "SecretSyncedError", "could not get secret data from provider"), "SecretSyncedError: could not get secret data from provider"},
	} {
		if got := info(tc.obj); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if got := info(es("False", "SecretSyncedError", long)); len([]rune(got)) > maxInfo || !strings.HasSuffix(got, "…") || strings.Contains(got, "  ") {
		t.Errorf("a long message is cut: %q", got)
	}
}
