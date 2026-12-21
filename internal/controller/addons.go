package controller

import (
	"context"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// AddonState says whether an add-on is in a cluster.
type AddonState string

const (
	// AddonInstalled means the APIs of the add-on are served by the cluster.
	AddonInstalled AddonState = "Installed"
	// AddonNotInstalled means the cluster was asked and does not serve them.
	AddonNotInstalled AddonState = "NotInstalled"
	// AddonUnknown means the cluster could not be asked: an agent that is away says nothing.
	AddonUnknown AddonState = "Unknown"

	// ManagedByProaCD and ManagedByOthers say who installed an add-on that is there.
	ManagedByProaCD  = "ProaCD"
	ManagedByOthers  = "Others"
	externalSecretsG = "external-secrets.io"
	// externalSecretsLabel is what the chart puts on its deployments.
	externalSecretsLabel = "app.kubernetes.io/name=external-secrets"
	labelVersion         = "app.kubernetes.io/version"
	detectTimeout        = 5 * time.Second
)

// AddonStatus is what the hub knows about an add-on in one cluster.
type AddonStatus struct {
	State     AddonState `json:"state"`
	Version   string     `json:"version,omitempty"`
	ManagedBy string     `json:"managedBy,omitempty"`
}

// DetectExternalSecrets asks a cluster whether the External Secrets Operator is installed, and which version.
func DetectExternalSecrets(ctx context.Context, target *TargetCluster) AddonStatus {
	if target == nil || target.Discovery == nil {
		return AddonStatus{State: AddonUnknown}
	}
	ctx, cancel := context.WithTimeout(ctx, detectTimeout)
	defer cancel()

	done := make(chan AddonStatus, 1)
	go func() { done <- detectExternalSecrets(ctx, target) }()
	select {
	case s := <-done:
		return s
	case <-ctx.Done():
		return AddonStatus{State: AddonUnknown}
	}
}

func detectExternalSecrets(ctx context.Context, target *TargetCluster) AddonStatus {
	groups, err := target.Discovery.ServerGroups()
	if err != nil {
		return AddonStatus{State: AddonUnknown}
	}
	found := false
	for _, g := range groups.Groups {
		if g.Name == externalSecretsG {
			found = true
			break
		}
	}
	if !found {
		return AddonStatus{State: AddonNotInstalled}
	}
	status := AddonStatus{State: AddonInstalled, ManagedBy: ManagedByOthers}
	if target.Dynamic == nil {
		return status
	}
	deployments := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	list, err := target.Dynamic.Resource(deployments).List(ctx, metav1.ListOptions{LabelSelector: externalSecretsLabel})
	if err != nil && !apierrors.IsForbidden(err) {
		return status
	}
	if err == nil && len(list.Items) > 0 {
		d := list.Items[0]
		status.Version = d.GetLabels()[labelVersion]
		if d.GetLabels()[LabelApplication] != "" {
			status.ManagedBy = ManagedByProaCD
		}
	}
	return status
}
