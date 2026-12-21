package engine

import (
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	fieldStatus    = "status"
	condStatusKey  = "status" // key of a condition holding True, False or Unknown
	kindDeployment = "Deployment"
	condFailed     = "Failed"
	phaseRunning   = "Running"
	condReady      = "Ready"
	condFalse      = "False"
	condTrue       = "True"
)

// Health statuses, from best to worst. Missing means the object does not exist in the cluster.
const (
	Healthy     = "Healthy"
	Progressing = "Progressing"
	Degraded    = "Degraded"
	Missing     = "Missing"
)

var severity = map[string]int{Healthy: 0, Progressing: 1, Degraded: 2, Missing: 3}

// Aggregate returns the worst status of the list. An empty list is Healthy.
func Aggregate(statuses []string) string {
	worst := Healthy
	for _, s := range statuses {
		if severity[s] > severity[worst] {
			worst = s
		}
	}
	return worst
}

// Health judges a live object. Kinds without a rule are Healthy.
func Health(obj *unstructured.Unstructured) string {
	if IsExternalSecretsKind(obj) {
		return readyConditionHealth(obj)
	}
	switch obj.GetKind() {
	case kindDeployment:
		return deploymentHealth(obj)
	case "StatefulSet":
		return statefulSetHealth(obj)
	case "DaemonSet":
		return daemonSetHealth(obj)
	case "ReplicaSet":
		return replicaSetHealth(obj)
	case "Pod":
		return podHealth(obj)
	case "Job":
		return jobHealth(obj)
	case "PersistentVolumeClaim":
		phase, _, _ := unstructured.NestedString(obj.Object, fieldStatus, "phase")
		if phase == "Bound" {
			return Healthy
		}
		return Progressing
	}
	return Healthy
}

func intField(obj *unstructured.Unstructured, path ...string) int64 {
	v, _, _ := unstructured.NestedInt64(obj.Object, path...)
	return v
}

func specReplicas(obj *unstructured.Unstructured) int64 {
	if v, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas"); found {
		return v
	}
	return 1
}

func deploymentHealth(obj *unstructured.Unstructured) string {
	conds, _, _ := unstructured.NestedSlice(obj.Object, fieldStatus, "conditions")
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if m["type"] == "Progressing" && m[condStatusKey] == condFalse && m["reason"] == "ProgressDeadlineExceeded" {
			return Degraded
		}
	}
	if intField(obj, fieldStatus, "observedGeneration") < obj.GetGeneration() {
		return Progressing
	}
	want := specReplicas(obj)
	if intField(obj, fieldStatus, "updatedReplicas") < want ||
		intField(obj, fieldStatus, "availableReplicas") < want ||
		intField(obj, fieldStatus, "replicas") > want {
		return Progressing
	}
	return Healthy
}

func statefulSetHealth(obj *unstructured.Unstructured) string {
	if intField(obj, fieldStatus, "observedGeneration") < obj.GetGeneration() {
		return Progressing
	}
	want := specReplicas(obj)
	if intField(obj, fieldStatus, "readyReplicas") < want || intField(obj, fieldStatus, "updatedReplicas") < want {
		return Progressing
	}
	return Healthy
}

func daemonSetHealth(obj *unstructured.Unstructured) string {
	if intField(obj, fieldStatus, "observedGeneration") < obj.GetGeneration() {
		return Progressing
	}
	if intField(obj, fieldStatus, "numberReady") < intField(obj, fieldStatus, "desiredNumberScheduled") {
		return Progressing
	}
	return Healthy
}

func replicaSetHealth(obj *unstructured.Unstructured) string {
	if intField(obj, fieldStatus, "readyReplicas") < specReplicas(obj) {
		return Progressing
	}
	return Healthy
}

func podHealth(obj *unstructured.Unstructured) string {
	phase, _, _ := unstructured.NestedString(obj.Object, fieldStatus, "phase")
	switch phase {
	case condFailed:
		return Degraded
	case "Succeeded":
		return Healthy
	case phaseRunning:
		conds, _, _ := unstructured.NestedSlice(obj.Object, fieldStatus, "conditions")
		for _, c := range conds {
			m, _ := c.(map[string]any)
			if m["type"] == condReady && m[condStatusKey] == condTrue {
				return Healthy
			}
		}
		return Progressing
	}
	return Progressing
}

func jobHealth(obj *unstructured.Unstructured) string {
	conds, _, _ := unstructured.NestedSlice(obj.Object, fieldStatus, "conditions")
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if m[condStatusKey] != "True" {
			continue
		}
		switch m["type"] {
		case condFailed:
			return Degraded
		case "Complete":
			return Healthy
		}
	}
	return Progressing
}

// IsExternalSecretsKind says whether an object is one of the External Secrets Operator that reports itself with a
// Ready condition: the secrets it syncs, and the stores it reads them from.
func IsExternalSecretsKind(obj *unstructured.Unstructured) bool {
	if !strings.HasPrefix(obj.GetAPIVersion(), "external-secrets.io/") {
		return false
	}
	switch obj.GetKind() {
	case "ExternalSecret", "ClusterExternalSecret", "SecretStore", "ClusterSecretStore", "PushSecret":
		return true
	}
	return false
}

// readyConditionHealth judges an object by its Ready condition: True is healthy, False is a failure to fix (a
// store that cannot sign in, a secret that cannot be read), and no condition yet means it has not been looked at.
func readyConditionHealth(obj *unstructured.Unstructured) string {
	conds, _, _ := unstructured.NestedSlice(obj.Object, fieldStatus, "conditions")
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if m["type"] != condReady {
			continue
		}
		switch m[condStatusKey] {
		case condTrue:
			return Healthy
		case condFalse:
			return Degraded
		}
	}
	return Progressing
}
