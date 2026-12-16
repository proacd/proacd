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
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/source"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/tunnel"
)

const (
	defaultTokenKey      = "token"
	clusterResyncPeriod  = 30 * time.Second
	agentTokenSecretSufx = "-agent-token"
)

// AgentStatus is what the controller needs to know about connected agents.
type AgentStatus interface {
	Connected(k tunnel.Key) (tunnel.Info, bool)
	Events() <-chan tunnel.Key
}

// ClusterReconciler reconciles a Cluster object
type ClusterReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// Agents reports which agents are connected. When nil, every cluster shows as disconnected.
	Agents AgentStatus
}

// +kubebuilder:rbac:groups=gitops.proacd.io,resources=clusters,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=clusters/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create

// AgentTokenSecret returns the Secret name and key that hold the token of a cluster's agent.
func AgentTokenSecret(c *gitopsv1alpha1.Cluster) (name, key string) {
	name, key = c.Name+agentTokenSecretSufx, defaultTokenKey
	if ref := c.Spec.AgentTokenSecretRef; ref != nil {
		name = ref.Name
		if ref.Key != "" {
			key = ref.Key
		}
	}
	return name, key
}

// NewTokenVerifier checks agent tokens against the Secret of the Cluster they claim to be.
func NewTokenVerifier(c client.Reader) tunnel.Verifier {
	return func(ctx context.Context, k tunnel.Key, token string) bool {
		var cluster gitopsv1alpha1.Cluster
		if err := c.Get(ctx, types.NamespacedName{Namespace: k.Namespace, Name: k.Name}, &cluster); err != nil {
			return false
		}
		name, key := AgentTokenSecret(&cluster)
		var secret corev1.Secret
		if err := c.Get(ctx, types.NamespacedName{Namespace: k.Namespace, Name: name}, &secret); err != nil {
			return false
		}
		want := secret.Data[key]
		return len(want) > 0 && subtle.ConstantTimeCompare(want, []byte(token)) == 1
	}
}

// Reconcile creates the agent token and reports whether the agent is connected.
func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var cluster gitopsv1alpha1.Cluster
	if err := r.Get(ctx, req.NamespacedName, &cluster); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !cluster.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	cond := metav1.Condition{Type: ConditionReady, ObservedGeneration: cluster.Generation}

	if err := r.ensureToken(ctx, &cluster); err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "TokenUnavailable"
		cond.Message = err.Error()
		log.Info("Agent token is not available", "cluster", req.NamespacedName, "error", err.Error())
		cluster.Status.Connected = false
	} else if info, ok := r.connected(req.NamespacedName); ok {
		now := metav1.NewTime(info.LastSeen)
		cluster.Status.Connected = true
		cluster.Status.LastHeartbeat = &now
		cluster.Status.AgentVersion = info.AgentVersion
		cluster.Status.KubernetesVersion = info.KubernetesVersion
		cond.Status = metav1.ConditionTrue
		cond.Reason = "AgentConnected"
		cond.Message = "The agent is connected"
	} else {
		cluster.Status.Connected = false
		cond.Status = metav1.ConditionFalse
		cond.Reason = "AgentDisconnected"
		cond.Message = "Waiting for the agent to connect"
	}
	meta.SetStatusCondition(&cluster.Status.Conditions, cond)

	if err := r.Status().Update(ctx, &cluster); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: clusterResyncPeriod}, nil
}

func (r *ClusterReconciler) connected(n types.NamespacedName) (tunnel.Info, bool) {
	if r.Agents == nil {
		return tunnel.Info{}, false
	}
	return r.Agents.Connected(tunnel.Key{Namespace: n.Namespace, Name: n.Name})
}

// ensureToken creates the default token Secret. A Secret named in the spec is
// the owner's responsibility and is only checked.
func (r *ClusterReconciler) ensureToken(ctx context.Context, c *gitopsv1alpha1.Cluster) error {
	name, key := AgentTokenSecret(c)
	var secret corev1.Secret
	err := r.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: name}, &secret)
	switch {
	case err == nil:
		if len(secret.Data[key]) == 0 {
			return fmt.Errorf("secret %q has no key %q", name, key)
		}
		return nil
	case !apierrors.IsNotFound(err):
		return err
	case c.Spec.AgentTokenSecretRef != nil:
		return fmt.Errorf("secret %q not found", name)
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	secret = corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: c.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{key: []byte(hex.EncodeToString(buf))},
	}
	if err := controllerutil.SetControllerReference(c, &secret, r.Scheme); err != nil {
		return err
	}
	if err := r.Create(ctx, &secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *ClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	b := ctrl.NewControllerManagedBy(mgr).
		// Status updates must not wake the controller; the heartbeat has its own timer.
		For(&gitopsv1alpha1.Cluster{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Named("cluster")

	if r.Agents != nil {
		// Connect and disconnect events wake the cluster at once instead of at the next resync.
		ch := make(chan event.GenericEvent, 16)
		if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			for {
				select {
				case <-ctx.Done():
					return nil
				case k := <-r.Agents.Events():
					obj := &gitopsv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Namespace: k.Namespace, Name: k.Name}}
					select {
					case ch <- event.GenericEvent{Object: obj}:
					case <-ctx.Done():
						return nil
					}
				}
			}
		})); err != nil {
			return err
		}
		b = b.WatchesRawSource(source.Channel(ch, &handler.EnqueueRequestForObject{}))
	}
	return b.Complete(r)
}
