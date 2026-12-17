package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

// The names of the namespaces of the projects are defined next to the API types, so that what only
// reads them (the importer) does not depend on this package.
const (
	// ProjectNamespacePrefix starts the name of the namespace of every project.
	ProjectNamespacePrefix = gitopsv1alpha1.ProjectNamespacePrefix

	// MaxProjectNameLength keeps the name of the namespace of a project within the 63 characters Kubernetes allows.
	MaxProjectNameLength = gitopsv1alpha1.MaxProjectNameLength

	// LabelProject marks the namespace of a project with the name of the project.
	LabelProject = gitopsv1alpha1.LabelProject
)

// reasonReconciled is the reason of the Ready condition of what was reconciled without trouble.
const reasonReconciled = "Reconciled"

// HubNamespace is where the hub keeps what is shared by every project. The hub sets it when it starts.
var HubNamespace = "proacd-system"

// ProjectNamespace is the namespace that holds the Applications, Environments and Pipelines of a project.
func ProjectNamespace(project string) string { return gitopsv1alpha1.ProjectNamespace(project) }

// EnsureProjectNamespace creates the namespace of a project when it is not there yet. It refuses a
// namespace of that name that ProaCD did not create, so a project cannot take over someone else's.
func EnsureProjectNamespace(ctx context.Context, c client.Client, project string) error {
	name := ProjectNamespace(project)
	var ns corev1.Namespace
	switch err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); {
	case err == nil:
		if ns.Labels[LabelProject] != project {
			return fmt.Errorf("the namespace %s already exists and does not belong to the project %s", name, project)
		}
		if !ns.DeletionTimestamp.IsZero() {
			return fmt.Errorf("the namespace %s is being deleted: try again in a moment", name)
		}
		return nil
	case !apierrors.IsNotFound(err):
		return err
	}
	ns = corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{
		LabelProject:                   project,
		"app.kubernetes.io/managed-by": "proacd",
	}}}
	if err := c.Create(ctx, &ns); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}
