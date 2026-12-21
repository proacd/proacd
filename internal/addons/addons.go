// Package addons holds the software ProaCD can put in a cluster by itself, so that nobody has to install it first.
// Each add-on is a Helm chart packed into the hub, at a version the hub was tested with: nothing is downloaded
// when a cluster is set up, and the cluster needs no access to a chart repository.
package addons

import (
	"context"
	_ "embed"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/proacd/proacd/internal/render"
)

// ExternalSecrets is the name of the External Secrets Operator add-on.
const ExternalSecrets = "external-secrets"

const (
	// ExternalSecretsChartVersion is the version of the packed chart; the operator it installs is
	// ExternalSecretsVersion.
	ExternalSecretsChartVersion = "2.15.0"
	ExternalSecretsVersion      = "v2.15.0"
	// ExternalSecretsNamespace is where the operator runs.
	ExternalSecretsNamespace = "external-secrets"
)

// externalSecretsChart is the chart as published by the project at
// https://github.com/external-secrets/external-secrets/releases/tag/helm-chart-2.15.0 (Apache 2.0).
// Its sha256, which the index of the chart repository lists as its digest, is checked by the tests.
//
//go:embed charts/external-secrets-2.15.0.tgz
var externalSecretsChart []byte

// Known says whether the hub carries an add-on of that name.
func Known(name string) bool { return name == ExternalSecrets }

// Namespace is where an add-on runs.
func Namespace(name string) string {
	if name == ExternalSecrets {
		return ExternalSecretsNamespace
	}
	return ""
}

// Revision is the version of an add-on the hub carries, as an application shows it.
func Revision(name string) string {
	if name == ExternalSecrets {
		return ExternalSecretsVersion
	}
	return ""
}

// Render makes the objects of an add-on for a cluster, CRDs included.
func Render(ctx context.Context, name string, cluster render.ClusterInfo) ([]*unstructured.Unstructured, error) {
	if name != ExternalSecrets {
		return nil, fmt.Errorf("the hub has no add-on named %q", name)
	}
	return render.Chart(ctx, externalSecretsChart, map[string]any{"installCRDs": true}, render.Options{
		Namespace: ExternalSecretsNamespace,
		Cluster:   cluster,
		Helm:      render.HelmOptions{ReleaseName: ExternalSecrets},
	})
}
