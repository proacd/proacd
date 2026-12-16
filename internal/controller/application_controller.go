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
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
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

	fieldManager = "proacd"

	appResyncInterval = 3 * time.Minute
	appRetryInterval  = time.Minute
	// appSettlingInterval is how often an application that is still rolling out is checked.
	appSettlingInterval = 15 * time.Second
	fetchTimeout        = 2 * time.Minute
	maxReasons          = 5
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
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=projects;repositories,verbs=get;list;watch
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

// Reconcile compares Git with the cluster and, when the sync policy asks for it, applies the difference.
func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var app gitopsv1alpha1.Application
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !app.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	// A sync request is consumed first, so the later status update cannot be
	// overwritten by the patch response.
	manual := false
	if _, ok := app.Annotations[AnnotationSync]; ok {
		manual = true
		orig := app.DeepCopy()
		delete(app.Annotations, AnnotationSync)
		if err := r.Patch(ctx, &app, client.MergeFrom(orig)); err != nil {
			return ctrl.Result{}, err
		}
	}

	next := appResyncInterval
	cond := metav1.Condition{Type: ConditionReady, ObservedGeneration: app.Generation}
	if rerr := r.reconcileApp(ctx, &app, manual); rerr != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = rerr.Reason
		cond.Message = rerr.Error()
		next = appRetryInterval
		if app.Status.SyncStatus == "" {
			app.Status.SyncStatus = "Unknown"
		}
		if app.Status.HealthStatus == "" {
			app.Status.HealthStatus = "Unknown"
		}
		log.Info("Application reconcile failed", "application", req.NamespacedName, "reason", rerr.Reason, "error", rerr.Error())
	} else {
		cond.Status = metav1.ConditionTrue
		cond.Reason = "Reconciled"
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

// item is one rendered object ready to be compared and applied.
type item struct {
	obj        *unstructured.Unstructured
	ref        gitopsv1alpha1.ResourceRef
	namespaced bool
}

func (r *ApplicationReconciler) reconcileApp(ctx context.Context, app *gitopsv1alpha1.Application, manual bool) *reasonError {
	spec := app.Spec

	// 1. Project rules.
	var project gitopsv1alpha1.Project
	if err := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: spec.Project}, &project); err != nil {
		if apierrors.IsNotFound(err) {
			return fail("ProjectNotFound", "project %q not found", spec.Project)
		}
		return fail("ProjectError", "reading project: %v", err)
	}
	if err := checkProjectSource(&project, spec); err != nil {
		return fail("ProjectDenied", "%v", err)
	}

	// 2. Repository and credentials.
	var repo gitopsv1alpha1.Repository
	if err := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: spec.Source.Repository}, &repo); err != nil {
		if apierrors.IsNotFound(err) {
			return fail("RepositoryNotFound", "repository %q not found", spec.Source.Repository)
		}
		return fail("RepositoryError", "reading repository: %v", err)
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
	target, err := r.Clusters.Resolve(ctx, app.Namespace, spec.Destination.Cluster)
	if err != nil {
		return fail("ClusterUnavailable", "%v", err)
	}

	// 4. Fetch and render.
	revision, objs, rerr := r.fetchAndRender(ctx, spec, repo, auth)
	if rerr != nil {
		return rerr
	}
	app.Status.SourceRevision = revision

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
	if r.shouldSync(app, ev, revision, manual) {
		if rerr := r.sync(ctx, target, app, items, ev, revision); rerr != nil {
			return rerr
		}
		ev, err = evaluate(ctx, target, app, items)
		if err != nil {
			return fail("CompareFailed", "%v", err)
		}
	}

	// 8. Report.
	r.report(app, items, ev)
	return nil
}

func (r *ApplicationReconciler) fetchAndRender(ctx context.Context, spec gitopsv1alpha1.ApplicationSpec, repo gitopsv1alpha1.Repository, auth *git.Auth) (string, []*unstructured.Unstructured, *reasonError) {
	fetcher := r.Fetcher
	if fetcher == nil {
		fetcher = &git.Client{}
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
	opts := render.Options{Type: spec.Source.Type, Namespace: spec.Destination.Namespace}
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
	if ev.inSync() {
		return false
	}
	if manual {
		return true
	}
	auto := app.Spec.SyncPolicy
	if auto == nil || auto.Automated == nil {
		return false
	}
	// A new revision is always synced. Without a new revision only drift
	// is left, and that is reverted only when selfHeal is on.
	return revision != app.Status.Revision || auto.Automated.SelfHeal
}

func (r *ApplicationReconciler) sync(ctx context.Context, target *TargetCluster, app *gitopsv1alpha1.Application, items []item, ev *evaluation, revision string) *reasonError {
	objs := make([]*unstructured.Unstructured, len(items))
	for i, it := range items {
		objs[i] = it.obj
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
	return nil
}

func (r *ApplicationReconciler) report(app *gitopsv1alpha1.Application, items []item, ev *evaluation) {
	if ev.inSync() {
		app.Status.SyncStatus = "Synced"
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
		Named("application").
		Complete(r)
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

func checkProjectSource(p *gitopsv1alpha1.Project, spec gitopsv1alpha1.ApplicationSpec) error {
	if !matches(p.Spec.SourceRepositories, spec.Source.Repository) {
		return fmt.Errorf("project %q does not allow repository %q", p.Name, spec.Source.Repository)
	}
	for _, d := range p.Spec.Destinations {
		if d.Cluster == "*" || d.Cluster == spec.Destination.Cluster {
			return nil
		}
	}
	return fmt.Errorf("project %q does not allow cluster %q", p.Name, spec.Destination.Cluster)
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
