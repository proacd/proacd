package controller

import (
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// maxImages keeps the status of a large application small.
const maxImages = 20

// containersPath is where the kinds that run containers keep them.
func containersPath(kind string) []string {
	// A Pod has them in its spec; the workloads in the spec of the Pods they make.
	spec, template, containers := "spec", "template", "containers"
	switch kind {
	case "Pod":
		return []string{spec, containers}
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job":
		return []string{spec, template, spec, containers}
	case "CronJob":
		return []string{spec, "jobTemplate", spec, template, spec, containers}
	}
	return nil
}

// runningImages is the images of the containers of the objects that are in the cluster, each one once, in order.
// Init containers are left out: they are not what the application is running.
func runningImages(objs []*unstructured.Unstructured) []string {
	var images []string
	for _, obj := range objs {
		path := containersPath(obj.GetKind())
		if path == nil {
			continue
		}
		found, _, _ := unstructured.NestedSlice(obj.Object, path...)
		for _, c := range found {
			container, _ := c.(map[string]any)
			if image, _ := container["image"].(string); image != "" {
				images = append(images, image)
			}
		}
	}
	slices.Sort(images)
	images = slices.Compact(images)
	return images[:min(len(images), maxImages)]
}
