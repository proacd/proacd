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
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
)

// userRecheck is how often a User whose password cannot be used is looked at again:
// a Secret that you provide is not watched.
const userRecheck = 30 * time.Second

// UserReconciler reconciles a User object: it makes sure that the user has a password.
type UserReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=gitops.proacd.io,resources=users,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=users/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=users/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete

// Reconcile creates the password of a user when they have none, and reports in the Ready
// condition whether the user can sign in.
func (r *UserReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var user gitopsv1alpha1.User
	if err := r.Get(ctx, req.NamespacedName, &user); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	name, problem, err := r.ensurePassword(ctx, &user)
	if err != nil {
		return ctrl.Result{}, err
	}

	cond := metav1.Condition{Type: ConditionReady, ObservedGeneration: user.Generation}
	switch {
	case problem != "":
		cond.Status, cond.Reason, cond.Message = metav1.ConditionFalse, "PasswordUnavailable", problem
	case user.Spec.Disabled:
		cond.Status, cond.Reason, cond.Message = metav1.ConditionFalse, "Disabled", "The user is disabled"
	default:
		cond.Status, cond.Reason, cond.Message = metav1.ConditionTrue, "PasswordSet", fmt.Sprintf("The password is in the Secret %s", name)
	}
	if meta.SetStatusCondition(&user.Status.Conditions, cond) || user.Status.PasswordSecret != name {
		user.Status.PasswordSecret = name
		if err := r.Status().Update(ctx, &user); err != nil {
			// A conflict means this reconcile read an old copy of the User. The newer one has its own event.
			if apierrors.IsConflict(err) {
				return ctrl.Result{}, nil
			}
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
		log.Info("Updated User", "name", user.Name, "ready", cond.Status)
	}
	if problem != "" {
		return ctrl.Result{RequeueAfter: userRecheck}, nil
	}
	return ctrl.Result{}, nil
}

// ensurePassword creates the default Secret when it is missing. A Secret named in the spec is the
// owner's responsibility and is only checked. It returns the Secret name and, when the user cannot
// sign in because of it, the reason.
func (r *UserReconciler) ensurePassword(ctx context.Context, u *gitopsv1alpha1.User) (name, problem string, err error) {
	name, key := auth.PasswordSecret(u)
	var secret corev1.Secret
	err = r.Get(ctx, types.NamespacedName{Namespace: u.Namespace, Name: name}, &secret)
	switch {
	case err == nil:
		if len(secret.Data[key]) < auth.MinPasswordLength {
			return name, fmt.Sprintf("The Secret %s needs the key %s with at least %d characters", name, key, auth.MinPasswordLength), nil
		}
		return name, "", nil
	case !apierrors.IsNotFound(err):
		return name, "", err
	case u.Spec.PasswordSecretRef != nil:
		return name, fmt.Sprintf("The Secret %s was not found", name), nil
	}

	password, err := auth.GeneratePassword()
	if err != nil {
		return name, "", err
	}
	secret = corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: u.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{key: []byte(password)},
	}
	if err := controllerutil.SetControllerReference(u, &secret, r.Scheme); err != nil {
		return name, "", err
	}
	if err := r.Create(ctx, &secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return name, "", err
	}
	return name, "", nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *UserReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&gitopsv1alpha1.User{}).
		Owns(&corev1.Secret{}).
		Named("user").
		Complete(r)
}
