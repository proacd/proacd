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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlcontroller "sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/addons"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/engine"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/render"
)

const (
	// LabelApplication marks every object an Application applies.
	LabelApplication = "gitops.proacd.io/application"
	// LabelApplicationNamespace is the namespace of the owning Application.
	LabelApplicationNamespace = "gitops.proacd.io/application-namespace"
	// AnnotationSync, set on an Application, requests one sync. The controller removes it.
	AnnotationSync = "gitops.proacd.io/sync"
	// AnnotationRollback, set with AnnotationSync on an Application, asks for one sync of an earlier revision of its
	// source, which must be in its history. The controller removes it.
	AnnotationRollback = "gitops.proacd.io/rollback"
	// AnnotationRefresh is set, on an Application or a Pipeline, to the time Git was told to have changed (a webhook).
	// Changing it wakes the controller, which looks at Git at once; nothing removes it.
	AnnotationRefresh = "gitops.proacd.io/refresh"

	// finalizerResources holds an application in deletion until its resources are deleted.
	finalizerResources = "gitops.proacd.io/resources"
	// deletionPolicyDelete is the value of spec.deletionPolicy that deletes the resources.
	deletionPolicyDelete = "Delete"

	statusUnknown = "Unknown"
	kindNamespace = "Namespace"

	fieldManager = "proacd"

	appResyncInterval = 3 * time.Minute
	appRetryInterval  = time.Minute
	// appSettlingInterval is how often an application that is still rolling out is checked.
	appSettlingInterval = 15 * time.Second
	// appWorkers is how many applications are reconciled at once. Each one may hold a checkout and a rendered
	// chart in memory, which is what keeps this number small.
	appWorkers   = 4
	fetchTimeout = 2 * time.Minute
	maxReasons   = 5
)

// SourceFetcher downloads a revision of a repository.
type SourceFetcher interface {
	Fetch(ctx context.Context, o git.Options, revision, dest string) (string, error)
}

// ApplicationReconciler reconciles a Application object
type ApplicationReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// Fetcher downloads sources. Defaults to a real Git client.
	Fetcher SourceFetcher
	// Clusters finds the clusters applications are deployed to.
	Clusters ClusterResolver
}

// The hub applies whatever the Git sources contain, so it needs the same reach as
// the people who own those sources: on the hub's own cluster that means cluster admin.
// Restrict this role if the hub should only manage some kinds.
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=applications,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=applications/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=applications/finalizers,verbs=update
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=projects;repositories;environments,verbs=get;list;watch
// +kubebuilder:rbac:groups=*,resources=*,verbs=*

// reasonError carries the machine readable reason of a failure.
type reasonError struct {
	Reason string
	Err    error
}

func (e *reasonError) Error() string { return e.Err.Error() }

func fail(reason, format string, args ...any) *reasonError {
	return &reasonError{Reason: reason, Err: fmt.Errorf(format, args...)}
}

// finalize deletes what the application deployed, when it asked for that, and lets it go.
func (r *ApplicationReconciler) finalize(ctx context.Context, app *gitopsv1alpha1.Application) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(app, finalizerResources) {
		return ctrl.Result{}, nil
	}
	log := logf.FromContext(ctx)
	if app.Spec.DeletionPolicy == deletionPolicyDelete && len(app.Status.Resources) > 0 {
		if r.Clusters == nil {
			return ctrl.Result{}, errors.New("no cluster resolver configured")
		}
		target, err := r.Clusters.Resolve(ctx, HubNamespace, app.Spec.Destination.Cluster)
		if err != nil {
			// Keep the application: deleting what it deployed needs the cluster.
			log.Info("Waiting for the cluster to delete the resources of Application", "application", client.ObjectKeyFromObject(app), "error", err.Error())
			return ctrl.Result{RequeueAfter: appRetryInterval}, nil
		}
		// Reverse order, so that what depends on something goes first.
		for _, ref := range slices.Backward(app.Status.Resources) {
			if err := deleteLive(ctx, target, ref); err != nil {
				return ctrl.Result{}, fmt.Errorf("deleting %s: %w", describe(ref), err)
			}
		}
		log.Info("Deleted the resources of Application", "application", client.ObjectKeyFromObject(app), "count", len(app.Status.Resources))
	}
	orig := app.DeepCopy()
	controllerutil.RemoveFinalizer(app, finalizerResources)
	return ctrl.Result{}, client.IgnoreNotFound(r.Patch(ctx, app, client.MergeFrom(orig)))
}

// Reconcile compares Git with the cluster and, when the sync policy asks for it, applies the difference.
func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var app gitopsv1alpha1.Application
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !app.DeletionTimestamp.IsZero() {
		return r.finalize(ctx, &app)
	}
	// The finalizer exists only while the application asks to have its resources deleted, so that
	// the default (Orphan) can never leave an application stuck in deletion.
	if wantsFinalizer := app.Spec.DeletionPolicy == deletionPolicyDelete; wantsFinalizer != controllerutil.ContainsFinalizer(&app, finalizerResources) {
		orig := app.DeepCopy()
		if wantsFinalizer {
			controllerutil.AddFinalizer(&app, finalizerResources)
		} else {
			controllerutil.RemoveFinalizer(&app, finalizerResources)
		}
		if err := r.Patch(ctx, &app, client.MergeFrom(orig)); err != nil {
			return ctrl.Result{}, err
		}
	}

	// A sync request is consumed first, so the later status update cannot be
	// overwritten by the patch response.
	var sr syncRequest
	if by, ok := app.Annotations[AnnotationSync]; ok {
		sr = syncRequest{manual: true, by: by, rollback: app.Annotations[AnnotationRollback]}
		orig := app.DeepCopy()
		delete(app.Annotations, AnnotationSync)
		delete(app.Annotations, AnnotationRollback)
		if err := r.Patch(ctx, &app, client.MergeFrom(orig)); err != nil {
			return ctrl.Result{}, err
		}
	}

	next := appResyncInterval
	cond := metav1.Condition{Type: ConditionReady, ObservedGeneration: app.Generation}
	if rerr := r.reconcileApp(ctx, &app, sr); rerr != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = rerr.Reason
		cond.Message = rerr.Error()
		next = appRetryInterval
		if rerr.Reason == "ClusterUnavailable" {
			// Nothing can be said about a cluster that cannot be reached: a stale "Healthy" would mislead.
			app.Status.SyncStatus, app.Status.HealthStatus = statusUnknown, statusUnknown
		}
		if app.Status.SyncStatus == "" {
			app.Status.SyncStatus = statusUnknown
		}
		if app.Status.HealthStatus == "" {
			app.Status.HealthStatus = statusUnknown
		}
		log.Info("Application reconcile failed", "application", req.NamespacedName, "reason", rerr.Reason, "error", rerr.Error())
	} else {
		cond.Status = metav1.ConditionTrue
		cond.Reason = reasonReconciled
		cond.Message = "Application compared with Git"
		if app.Status.HealthStatus == engine.Progressing {
			// Look again soon: a rollout that is under way ends in minutes, not in a full resync.
			next = appSettlingInterval
		}
	}
	meta.SetStatusCondition(&app.Status.Conditions, cond)

	if err := r.Status().Update(ctx, &app); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: next}, nil
}

// clusterInfo asks the cluster what a Helm chart may ask about it. Whatever cannot be learned is left
// empty, and Helm then uses its own defaults.
func clusterInfo(target *TargetCluster) render.ClusterInfo {
	var info render.ClusterInfo
	if target == nil || target.Discovery == nil {
		return info
	}
	if v, err := target.Discovery.ServerVersion(); err == nil {
		info.KubeVersion = v.GitVersion
	}
	if groups, err := target.Discovery.ServerGroups(); err == nil {
		for _, g := range groups.Groups {
			for _, v := range g.Versions {
				info.APIVersions = append(info.APIVersions, v.GroupVersion)
			}
		}
	}
	return info
}

// item is one rendered object ready to be compared and applied.
type item struct {
	obj        *unstructured.Unstructured
	ref        gitopsv1alpha1.ResourceRef
	namespaced bool
}

// followEnvironment keeps the destination of an application in line with its environment, so that
// everything that reads the destination (the cluster to deploy to, the pipelines, the interface)
// sees where the environment is now.
func (r *ApplicationReconciler) followEnvironment(ctx context.Context, app *gitopsv1alpha1.Application) *reasonError {
	if app.Spec.Environment == "" {
		return nil
	}
	var env gitopsv1alpha1.Environment
	if err := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: app.Spec.Environment}, &env); err != nil {
		if apierrors.IsNotFound(err) {
			return fail("EnvironmentNotFound", "environment %q not found", app.Spec.Environment)
		}
		return fail("EnvironmentError", "reading environment: %v", err)
	}
	if env.Spec.Project != app.Spec.Project {
		return fail("EnvironmentDenied", "environment %q belongs to project %q, not to %q", env.Name, env.Spec.Project, app.Spec.Project)
	}
	if env.Spec.Cluster == "" {
		return fail("EnvironmentIncomplete", "environment %q has no cluster", env.Name)
	}
	want := gitopsv1alpha1.ApplicationDestination{Cluster: env.Spec.Cluster, Namespace: env.Spec.Namespace}
	if app.Spec.Destination == want {
		return nil
	}
	orig := app.DeepCopy()
	app.Spec.Destination = want
	if err := r.Patch(ctx, app, client.MergeFrom(orig)); err != nil {
		return fail("EnvironmentError", "updating the destination: %v", err)
	}
	return nil
}

// syncRequest is what someone asked of one reconcile: a sync, and perhaps of an earlier revision.
type syncRequest struct {
	manual   bool
	by       string
	rollback string
}

// trigger is how a sync began, as the history says it.
func (q syncRequest) trigger() string {
	switch {
	case q.rollback != "":
		return triggerRollback
	case q.manual:
		return triggerManual
	}
	return triggerAutomated
}

func (r *ApplicationReconciler) reconcileApp(ctx context.Context, app *gitopsv1alpha1.Application, req syncRequest) *reasonError {
	if rerr := r.followEnvironment(ctx, app); rerr != nil {
		return rerr
	}
	spec := app.Spec

	// 1. Project rules. An application lives in the namespace of its project, so whoever may create
	// things there is whoever the project trusts.
	if want := ProjectNamespace(spec.Project); app.Namespace != want {
		return fail("WrongNamespace", "an application of project %q must live in the namespace %q, not in %q", spec.Project, want, app.Namespace)
	}
	var project gitopsv1alpha1.Project
	if err := r.Get(ctx, types.NamespacedName{Namespace: HubNamespace, Name: spec.Project}, &project); err != nil {
		if apierrors.IsNotFound(err) {
			return fail("ProjectNotFound", "project %q not found", spec.Project)
		}
		return fail("ProjectError", "reading project: %v", err)
	}
	// The configuration repository is open to every project, each in its own folder.
	var repo gitopsv1alpha1.Repository
	var repoErr error
	if spec.Source.Builtin == "" {
		repoErr = r.Get(ctx, types.NamespacedName{Namespace: HubNamespace, Name: spec.Source.Repository}, &repo)
		if repoErr == nil {
			configrepo.Allow(&project, &repo)
		}
	}
	var values *valuesSource
	if spec.Source.Values != nil {
		var rerr *reasonError
		if values, rerr = r.valuesRepository(ctx, &project, spec); rerr != nil {
			return rerr
		}
	}
	if err := checkProjectSource(&project, spec); err != nil {
		return fail("ProjectDenied", "%v", err)
	}

	if spec.Source.Builtin != "" {
		return r.reconcileBuiltin(ctx, app, &project, req)
	}
	if rerr := applyRollback(&spec, values, req.rollback); rerr != nil {
		return rerr
	}

	// 2. Repository and credentials.
	if err := repoErr; err != nil {
		if apierrors.IsNotFound(err) {
			return fail("RepositoryNotFound", "repository %q not found", spec.Source.Repository)
		}
		return fail("RepositoryError", "reading repository: %v", err)
	}
	if err := configrepo.CheckPath(&repo, spec.Project, spec.Source.Path); err != nil {
		return fail("ProjectDenied", "%v", err)
	}
	if repo.Spec.Type != "" && repo.Spec.Type != repoTypeGit {
		return fail("UnsupportedRepository", "repository type %q is not supported yet", repo.Spec.Type)
	}
	auth, err := LoadGitAuth(ctx, r.Client, &repo)
	if err != nil {
		return fail("RepositoryError", "%v", err)
	}

	// 3. Destination cluster.
	if r.Clusters == nil {
		return fail("ClusterUnavailable", "no cluster resolver configured")
	}
	target, err := r.Clusters.Resolve(ctx, HubNamespace, spec.Destination.Cluster)
	if err != nil {
		return fail("ClusterUnavailable", "%v", err)
	}

	// 4. Fetch and render.
	revision, objs, rerr := r.renderSource(ctx, app, spec, repo, auth, values, clusterInfo(target))
	if rerr != nil {
		return rerr
	}
	if req.rollback == "" {
		// A rollback fetches an old commit, which says nothing about the tip of the source.
		app.Status.SourceRevision = revision
	}

	// 5. Resolve scopes, apply project rules to every object.
	items, rerr := prepare(app, &project, target, objs)
	if rerr != nil {
		return rerr
	}

	// 6. Compare.
	ev, err := evaluate(ctx, target, app, items)
	if err != nil {
		return fail("CompareFailed", "%v", err)
	}

	// 7. Sync when asked for.
	if r.shouldSync(app, ev, revision, req.manual) {
		if rerr := r.sync(ctx, target, app, items, ev, revision, req); rerr != nil {
			return rerr
		}
		ev, err = evaluate(ctx, target, app, items)
		if err != nil {
			return fail("CompareFailed", "%v", err)
		}
	}

	// 8. Report.
	r.report(app, items, ev)
	if req.rollback != "" {
		// What was compared is the old revision, so "Synced" would be a lie: the source is somewhere newer.
		app.Status.SyncStatus = "OutOfSync"
		app.Status.OutOfSyncReason = fmt.Sprintf("Rolled back to %s; the source is at a newer revision", shortRevision(revision))
	}
	return nil
}

// applyRollback points what is read at the revision a person asked to go back to.
func applyRollback(spec *gitopsv1alpha1.ApplicationSpec, values *valuesSource, revision string) *reasonError {
	if revision == "" {
		return nil
	}
	// Automatic sync would put the newer revision back at once, and the person would think the rollback failed.
	if a := spec.SyncPolicy; a != nil && a.Automated != nil && !spec.Paused {
		return fail("RollbackDenied", "pause the application before rolling back, or it would sync the newer revision again")
	}
	// What a managed application goes back to is what its configuration said: values and version.
	if values != nil {
		values.source.TargetRevision = revision
		return nil
	}
	spec.Source.TargetRevision = revision
	return nil
}

// shortRevision is a commit as people say it.
func shortRevision(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

// reconcileBuiltin is reconcileApp for software the hub carries: the objects come from the hub itself, at the
// version it was built with, so there is no repository to read.
func (r *ApplicationReconciler) reconcileBuiltin(ctx context.Context, app *gitopsv1alpha1.Application, project *gitopsv1alpha1.Project, req syncRequest) *reasonError {
	spec := app.Spec
	if req.rollback != "" {
		return fail("RollbackDenied", "software the hub carries has one version: the one of the hub")
	}
	if r.Clusters == nil {
		return fail("ClusterUnavailable", "no cluster resolver configured")
	}
	target, err := r.Clusters.Resolve(ctx, HubNamespace, spec.Destination.Cluster)
	if err != nil {
		return fail("ClusterUnavailable", "%v", err)
	}
	objs, err := addons.Render(ctx, spec.Source.Builtin, clusterInfo(target))
	if err != nil {
		return fail("RenderFailed", "%v", err)
	}
	revision := addons.Revision(spec.Source.Builtin)
	app.Status.SourceRevision = revision

	items, rerr := prepare(app, project, target, objs)
	if rerr != nil {
		return rerr
	}
	ev, err := evaluate(ctx, target, app, items)
	if err != nil {
		return fail("CompareFailed", "%v", err)
	}
	if r.shouldSync(app, ev, revision, req.manual) {
		if rerr := r.sync(ctx, target, app, items, ev, revision, req); rerr != nil {
			return rerr
		}
		if ev, err = evaluate(ctx, target, app, items); err != nil {
			return fail("CompareFailed", "%v", err)
		}
	}
	r.report(app, items, ev)
	return nil
}

// renderSource reads what an application deploys: its manifests, or for a managed one its templates with the
// values of the configuration repository.
func (r *ApplicationReconciler) renderSource(ctx context.Context, app *gitopsv1alpha1.Application, spec gitopsv1alpha1.ApplicationSpec, repo gitopsv1alpha1.Repository, auth *git.Auth, values *valuesSource, cluster render.ClusterInfo) (string, []*unstructured.Unstructured, *reasonError) {
	app.Status.TemplatesRevision = ""
	if values == nil {
		return r.fetchAndRender(ctx, spec, repo, auth, cluster)
	}
	revision, templates, objs, rerr := r.fetchManaged(ctx, app.Name, spec, repo, auth, values, cluster)
	app.Status.TemplatesRevision = templates
	return revision, objs, rerr
}

func (r *ApplicationReconciler) fetchAndRender(ctx context.Context, spec gitopsv1alpha1.ApplicationSpec, repo gitopsv1alpha1.Repository, auth *git.Auth, cluster render.ClusterInfo) (string, []*unstructured.Unstructured, *reasonError) {
	fetcher := r.Fetcher
	if fetcher == nil {
		fetcher = &git.Client{Cache: git.Shared}
	}

	tmp, err := os.MkdirTemp("", "proacd-src-")
	if err != nil {
		return "", nil, fail("FetchFailed", "creating work directory: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	dest := filepath.Join(tmp, "src")
	revision, err := fetcher.Fetch(fetchCtx, git.Options{
		URL:                   repo.Spec.URL,
		Auth:                  auth,
		InsecureSkipTLSVerify: repo.Spec.InsecureSkipTLSVerify,
	}, spec.Source.TargetRevision, dest)
	if err != nil {
		return "", nil, fail("FetchFailed", "%v", err)
	}

	// The leading slash makes ".." harmless: the path can never leave the checkout.
	srcPath := filepath.Join(dest, filepath.Clean("/"+spec.Source.Path))
	opts := render.Options{Type: spec.Source.Type, Namespace: spec.Destination.Namespace, Cluster: cluster}
	if h := spec.Source.Helm; h != nil {
		opts.Helm = render.HelmOptions{ReleaseName: h.ReleaseName, ValueFiles: h.ValueFiles}
	}
	objs, err := render.Render(ctx, srcPath, opts)
	if err != nil {
		return "", nil, fail("RenderFailed", "%v", err)
	}
	return revision, objs, nil
}

// prepare resolves the scope of every object, defaults its namespace, enforces
// the project rules and adds the tracking labels.
func prepare(app *gitopsv1alpha1.Application, project *gitopsv1alpha1.Project, target *TargetCluster, objs []*unstructured.Unstructured) ([]item, *reasonError) {
	cluster := app.Spec.Destination.Cluster
	seen := map[gitopsv1alpha1.ResourceRef]bool{}
	items := make([]item, 0, len(objs))

	for _, o := range objs {
		obj := o.DeepCopy()
		unstructured.RemoveNestedField(obj.Object, "status")
		gvk := obj.GroupVersionKind()

		namespaced, err := isNamespaced(target, gvk, objs)
		if err != nil {
			return nil, fail("UnknownKind", "%s %q: %v", gvk.Kind, obj.GetName(), err)
		}

		if namespaced {
			if obj.GetNamespace() == "" {
				obj.SetNamespace(app.Spec.Destination.Namespace)
			}
			if obj.GetNamespace() == "" {
				return nil, fail("InvalidManifest", "%s %q has no namespace and the application has no destination namespace", gvk.Kind, obj.GetName())
			}
			if !destinationAllowed(project, cluster, obj.GetNamespace()) {
				return nil, fail("ProjectDenied", "project %q does not allow deploying to namespace %q of cluster %q", project.Name, obj.GetNamespace(), cluster)
			}
		} else {
			obj.SetNamespace("")
			if !clusterResourceAllowed(project, cluster, obj) {
				return nil, fail("ProjectDenied", "project %q does not allow the cluster scoped kind %s", project.Name, gvk.Kind)
			}
		}

		labels := obj.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels[LabelApplication] = app.Name
		labels[LabelApplicationNamespace] = app.Namespace
		obj.SetLabels(labels)

		ref := gitopsv1alpha1.ResourceRef{
			Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind,
			Namespace: obj.GetNamespace(), Name: obj.GetName(),
		}
		if seen[ref] {
			return nil, fail("InvalidManifest", "%s is defined more than once", describe(ref))
		}
		seen[ref] = true
		items = append(items, item{obj: obj, ref: ref, namespaced: namespaced})
	}
	return items, nil
}

// isNamespaced asks the cluster. For a kind the cluster does not know yet it
// falls back to a CustomResourceDefinition rendered by the same source.
func isNamespaced(target *TargetCluster, gvk schema.GroupVersionKind, all []*unstructured.Unstructured) (bool, error) {
	mapping, err := target.Mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err == nil {
		return mapping.Scope.Name() == meta.RESTScopeNameNamespace, nil
	}
	if !meta.IsNoMatchError(err) {
		return false, err
	}
	for _, o := range all {
		if o.GetKind() != "CustomResourceDefinition" {
			continue
		}
		group, _, _ := unstructured.NestedString(o.Object, "spec", "group")
		kind, _, _ := unstructured.NestedString(o.Object, "spec", "names", "kind")
		if group == gvk.Group && kind == gvk.Kind {
			scope, _, _ := unstructured.NestedString(o.Object, "spec", "scope")
			return scope != "Cluster", nil
		}
	}
	return false, fmt.Errorf("kind %s/%s is not installed in the cluster; install its CustomResourceDefinition first", gvk.GroupVersion(), gvk.Kind)
}

// evaluation is the result of comparing Git with the cluster.
type evaluation struct {
	reasons []string
	live    map[gitopsv1alpha1.ResourceRef]*unstructured.Unstructured
	prune   []gitopsv1alpha1.ResourceRef
}

func (e *evaluation) inSync() bool { return len(e.reasons) == 0 }

func evaluate(ctx context.Context, target *TargetCluster, app *gitopsv1alpha1.Application, items []item) (*evaluation, error) {
	ev := &evaluation{live: map[gitopsv1alpha1.ResourceRef]*unstructured.Unstructured{}}
	desired := map[gitopsv1alpha1.ResourceRef]bool{}

	for _, it := range items {
		desired[it.ref] = true
		live, err := getLive(ctx, target, it.ref)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", describe(it.ref), err)
		}
		ev.live[it.ref] = live
		if live == nil {
			ev.reasons = append(ev.reasons, describe(it.ref)+": does not exist in the cluster")
			continue
		}
		for _, d := range engine.Diff(comparable(it.obj), live.Object) {
			ev.reasons = append(ev.reasons, describe(it.ref)+": "+d)
		}
	}

	for _, ref := range app.Status.Resources {
		if desired[ref] {
			continue
		}
		live, err := getLive(ctx, target, ref)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", describe(ref), err)
		}
		if live != nil && live.GetLabels()[LabelApplication] == app.Name && live.GetLabels()[LabelApplicationNamespace] == app.Namespace {
			ev.prune = append(ev.prune, ref)
			ev.reasons = append(ev.reasons, describe(ref)+": no longer in Git")
		}
	}
	return ev, nil
}

// comparable returns the object as it must be compared with the cluster.
// Secret.stringData is write-only: the API server stores it under data.
func comparable(obj *unstructured.Unstructured) map[string]any {
	out := obj.DeepCopy().Object
	if obj.GetKind() == "Secret" {
		delete(out, "stringData")
	}
	return out
}

func (r *ApplicationReconciler) shouldSync(app *gitopsv1alpha1.Application, ev *evaluation, revision string, manual bool) bool {
	// A sync someone asked for is applied even when nothing differs, as in Argo CD: it confirms the
	// state, restarts nothing and records when it happened.
	if manual {
		return true
	}
	if ev.inSync() {
		return false
	}
	auto := app.Spec.SyncPolicy
	if app.Spec.Paused || auto == nil || auto.Automated == nil {
		return false
	}
	// A new revision is always synced. Without a new revision only drift
	// is left, and that is reverted only when selfHeal is on.
	return revision != app.Status.Revision || auto.Automated.SelfHeal
}

func (r *ApplicationReconciler) sync(ctx context.Context, target *TargetCluster, app *gitopsv1alpha1.Application, items []item, ev *evaluation, revision string, req syncRequest) *reasonError {
	objs := make([]*unstructured.Unstructured, len(items))
	for i, it := range items {
		objs[i] = it.obj
	}
	if p := app.Spec.SyncPolicy; p != nil && p.CreateNamespace {
		if err := ensureNamespace(ctx, target, app.Spec.Destination.Namespace, objs); err != nil {
			return fail("SyncFailed", "creating Namespace %s: %v", app.Spec.Destination.Namespace, err)
		}
	}
	for _, obj := range engine.SortForApply(objs) {
		if err := apply(ctx, target, obj); err != nil {
			return fail("SyncFailed", "applying %s/%s: %v", obj.GetKind(), obj.GetName(), err)
		}
	}

	if p := app.Spec.SyncPolicy; p != nil && p.Automated != nil && p.Automated.Prune {
		for _, ref := range ev.prune {
			if err := deleteLive(ctx, target, ref); err != nil {
				return fail("SyncFailed", "pruning %s: %v", describe(ref), err)
			}
		}
	}

	refs := make([]gitopsv1alpha1.ResourceRef, len(items))
	for i, it := range items {
		refs[i] = it.ref
	}
	// Objects that were not pruned stay in the inventory so they are not forgotten.
	if p := app.Spec.SyncPolicy; p == nil || p.Automated == nil || !p.Automated.Prune {
		refs = append(refs, ev.prune...)
	}
	now := metav1.Now()
	app.Status.Resources = refs
	app.Status.Revision = revision
	app.Status.LastSyncedAt = &now
	recordSync(app, revision, req, now)
	return nil
}

const (
	triggerAutomated = "Automated"
	triggerManual    = "Manual"
	triggerRollback  = "Rollback"
	// syncSynced is the sync status of an application that matches its source.
	syncSynced = "Synced"
	// maxHistory is how many syncs an application remembers.
	maxHistory = 10
)

// recordSync adds a sync to the history of the application. The syncs the policy repeats for the same revision
// (self-heal putting back what someone changed) are not recorded, or they would push the revisions a rollback
// goes to out of the list.
func recordSync(app *gitopsv1alpha1.Application, revision string, req syncRequest, at metav1.Time) {
	h := app.Status.History
	trigger := req.trigger()
	if n := len(h); n > 0 && h[n-1].Revision == revision && trigger == triggerAutomated {
		return
	}
	next := int64(1)
	if n := len(h); n > 0 {
		next = h[n-1].ID + 1
	}
	h = append(h, gitopsv1alpha1.SyncRecord{ID: next, Revision: revision, SyncedAt: at, Trigger: trigger, By: req.by})
	if len(h) > maxHistory {
		h = h[len(h)-maxHistory:]
	}
	app.Status.History = h
}

// ensureNamespace creates the destination namespace unless the application brings its own.
func ensureNamespace(ctx context.Context, target *TargetCluster, name string, objs []*unstructured.Unstructured) error {
	if name == "" {
		return nil
	}
	for _, o := range objs {
		if o.GetKind() == kindNamespace && o.GetName() == name {
			return nil // it is applied with the rest
		}
	}
	ns := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": kindNamespace, "metadata": map[string]any{"name": name},
	}}
	return apply(ctx, target, ns)
}

func (r *ApplicationReconciler) report(app *gitopsv1alpha1.Application, items []item, ev *evaluation) {
	var live []*unstructured.Unstructured
	for _, it := range items {
		if obj := ev.live[it.ref]; obj != nil {
			live = append(live, obj)
		}
	}
	app.Status.Images = runningImages(live)
	if ev.inSync() {
		app.Status.SyncStatus = syncSynced
		app.Status.OutOfSyncReason = ""
	} else {
		app.Status.SyncStatus = "OutOfSync"
		reasons := ev.reasons
		more := 0
		if len(reasons) > maxReasons {
			more = len(reasons) - maxReasons
			reasons = reasons[:maxReasons]
		}
		msg := strings.Join(reasons, "; ")
		if more > 0 {
			msg += fmt.Sprintf("; and %d more", more)
		}
		app.Status.OutOfSyncReason = msg
	}

	statuses := make([]string, 0, len(items))
	for _, it := range items {
		if live := ev.live[it.ref]; live == nil {
			statuses = append(statuses, engine.Missing)
		} else {
			statuses = append(statuses, engine.Health(live))
		}
	}
	app.Status.HealthStatus = engine.Aggregate(statuses)
}

// SetupWithManager sets up the controller with the Manager.
func (r *ApplicationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&gitopsv1alpha1.Application{}).
		// An agent that connects or drops changes what its applications can do: look at them now
		// instead of at their next resync.
		Watches(&gitopsv1alpha1.Cluster{}, handler.EnqueueRequestsFromMapFunc(r.applicationsOfCluster),
			builder.WithPredicates(connectionChanged())).
		// An environment that moves takes its applications with it.
		Watches(&gitopsv1alpha1.Environment{}, handler.EnqueueRequestsFromMapFunc(r.applicationsOfEnvironment)).
		// Comparing one application with Git does not wait for the others: a slow source or cluster holds only one worker.
		WithOptions(ctrlcontroller.Options{MaxConcurrentReconciles: appWorkers}).
		Named("application").
		Complete(r)
}

// applicationsOfEnvironment maps an Environment to the applications deployed to it.
func (r *ApplicationReconciler) applicationsOfEnvironment(ctx context.Context, obj client.Object) []reconcile.Request {
	var apps gitopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	var out []reconcile.Request
	for i := range apps.Items {
		if apps.Items[i].Spec.Environment == obj.GetName() {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&apps.Items[i])})
		}
	}
	return out
}

// connectionChanged lets through the events in which a Cluster connected or disconnected.
func connectionChanged() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc: func(event.CreateEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldC, ok1 := e.ObjectOld.(*gitopsv1alpha1.Cluster)
			newC, ok2 := e.ObjectNew.(*gitopsv1alpha1.Cluster)
			return ok1 && ok2 && oldC.Status.Connected != newC.Status.Connected
		},
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// applicationsOfCluster maps a Cluster to the applications that deploy to it.
func (r *ApplicationReconciler) applicationsOfCluster(ctx context.Context, obj client.Object) []reconcile.Request {
	// The applications of every project, not only those of the namespace of the cluster.
	var apps gitopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps); err != nil {
		return nil
	}
	var out []reconcile.Request
	for i := range apps.Items {
		if apps.Items[i].Spec.Destination.Cluster == obj.GetName() {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&apps.Items[i])})
		}
	}
	return out
}

// ---- cluster access ----

func resourceFor(target *TargetCluster, ref gitopsv1alpha1.ResourceRef) (dynamic.ResourceInterface, error) {
	mapping, err := target.Mapper.RESTMapping(schema.GroupKind{Group: ref.Group, Kind: ref.Kind}, ref.Version)
	if err != nil {
		return nil, err
	}
	res := target.Dynamic.Resource(mapping.Resource)
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		return res.Namespace(ref.Namespace), nil
	}
	return res, nil
}

func getLive(ctx context.Context, target *TargetCluster, ref gitopsv1alpha1.ResourceRef) (*unstructured.Unstructured, error) {
	res, err := resourceFor(target, ref)
	if err != nil {
		if meta.IsNoMatchError(err) {
			return nil, nil // the kind does not exist yet, so neither does the object
		}
		return nil, err
	}
	obj, err := res.Get(ctx, ref.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return obj, err
}

func deleteLive(ctx context.Context, target *TargetCluster, ref gitopsv1alpha1.ResourceRef) error {
	res, err := resourceFor(target, ref)
	if err != nil {
		if meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}
	err = res.Delete(ctx, ref.Name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// apply writes an object with server-side apply. A kind that is not registered
// yet, such as a custom resource whose CRD was applied a moment ago, is retried for a while.
func apply(ctx context.Context, target *TargetCluster, obj *unstructured.Unstructured) error {
	gvk := obj.GroupVersionKind()
	ref := gitopsv1alpha1.ResourceRef{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind, Namespace: obj.GetNamespace(), Name: obj.GetName()}

	var res dynamic.ResourceInterface
	var err error
	for range 20 {
		res, err = resourceFor(target, ref)
		if err == nil || !meta.IsNoMatchError(err) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if err != nil {
		return err
	}
	_, err = res.Apply(ctx, obj.GetName(), obj, metav1.ApplyOptions{FieldManager: fieldManager, Force: true})
	return err
}

// ---- project rules ----

func matches(allowed []string, value string) bool {
	return slices.Contains(allowed, "*") || slices.Contains(allowed, value)
}

// RepositoryAllowed says whether the project lets its applications and pipelines use the repository.
func RepositoryAllowed(p *gitopsv1alpha1.Project, repository string) bool {
	return matches(p.Spec.SourceRepositories, repository)
}

// DestinationAllowed says whether the project lets its applications deploy to the cluster and namespace.
// An empty namespace asks about the cluster as a whole.
func DestinationAllowed(p *gitopsv1alpha1.Project, cluster, namespace string) bool {
	if namespace == "" {
		for _, d := range p.Spec.Destinations {
			if d.Cluster == "*" || d.Cluster == cluster {
				return true
			}
		}
		return false
	}
	return destinationAllowed(p, cluster, namespace)
}

func checkProjectSource(p *gitopsv1alpha1.Project, spec gitopsv1alpha1.ApplicationSpec) error {
	if spec.Source.Builtin == "" && !matches(p.Spec.SourceRepositories, spec.Source.Repository) {
		return fmt.Errorf("project %q does not allow repository %q", p.Name, spec.Source.Repository)
	}
	for _, d := range p.Spec.Destinations {
		if d.Cluster == "*" || d.Cluster == spec.Destination.Cluster {
			return nil
		}
	}
	return fmt.Errorf("project %q does not allow cluster %q", p.Name, spec.Destination.Cluster)
}

// CheckProject says whether the project lets an application use its repository, cluster and namespace.
// The controller refuses the others when it reconciles; the API asks first, so the person sees why.
func CheckProject(p *gitopsv1alpha1.Project, spec gitopsv1alpha1.ApplicationSpec) error {
	if err := checkProjectSource(p, spec); err != nil {
		return err
	}
	if !destinationAllowed(p, spec.Destination.Cluster, spec.Destination.Namespace) {
		return fmt.Errorf("project %q does not allow namespace %q in cluster %q", p.Name, spec.Destination.Namespace, spec.Destination.Cluster)
	}
	return nil
}

func destinationAllowed(p *gitopsv1alpha1.Project, cluster, namespace string) bool {
	for _, d := range p.Spec.Destinations {
		ns := d.Namespace
		if ns == "" {
			ns = "*"
		}
		if (d.Cluster == "*" || d.Cluster == cluster) && (ns == "*" || ns == namespace) {
			return true
		}
	}
	return false
}

func clusterResourceAllowed(p *gitopsv1alpha1.Project, cluster string, obj *unstructured.Unstructured) bool {
	if matches(p.Spec.ClusterResources, obj.GetKind()) {
		return true
	}
	return obj.GetKind() == "Namespace" && destinationAllowed(p, cluster, obj.GetName())
}

// ---- helpers ----

func describe(ref gitopsv1alpha1.ResourceRef) string {
	if ref.Namespace == "" {
		return ref.Kind + "/" + ref.Name
	}
	return ref.Kind + "/" + ref.Namespace + "/" + ref.Name
}
