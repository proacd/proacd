package controller

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	fakediscovery "k8s.io/client-go/discovery/fake"
	fakedynamic "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
)

func deployment(labels map[string]string) *unstructured.Unstructured {
	d := &unstructured.Unstructured{Object: map[string]any{}}
	d.SetAPIVersion("apps/v1")
	d.SetKind("Deployment")
	d.SetName("external-secrets")
	d.SetNamespace("external-secrets")
	d.SetLabels(labels)
	return d
}

func targetWith(groups []*metav1.APIResourceList, objs ...runtime.Object) *TargetCluster {
	scheme := runtime.NewScheme()
	disc := &fakediscovery.FakeDiscovery{Fake: &clienttesting.Fake{Resources: groups}}
	return &TargetCluster{
		Discovery: disc,
		Dynamic: fakedynamic.NewSimpleDynamicClientWithCustomListKinds(scheme,
			map[schema.GroupVersionResource]string{{Group: "apps", Version: "v1", Resource: "deployments"}: "DeploymentList"}, objs...),
	}
}

func TestDetectExternalSecrets(t *testing.T) {
	esoAPI := []*metav1.APIResourceList{{GroupVersion: "external-secrets.io/v1", APIResources: []metav1.APIResource{{Name: "externalsecrets"}}}}
	chart := map[string]string{"app.kubernetes.io/name": "external-secrets", "app.kubernetes.io/version": "v0.20.4"}
	mine := map[string]string{"app.kubernetes.io/name": "external-secrets", "app.kubernetes.io/version": "v0.20.4", LabelApplication: "external-secrets"}

	for name, tc := range map[string]struct {
		target *TargetCluster
		want   AddonStatus
	}{
		"a cluster without the API":    {targetWith(nil), AddonStatus{State: AddonNotInstalled}},
		"installed by somebody else":   {targetWith(esoAPI, deployment(chart)), AddonStatus{State: AddonInstalled, Version: "v0.20.4", ManagedBy: ManagedByOthers}},
		"installed by ProaCD":          {targetWith(esoAPI, deployment(mine)), AddonStatus{State: AddonInstalled, Version: "v0.20.4", ManagedBy: ManagedByProaCD}},
		"the API without a deployment": {targetWith(esoAPI), AddonStatus{State: AddonInstalled, ManagedBy: ManagedByOthers}},
		"nothing to ask":               {nil, AddonStatus{State: AddonUnknown}},
	} {
		if got := DetectExternalSecrets(context.Background(), tc.target); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}
