/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

// ProjectReconciler reconciles a Project object
type ProjectReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=gitops.proacd.io,resources=projects,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=projects/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=projects/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;delete

// Reconcile makes sure that every project has the namespace that holds its applications, environments
// and pipelines, also when the project was made with kubectl and not with the interface.
func (r *ProjectReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var project gitopsv1alpha1.Project
	if err := r.Get(ctx, req.NamespacedName, &project); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !project.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	cond := metav1.Condition{Type: ConditionReady, ObservedGeneration: project.Generation}
	next := ctrl.Result{}
	switch {
	case req.Namespace != HubNamespace:
		cond.Status, cond.Reason = metav1.ConditionFalse, "WrongNamespace"
		cond.Message = fmt.Sprintf("projects live in the namespace of the hub, %q, not in %q", HubNamespace, req.Namespace)
	case len(project.Name) > MaxProjectNameLength:
		cond.Status, cond.Reason = metav1.ConditionFalse, "NameTooLong"
		cond.Message = fmt.Sprintf("the name of a project can have at most %d characters, because its namespace is %s<name>", MaxProjectNameLength, ProjectNamespacePrefix)
	default:
		if err := EnsureProjectNamespace(ctx, r.Client, project.Name); err != nil {
			cond.Status, cond.Reason, cond.Message = metav1.ConditionFalse, "NamespaceError", err.Error()
			log.Info("Could not make the namespace of Project", "project", req.NamespacedName, "error", err.Error())
			next.RequeueAfter = appRetryInterval
		} else {
			cond.Status, cond.Reason = metav1.ConditionTrue, reasonReconciled
			cond.Message = "Namespace " + ProjectNamespace(project.Name) + " is ready"
			project.Status.Namespace = ProjectNamespace(project.Name)
		}
	}
	meta.SetStatusCondition(&project.Status.Conditions, cond)
	if err := r.Status().Update(ctx, &project); err != nil {
		return ctrl.Result{}, err
	}
	return next, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *ProjectReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&gitopsv1alpha1.Project{}).
		Named("project").
		Complete(r)
}
