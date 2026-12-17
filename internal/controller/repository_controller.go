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
	"errors"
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
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/git"
)

const (
	repoTypeGit = "git"

	// ConditionReady tells whether the repository can be reached.
	ConditionReady = "Ready"

	repositoryRecheckInterval = 5 * time.Minute
	repositoryRetryInterval   = time.Minute
)

// A Secret that is created together with its repository (by a tool that makes it, or an operator) may show up a
// little later. Before reporting it as missing, the check looks for it a few times.
var (
	secretLookups     = 5
	secretLookupDelay = 2 * time.Second
)

// errSecretNotFound says the Secret a repository refers to does not exist.
type errSecretNotFound struct{ name string }

func (e errSecretNotFound) Error() string { return fmt.Sprintf("secret %q not found", e.name) }

// GitChecker verifies that a Git repository is reachable.
type GitChecker interface {
	Check(ctx context.Context, o git.Options) error
}

// RepositoryReconciler reconciles a Repository object
type RepositoryReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// Git checks connectivity. Defaults to a real client.
	Git GitChecker
}

// +kubebuilder:rbac:groups=gitops.proacd.io,resources=repositories,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=repositories/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=repositories/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch

// Reconcile checks that the repository is reachable with its credentials and
// reports the result in status.conditions.
func (r *RepositoryReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var repo gitopsv1alpha1.Repository
	if err := r.Get(ctx, req.NamespacedName, &repo); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	cond := metav1.Condition{Type: ConditionReady, ObservedGeneration: repo.Generation}
	next := repositoryRecheckInterval

	switch err := r.check(ctx, &repo); {
	case err == nil:
		cond.Status = metav1.ConditionTrue
		cond.Reason = "Reachable"
		cond.Message = "Repository is reachable"
	case isUnsupported(err):
		cond.Status = metav1.ConditionUnknown
		cond.Reason = "UnsupportedType"
		cond.Message = err.Error()
	default:
		cond.Status = metav1.ConditionFalse
		cond.Reason = "Unreachable"
		cond.Message = err.Error()
		next = repositoryRetryInterval
		log.Info("Repository check failed", "repository", req.NamespacedName, "error", err.Error())
	}

	now := metav1.Now()
	repo.Status.LastCheck = &now
	meta.SetStatusCondition(&repo.Status.Conditions, cond)
	if err := r.Status().Update(ctx, &repo); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: next}, nil
}

type unsupportedError string

func (e unsupportedError) Error() string { return string(e) }

func isUnsupported(err error) bool {
	_, ok := err.(unsupportedError)
	return ok
}

func (r *RepositoryReconciler) check(ctx context.Context, repo *gitopsv1alpha1.Repository) error {
	if t := repo.Spec.Type; t != "" && t != repoTypeGit {
		return unsupportedError(fmt.Sprintf("repository type %q is not supported yet", t))
	}

	auth, err := r.credentials(ctx, repo)
	if err != nil {
		return err
	}

	checker := r.Git
	if checker == nil {
		checker = &git.Client{}
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return checker.Check(checkCtx, git.Options{
		URL:                   repo.Spec.URL,
		Auth:                  auth,
		InsecureSkipTLSVerify: repo.Spec.InsecureSkipTLSVerify,
	})
}

// credentials reads username, password and token from the referenced Secret.
func (r *RepositoryReconciler) credentials(ctx context.Context, repo *gitopsv1alpha1.Repository) (*git.Auth, error) {
	for attempt := 1; ; attempt++ {
		auth, err := LoadGitAuth(ctx, r.Client, repo)
		var missing errSecretNotFound
		if !errors.As(err, &missing) || attempt >= secretLookups {
			return auth, err
		}
		select {
		case <-time.After(secretLookupDelay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// LoadGitAuth reads the credentials of a repository from its Secret, if any.
// The Secret lives in the same namespace as the Repository and may hold the
// keys "username", "password" and "token" for HTTP(S), and "ssh-privatekey", "passphrase" and "known_hosts" for SSH.
func LoadGitAuth(ctx context.Context, c client.Reader, repo *gitopsv1alpha1.Repository) (*git.Auth, error) {
	auth := &git.Auth{}
	if ref := repo.Spec.SecretRef; ref != nil {
		var secret corev1.Secret
		key := types.NamespacedName{Namespace: repo.Namespace, Name: ref.Name}
		if err := c.Get(ctx, key, &secret); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, errSecretNotFound{name: ref.Name}
			}
			return nil, err
		}
		auth = &git.Auth{
			Username: string(secret.Data["username"]),
			Password: string(secret.Data["password"]),
			Token:    string(secret.Data["token"]),

			SSHPrivateKey: string(secret.Data["ssh-privatekey"]),
			Passphrase:    string(secret.Data["passphrase"]),
			KnownHosts:    string(secret.Data["known_hosts"]),
		}
	} else if !git.IsSSH(repo.Spec.URL) {
		return nil, nil
	}
	if git.IsSSH(repo.Spec.URL) {
		hub, err := hubKnownHosts(ctx, c, repo.Namespace)
		if err != nil {
			return nil, err
		}
		auth.HubKnownHosts = hub
	}
	return auth, nil
}

// KnownHostsNamespace is where the hub looks for the ConfigMap of trusted host keys. When empty, it is the
// namespace of the repository.
var KnownHostsNamespace string

// hubKnownHosts reads the host keys the administrators trust for every repository. A missing ConfigMap means none.
func hubKnownHosts(ctx context.Context, c client.Reader, fallbackNamespace string) (string, error) {
	ns := KnownHostsNamespace
	if ns == "" {
		ns = fallbackNamespace
	}
	var cm corev1.ConfigMap
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: git.KnownHostsConfigMap}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return "", nil
		}
		return "", fmt.Errorf("reading the ConfigMap %s: %w", git.KnownHostsConfigMap, err)
	}
	return cm.Data["known_hosts"], nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *RepositoryReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&gitopsv1alpha1.Repository{}).
		Named("repository").
		Complete(r)
}
