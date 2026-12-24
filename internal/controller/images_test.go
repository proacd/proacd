package controller

import (
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestRunningImages(t *testing.T) {
	pod := func(images ...string) map[string]any {
		containers := make([]any, 0, len(images))
		for _, i := range images {
			containers = append(containers, map[string]any{"image": i})
		}
		return map[string]any{"containers": containers, "initContainers": []any{map[string]any{"image": "init:1"}}}
	}
	obj := func(kind string, spec map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"kind": kind, "spec": spec}}
	}
	got := runningImages([]*unstructured.Unstructured{
		obj("Deployment", map[string]any{"template": map[string]any{"spec": pod("web:2", "proxy:1")}}),
		obj("CronJob", map[string]any{"jobTemplate": map[string]any{"spec": map[string]any{"template": map[string]any{"spec": pod("web:2")}}}}),
		obj("Service", map[string]any{}),
	})
	if want := []string{"proxy:1", "web:2"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
