package tree

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/proacd/proacd/internal/engine"
)

// maxInfo keeps the line next to an object short: the message of a failing store can be a whole paragraph.
const maxInfo = 120

const (
	condReady = "Ready"
	infoReady = "ready"
)

// info is the short line shown next to an object.
func info(obj *unstructured.Unstructured) string {
	if engine.IsExternalSecretsKind(obj) {
		return readyInfo(obj)
	}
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

// readyInfo says why an object of the External Secrets Operator is or is not ready: what it reports about itself.
// A secret that failed shows the error, which is what the person needs to fix it.
func readyInfo(obj *unstructured.Unstructured) string {
	conds, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if m["type"] != condReady {
			continue
		}
		reason, _ := m["reason"].(string)
		message, _ := m["message"].(string)
		switch m["status"] {
		case "True":
			return infoReady
		case "False":
			return truncate(strings.TrimSpace(reason+": "+message), maxInfo)
		}
	}
	return "not checked yet"
}

func truncate(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}
