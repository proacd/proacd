package engine

import (
	"cmp"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// applyRank orders kinds so that dependencies exist before the objects using them.
func applyRank(obj *unstructured.Unstructured) int {
	switch obj.GetKind() {
	case "Namespace":
		return 0
	case "CustomResourceDefinition":
		return 1
	case "ServiceAccount", "ClusterRole", "Role", "StorageClass", "PersistentVolume", "ResourceQuota", "LimitRange":
		return 2
	case "ClusterRoleBinding", "RoleBinding", "ConfigMap", "Secret", "PersistentVolumeClaim", "Service":
		return 3
	}
	return 4
}

// SortForApply returns the objects ordered for apply. The input is not modified.
func SortForApply(objs []*unstructured.Unstructured) []*unstructured.Unstructured {
	out := append([]*unstructured.Unstructured(nil), objs...)
	slices.SortStableFunc(out, func(a, b *unstructured.Unstructured) int { return cmp.Compare(applyRank(a), applyRank(b)) })
	return out
}
