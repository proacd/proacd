package engine

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestDiff(t *testing.T) {
	tests := []struct {
		name    string
		desired map[string]any
		live    map[string]any
		want    []string // substrings, one per expected line
	}{
		{
			name:    "equal",
			desired: map[string]any{"data": map[string]any{"a": "1"}},
			live:    map[string]any{"data": map[string]any{"a": "1"}},
		},
		{
			name:    "server added fields are not drift",
			desired: map[string]any{"spec": map[string]any{"replicas": int64(2)}},
			live:    map[string]any{"spec": map[string]any{"replicas": int64(2), "revisionHistoryLimit": int64(10)}, "status": map[string]any{"x": 1}},
		},
		{
			name:    "number types are normalized",
			desired: map[string]any{"spec": map[string]any{"replicas": float64(3)}},
			live:    map[string]any{"spec": map[string]any{"replicas": int64(3)}},
		},
		{
			name:    "a false or empty value the cluster leaves out is not drift",
			desired: map[string]any{"spec": map[string]any{"hostNetwork": false, "nodeName": "", "replicas": int64(2)}},
			live:    map[string]any{"spec": map[string]any{"replicas": int64(2)}},
		},
		{
			name:    "a true value missing in the cluster is drift",
			desired: map[string]any{"spec": map[string]any{"hostNetwork": true}},
			live:    map[string]any{"spec": map[string]any{}},
			want:    []string{"spec.hostNetwork: missing in cluster"},
		},
		{
			name:    "false against true is drift",
			desired: map[string]any{"spec": map[string]any{"hostNetwork": false}},
			live:    map[string]any{"spec": map[string]any{"hostNetwork": true}},
			want:    []string{"spec.hostNetwork: want false, cluster has true"},
		},
		{
			name:    "changed value",
			desired: map[string]any{"spec": map[string]any{"replicas": int64(3)}},
			live:    map[string]any{"spec": map[string]any{"replicas": int64(2)}},
			want:    []string{"spec.replicas: want 3, cluster has 2"},
		},
		{
			name:    "missing field",
			desired: map[string]any{"data": map[string]any{"a": "1", "b": "2"}},
			live:    map[string]any{"data": map[string]any{"a": "1"}},
			want:    []string{"data.b: missing in cluster"},
		},
		{
			name:    "list length",
			desired: map[string]any{"spec": map[string]any{"ports": []any{1, 2}}},
			live:    map[string]any{"spec": map[string]any{"ports": []any{1}}},
			want:    []string{"spec.ports: want 2 items, cluster has 1"},
		},
		{
			name: "list item field",
			desired: map[string]any{"spec": map[string]any{"containers": []any{
				map[string]any{"name": "app", "image": "app:2"},
			}}},
			live: map[string]any{"spec": map[string]any{"containers": []any{
				map[string]any{"name": "app", "image": "app:1", "imagePullPolicy": "IfNotPresent"},
			}}},
			want: []string{"spec.containers[0].image: want app:2, cluster has app:1"},
		},
		{
			name:    "empty and null desired values are ignored",
			desired: map[string]any{"metadata": map[string]any{"creationTimestamp": nil, "labels": map[string]any{}}},
			live:    map[string]any{"metadata": map[string]any{}},
		},
		{
			name:    "type mismatch",
			desired: map[string]any{"spec": map[string]any{"a": map[string]any{"b": "c"}}},
			live:    map[string]any{"spec": map[string]any{"a": "text"}},
			want:    []string{"spec.a: want an object"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Diff(tt.desired, tt.live)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %d lines", got, len(tt.want))
			}
			for i, sub := range tt.want {
				if !strings.Contains(got[i], sub) {
					t.Errorf("line %d = %q, want it to contain %q", i, got[i], sub)
				}
			}
		})
	}
}

func obj(kind string, o map[string]any) *unstructured.Unstructured {
	o["kind"] = kind
	o["apiVersion"] = "v1"
	return &unstructured.Unstructured{Object: o}
}

// eso is an object of the External Secrets Operator with its Ready condition; an empty status means it has none.
func eso(kind, status, reason string) *unstructured.Unstructured {
	o := obj(kind, map[string]any{"status": map[string]any{}})
	o.SetAPIVersion("external-secrets.io/v1")
	if status != "" {
		_ = unstructured.SetNestedSlice(o.Object, []any{map[string]any{"type": "Ready", "status": status, "reason": reason}}, "status", "conditions")
	}
	return o
}

func TestHealth(t *testing.T) {
	deploy := func(gen, observed, want, updated, available int64) *unstructured.Unstructured {
		u := obj("Deployment", map[string]any{
			"metadata": map[string]any{"generation": gen},
			"spec":     map[string]any{"replicas": want},
			"status": map[string]any{
				"observedGeneration": observed, "updatedReplicas": updated,
				"availableReplicas": available, "replicas": updated,
			},
		})
		return u
	}
	cond := func(typ, status string) []any {
		return []any{map[string]any{"type": typ, "status": status}}
	}

	tests := []struct {
		name string
		obj  *unstructured.Unstructured
		want string
	}{
		{"deployment ready", deploy(1, 1, 3, 3, 3), Healthy},
		{"deployment rolling", deploy(2, 1, 3, 3, 3), Progressing},
		{"deployment scaling", deploy(1, 1, 3, 3, 1), Progressing},
		{"deployment deadline", obj("Deployment", map[string]any{
			"metadata": map[string]any{"generation": int64(1)},
			"spec":     map[string]any{"replicas": int64(1)},
			"status": map[string]any{"conditions": []any{
				map[string]any{"type": "Progressing", "status": "False", "reason": "ProgressDeadlineExceeded"},
			}},
		}), Degraded},
		{"pod running ready", obj("Pod", map[string]any{"status": map[string]any{"phase": "Running", "conditions": cond("Ready", "True")}}), Healthy},
		{"pod running not ready", obj("Pod", map[string]any{"status": map[string]any{"phase": "Running", "conditions": cond("Ready", "False")}}), Progressing},
		{"pod pending", obj("Pod", map[string]any{"status": map[string]any{"phase": "Pending"}}), Progressing},
		{"pod failed", obj("Pod", map[string]any{"status": map[string]any{"phase": "Failed"}}), Degraded},
		{"job complete", obj("Job", map[string]any{"status": map[string]any{"conditions": cond("Complete", "True")}}), Healthy},
		{"job failed", obj("Job", map[string]any{"status": map[string]any{"conditions": cond("Failed", "True")}}), Degraded},
		{"job running", obj("Job", map[string]any{"status": map[string]any{}}), Progressing},
		{"pvc pending", obj("PersistentVolumeClaim", map[string]any{"status": map[string]any{"phase": "Pending"}}), Progressing},
		{"configmap", obj("ConfigMap", map[string]any{}), Healthy},
		{"external secret synced", eso("ExternalSecret", "True", "SecretSynced"), Healthy},
		{"external secret that cannot be read", eso("ExternalSecret", "False", "SecretSyncedError"), Degraded},
		{"store that cannot sign in", eso("ClusterSecretStore", "False", "InvalidProviderConfig"), Degraded},
		{"external secret not looked at yet", eso("ExternalSecret", "", ""), Progressing},
		{"the same kind of another group is not judged", obj("ExternalSecret", map[string]any{"status": map[string]any{"conditions": cond("Ready", "False")}}), Healthy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Health(tt.obj); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestAggregate(t *testing.T) {
	if got := Aggregate(nil); got != Healthy {
		t.Errorf("empty = %s", got)
	}
	if got := Aggregate([]string{Healthy, Progressing, Degraded}); got != Degraded {
		t.Errorf("got %s", got)
	}
	if got := Aggregate([]string{Degraded, Missing}); got != Missing {
		t.Errorf("got %s", got)
	}
}

func TestSortForApply(t *testing.T) {
	in := []*unstructured.Unstructured{
		obj("Deployment", map[string]any{}),
		obj("Namespace", map[string]any{}),
		obj("ConfigMap", map[string]any{}),
		obj("CustomResourceDefinition", map[string]any{}),
		obj("ServiceAccount", map[string]any{}),
	}
	out := SortForApply(in)
	want := []string{"Namespace", "CustomResourceDefinition", "ServiceAccount", "ConfigMap", "Deployment"}
	for i, o := range out {
		if o.GetKind() != want[i] {
			t.Fatalf("position %d = %s, want %s", i, o.GetKind(), want[i])
		}
	}
	if in[0].GetKind() != "Deployment" {
		t.Error("input must not be modified")
	}
}
