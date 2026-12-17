package tree

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// info is the short line shown next to an object.
func info(obj *unstructured.Unstructured) string {
	switch obj.GetKind() {
	case kindDeployment, kindStatefulSet, kindReplicaSet:
		want, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		if !found {
			want = 1
		}
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyReplicas")
		return fmt.Sprintf("%d/%d ready", ready, want)
	case kindDaemonSet:
		want, _, _ := unstructured.NestedInt64(obj.Object, "status", "desiredNumberScheduled")
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "numberReady")
		return fmt.Sprintf("%d/%d ready", ready, want)
	case kindJob:
		done, _, _ := unstructured.NestedInt64(obj.Object, "status", "succeeded")
		failed, _, _ := unstructured.NestedInt64(obj.Object, "status", "failed")
		switch {
		case failed > 0:
			return fmt.Sprintf("%d failed", failed)
		case done > 0:
			return "completed"
		}
		return "running"
	case kindPod:
		return podInfo(obj)
	}
	return ""
}

func podInfo(obj *unstructured.Unstructured) string {
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	statuses, _, _ := unstructured.NestedSlice(obj.Object, "status", "containerStatuses")
	ready, restarts := 0, int64(0)
	reason := ""
	for _, s := range statuses {
		m, _ := s.(map[string]any)
		if m["ready"] == true {
			ready++
		}
		if n, ok := m["restartCount"].(int64); ok {
			restarts += n
		}
		if w, ok := m["state"].(map[string]any)["waiting"].(map[string]any); ok && reason == "" {
			reason, _ = w["reason"].(string)
		}
	}
	parts := []string{phase}
	if reason != "" {
		parts[0] = reason
	}
	if len(statuses) > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d ready", ready, len(statuses)))
	}
	if restarts > 0 {
		parts = append(parts, fmt.Sprintf("%d restarts", restarts))
	}
	return strings.Join(parts, ", ")
}
