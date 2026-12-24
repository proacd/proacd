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
	"path"
	"path/filepath"
	"strings"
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
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/engine"
	"github.com/proacd/proacd/internal/forge"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/imageupdate"
	"github.com/proacd/proacd/internal/promotion"
)

// Stage phases reported in Pipeline status.
const (
	PhaseIdle            = "Idle"
	PhaseWaitingApproval = "WaitingApproval"
	PhaseScheduled       = "Scheduled"
	PhasePromoting       = "Promoting"
	PhaseHealthy         = "Healthy"
	PhaseFailed          = "Failed"
)

// ApprovalAnnotationPrefix starts the annotation that approves a promotion into a stage.
// The full key is approve.gitops.proacd.io/<stage> and the value is the proposal shown in the stage status.
const ApprovalAnnotationPrefix = "approve.gitops.proacd.io/"

// PromoteNowAnnotationPrefix starts the annotation that skips the promoteAfter wait of a stage. Its value is the
// proposal it is for, like an approval, and the API is the only one that sets it.
const PromoteNowAnnotationPrefix = "promote.gitops.proacd.io/"

// ApproverAnnotationPrefix starts the annotation that records who approved a promotion
// into a stage. It is written by the API together with the approval and is only informative.
const ApproverAnnotationPrefix = "approver.gitops.proacd.io/"

const pipelineResyncInterval = time.Minute

// GitPromoter is the Git access a Pipeline needs: read a branch and write a promotion.
type GitPromoter interface {
	SourceFetcher
	BranchExists(ctx context.Context, o git.Options, branch string) (bool, error)
	CommitAndPush(ctx context.Context, o git.Options, co git.CommitOptions, edit func(workdir string) error) (string, error)
}

// PipelineReconciler reconciles a Pipeline object
type PipelineReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// Git reads and writes the repository. Defaults to a real Git client.
	Git GitPromoter

	// Forge opens pull requests. Defaults to forge.NewClient.
	Forge func(forge.Options) (forge.Client, error)

	// Registry reads container registries, for image updates. Defaults to real registries.
	Registry imageupdate.Registry

	// Now tells the time. Defaults to time.Now; tests change it.
	Now func() time.Time
}

// +kubebuilder:rbac:groups=gitops.proacd.io,resources=pipelines,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=pipelines/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=pipelines/finalizers,verbs=update
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=environments;applications;repositories;projects,verbs=get;list;watch
// +kubebuilder:rbac:groups=gitops.proacd.io,resources=environments,verbs=create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch

// stageState summarizes the applications that deploy to one environment.
type stageState struct {
	apps     int
	allSync  bool
	health   string
	revision string
}

func (s stageState) ready(requireHealthy bool) bool {
	return s.apps > 0 && s.allSync && (s.health == engine.Healthy || !requireHealthy)
}

// phase is the phase of a stage when no promotion is under way.
func (s stageState) phase() string {
	switch {
	case s.apps == 0:
		return PhaseIdle
	case s.health == engine.Degraded:
		return PhaseFailed
	case s.ready(true):
		return PhaseHealthy
	}
	return PhasePromoting
}

func summarize(apps []gitopsv1alpha1.Application) stageState {
	s := stageState{apps: len(apps), allSync: true}
	healths := make([]string, 0, len(apps))
	for i, a := range apps {
		if a.Status.SyncStatus != syncSynced {
			s.allSync = false
		}
		switch h := a.Status.HealthStatus; h {
		case engine.Healthy, engine.Progressing, engine.Degraded, engine.Missing:
			healths = append(healths, h)
		default:
			healths = append(healths, engine.Progressing) // Unknown or not computed yet
		}
		switch rev := runningRevision(a); {
		case i == 0:
			s.revision = rev
		case s.revision != rev:
			s.revision = ""
		}
	}
	s.health = engine.Aggregate(healths)
	return s
}

// runningRevision is the commit whose content the application runs. A commit that changes nothing of an
// application leaves it Synced without a new sync, as happens when a repository holds more than one: what it
// runs is then what was last compared, not what was last synced.
func runningRevision(a gitopsv1alpha1.Application) string {
	if a.Status.SyncStatus == syncSynced && a.Status.SourceRevision != "" {
		return a.Status.SourceRevision
	}
	return a.Status.Revision
}

// pipelineApplications are the applications the stages are judged by. A pipeline of one service of the
// configuration repository looks only at that service; any other looks at everything in the environments.
func pipelineApplications(apps []gitopsv1alpha1.Application, repo *gitopsv1alpha1.Repository, stages []gitopsv1alpha1.Stage) []gitopsv1alpha1.Application {
	if !configrepo.Is(repo) || len(stages) == 0 {
		return apps
	}
	service := configrepo.AppOf(stages[0].Path)
	for _, s := range stages[1:] {
		if configrepo.AppOf(s.Path) != service {
			return apps
		}
	}
	if service == "" {
		return apps
	}
	var out []gitopsv1alpha1.Application
	for _, a := range apps {
		if a.Spec.Source.Repository == repo.Name && path.Clean(a.Spec.Source.Path) == service {
			out = append(out, a)
		}
	}
	return out
}

// checkout is a lazily cloned copy of the repository branch.
type checkout struct {
	fetch func() (dir, sha string, err error)
	dir   string
	sha   string
	err   error
	done  bool
}

func (c *checkout) get() (string, string, error) {
	if !c.done {
		c.dir, c.sha, c.err = c.fetch()
		c.done = true
	}
	return c.dir, c.sha, c.err
}

// Reconcile promotes changes from each stage to the next one when the previous
// stage is healthy and, if required, the change has been approved.
func (r *PipelineReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var p gitopsv1alpha1.Pipeline
	if err := r.Get(ctx, req.NamespacedName, &p); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !p.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	var consumed []string
	stages, rerr := r.reconcilePipeline(ctx, &p, &consumed)

	cond := metav1.Condition{Type: ConditionReady, ObservedGeneration: p.Generation}
	switch {
	case rerr != nil:
		cond.Status = metav1.ConditionFalse
		cond.Reason = rerr.Reason
		cond.Message = rerr.Error()
		log.Info("Pipeline reconcile failed", "pipeline", req.NamespacedName, "reason", rerr.Reason, "error", rerr.Error())
	default:
		p.Status.Stages = stages
		cond.Status = metav1.ConditionTrue
		cond.Reason = reasonReconciled
		cond.Message = "All stages evaluated"
		for _, s := range stages {
			if s.Phase == PhaseFailed {
				cond.Status = metav1.ConditionFalse
				cond.Reason = "StageFailed"
				cond.Message = fmt.Sprintf("Stage %q failed: %s", s.Name, s.Message)
				break
			}
		}
	}
	meta.SetStatusCondition(&p.Status.Conditions, cond)

	if err := r.Status().Update(ctx, &p); err != nil {
		return ctrl.Result{}, err
	}

	// Approvals are consumed only after the status is saved, so a failed update retries the promotion.
	if len(consumed) > 0 {
		orig := p.DeepCopy()
		for _, k := range consumed {
			delete(p.Annotations, k)
		}
		if err := r.Patch(ctx, &p, client.MergeFrom(orig)); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: pipelineResyncInterval}, nil
}

const (
	forgeTimeout        = time.Minute
	strategyPullRequest = "PullRequest"
	layoutFile          = "File"
)

// pipelineRun holds what one reconciliation of a pipeline needs.
type pipelineRun struct {
	ctx      context.Context
	p        *gitopsv1alpha1.Pipeline
	gp       GitPromoter
	gitOpts  git.Options
	branch   string
	envs     []gitopsv1alpha1.Environment
	states   []stageState
	co       *checkout
	consumed *[]string

	repo     gitopsv1alpha1.Repository
	newForge func(forge.Options) (forge.Client, error)
	// forgeToken is the token of the pipeline for the Git host; empty means the credentials of the repository.
	forgeToken string

	now time.Time
	old map[string]gitopsv1alpha1.StageStatus // what the last reconciliation saw, by stage name
}

func (r *PipelineReconciler) clock() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *PipelineReconciler) reconcilePipeline(ctx context.Context, p *gitopsv1alpha1.Pipeline, consumed *[]string) ([]gitopsv1alpha1.StageStatus, *reasonError) {
	spec := p.Spec

	if spec.Layout != layoutFile {
		if err := promotion.ValidatePatterns(spec.Files); err != nil {
			return nil, fail("InvalidSpec", "%v", err)
		}
	}

	if want := ProjectNamespace(spec.Project); p.Namespace != want {
		return nil, fail("WrongNamespace", "a pipeline of project %q must live in the namespace %q, not in %q", spec.Project, want, p.Namespace)
	}

	var repo gitopsv1alpha1.Repository
	if err := r.Get(ctx, types.NamespacedName{Namespace: HubNamespace, Name: spec.Repository}, &repo); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fail("RepositoryNotFound", "repository %q not found", spec.Repository)
		}
		return nil, fail("RepositoryError", "reading repository: %v", err)
	}
	if rerr := usableByPipeline(&repo, spec); rerr != nil {
		return nil, rerr
	}
	auth, err := LoadGitAuth(ctx, r.Client, &repo)
	if err != nil {
		return nil, fail("RepositoryError", "%v", err)
	}

	forgeToken := ""
	if ref := spec.PullRequest; ref != nil && ref.SecretRef != nil && spec.Strategy == strategyPullRequest {
		var secret corev1.Secret
		if err := r.Get(ctx, types.NamespacedName{Namespace: p.Namespace, Name: ref.SecretRef.Name}, &secret); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, fail("PullRequestTokenNotFound", "the Secret %q with the token for pull requests was not found", ref.SecretRef.Name)
			}
			return nil, fail("PullRequestTokenError", "reading the Secret %q: %v", ref.SecretRef.Name, err)
		}
		key := ref.SecretRef.Key
		if key == "" {
			key = defaultTokenKey
		}
		if forgeToken = strings.TrimSpace(string(secret.Data[key])); forgeToken == "" {
			return nil, fail("PullRequestTokenEmpty", "the Secret %q has no %q for pull requests", ref.SecretRef.Name, key)
		}
	}

	envs := make([]gitopsv1alpha1.Environment, len(spec.Stages))
	for i, st := range spec.Stages {
		if err := r.Get(ctx, types.NamespacedName{Namespace: p.Namespace, Name: st.Environment}, &envs[i]); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, fail("EnvironmentNotFound", "environment %q of stage %q not found", st.Environment, st.Name)
			}
			return nil, fail("EnvironmentError", "reading environment %q: %v", st.Environment, err)
		}
	}

	var apps gitopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(p.Namespace)); err != nil {
		return nil, fail("ApplicationsError", "listing applications: %v", err)
	}
	watched := pipelineApplications(apps.Items, &repo, spec.Stages)
	states := make([]stageState, len(spec.Stages))
	for i := range spec.Stages {
		states[i] = summarize(applicationsFor(watched, envs[i]))
	}

	run := &pipelineRun{
		ctx: ctx, p: p, gp: r.Git, envs: envs, states: states, consumed: consumed,
		gitOpts: git.Options{URL: repo.Spec.URL, Auth: auth, InsecureSkipTLSVerify: repo.Spec.InsecureSkipTLSVerify},
		branch:  spec.Branch,
		repo:    repo, newForge: r.Forge,
		forgeToken: forgeToken,
		now:        r.clock(), old: map[string]gitopsv1alpha1.StageStatus{},
	}
	for _, s := range p.Status.Stages {
		run.old[s.Name] = s
	}
	if run.newForge == nil {
		run.newForge = forge.NewClient
	}
	if run.gp == nil {
		run.gp = &git.Client{}
	}
	if run.branch == "" {
		run.branch = "main"
	}

	var tmp string
	defer func() {
		if tmp != "" {
			_ = os.RemoveAll(tmp)
		}
	}()
	run.co = &checkout{fetch: func() (string, string, error) {
		dir, err := os.MkdirTemp("", "proacd-pipeline-")
		if err != nil {
			return "", "", err
		}
		tmp = dir
		fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
		defer cancel()
		src := filepath.Join(dir, "src")
		sha, err := run.gp.Fetch(fetchCtx, run.gitOpts, run.branch, src)
		return src, sha, err
	}}

	r.updateImages(run)

	statuses := make([]gitopsv1alpha1.StageStatus, len(spec.Stages))
	for i, stage := range spec.Stages {
		st := &statuses[i]
		st.Name = stage.Name
		st.Revision = states[i].revision
		st.Phase = states[i].phase()
		if states[i].apps == 0 {
			st.Message = "No application deploys to this environment"
		}
		if i > 0 {
			run.promote(i, st)
		}
	}
	return statuses, nil
}

// promote decides what happens to stage i and records it in st: it waits, asks
// for approval, or writes the change of the previous stage to Git.
func (run *pipelineRun) promote(i int, st *gitopsv1alpha1.StageStatus) {
	stage, prev := run.p.Spec.Stages[i], run.p.Spec.Stages[i-1]
	if !run.states[i-1].ready(prev.RequireHealthy) {
		st.Message = fmt.Sprintf("Waiting for stage %q to be healthy", prev.Name)
		return
	}
	if prev.Path == "" || stage.Path == "" {
		st.Phase, st.Message = PhaseFailed, "Stages need a path to take part in a promotion"
		return
	}

	dir, sha, err := run.co.get()
	if err != nil {
		st.Phase, st.Message = PhaseFailed, fmt.Sprintf("Reading %s: %v", run.branch, err)
		return
	}
	if run.states[i-1].revision != sha {
		st.Message = fmt.Sprintf("Waiting for stage %q to deploy %s", prev.Name, short(sha))
		return
	}

	plan, err := run.compute(dir, i)
	if err != nil {
		st.Phase, st.Message = PhaseFailed, fmt.Sprintf("Comparing %q with %q: %v", prev.Name, stage.Name, err)
		return
	}
	if plan.Empty() {
		st.Message = fmt.Sprintf("Up to date with stage %q", prev.Name)
		return
	}
	st.Proposal = plan.ID

	files := strings.Join(plan.Paths(), ", ")
	pushBranch := run.branch
	if run.p.Spec.Strategy == strategyPullRequest {
		// The branch is named after the change. If it exists, this exact change was approved
		// and pushed already, so it is followed instead of being asked about again.
		pushBranch = fmt.Sprintf("proacd/%s/%s-%s", run.p.Name, stage.Name, plan.ID)
		exists, err := run.gp.BranchExists(run.ctx, run.gitOpts, pushBranch)
		if err != nil {
			st.Phase, st.Message = PhaseFailed, fmt.Sprintf("Checking branch %s: %v", pushBranch, err)
			return
		}
		if exists {
			run.followPullRequest(st, prev.Name, stage.Name, pushBranch, plan, files)
			return
		}
	}

	if run.p.Spec.Paused {
		st.Message = fmt.Sprintf("Promotions are paused: %d file(s) wait to go from stage %q", len(plan.Changes), prev.Name)
		return
	}
	skipKey := PromoteNowAnnotationPrefix + stage.Name
	skipped := run.p.Annotations[skipKey] == plan.ID
	if !skipped && !run.soaked(i, st, plan.ID) {
		return
	}

	key := ApprovalAnnotationPrefix + stage.Name
	needsApproval := stage.Approval != nil && stage.Approval.Required
	if needsApproval && run.p.Annotations[key] != plan.ID {
		st.Phase = PhaseWaitingApproval
		st.Message = fmt.Sprintf("%d file(s) differ from stage %q (%s). Approve it with: proa pipeline approve %s %s (proposal %s)",
			len(plan.Changes), prev.Name, files, run.p.Name, stage.Name, plan.ID)
		return
	}

	commit, err := run.gp.CommitAndPush(run.ctx, run.gitOpts, gitCommit(run.p, prev.Name, stage.Name, plan, run.branch, pushBranch, run.p.Annotations[ApproverAnnotationPrefix+stage.Name]),
		func(workdir string) error {
			_, err := run.apply(workdir, i, plan.ID)
			return err
		})
	switch {
	case errors.Is(err, promotion.ErrStale):
		st.Phase, st.Message = PhasePromoting, "The source environment changed while promoting; it will be planned again"
	case err != nil:
		st.Phase, st.Message = PhaseFailed, fmt.Sprintf("Promoting from %q: %v", prev.Name, err)
	case commit == "":
		st.Message = fmt.Sprintf("Up to date with stage %q", prev.Name)
	default:
		st.Phase = PhasePromoting
		st.Message = fmt.Sprintf("Promoted %s from stage %q in commit %s", files, prev.Name, short(commit))
		if pushBranch != run.branch {
			run.followPullRequest(st, prev.Name, stage.Name, pushBranch, plan, files)
		}
		if needsApproval {
			*run.consumed = append(*run.consumed, key, ApproverAnnotationPrefix+stage.Name)
		}
		if skipped {
			*run.consumed = append(*run.consumed, skipKey)
		}
	}
}

// soaked tells whether the change pending for stage i has waited its promoteAfter time, and records the wait in st.
// The wait began when this exact change (the proposal) was first seen with the previous stage healthy; a stage
// that is not ready never gets here, so it starts again whenever the previous stage stops being healthy.
func (run *pipelineRun) soaked(i int, st *gitopsv1alpha1.StageStatus, proposal string) bool {
	stage, prev := run.p.Spec.Stages[i], run.p.Spec.Stages[i-1]
	if stage.PromoteAfter == nil || stage.PromoteAfter.Duration <= 0 {
		return true
	}
	since := run.now
	if old, ok := run.old[stage.Name]; ok && old.WaitingSince != nil && old.Proposal == proposal {
		since = old.WaitingSince.Time
	}
	due := since.Add(stage.PromoteAfter.Duration)
	st.WaitingSince, st.PromoteAt = &metav1.Time{Time: since}, &metav1.Time{Time: due}
	if run.now.Before(due) {
		st.Phase = PhaseScheduled
		st.Message = fmt.Sprintf("Promotes the change from stage %q at %s, after %s of being healthy there (proposal %s)",
			prev.Name, due.UTC().Format(time.RFC3339), stage.PromoteAfter.Duration, proposal)
		return false
	}
	return true
}

func gitCommit(p *gitopsv1alpha1.Pipeline, from, to string, plan promotion.Plan, base, push, approver string) git.CommitOptions {
	msg := fmt.Sprintf("Promote %s from %s to %s\n\nPipeline: %s\nProposal: %s\nFiles: %s",
		p.Name, from, to, p.Name, plan.ID, strings.Join(plan.Paths(), ", "))
	if approver != "" {
		msg += "\nApproved-by: " + approver
	}
	return git.CommitOptions{BaseBranch: base, PushBranch: push, Message: msg}
}

// usableByPipeline says whether the pipeline may write to the repository. In the configuration repository it
// keeps to the folder of its project.
func usableByPipeline(repo *gitopsv1alpha1.Repository, spec gitopsv1alpha1.PipelineSpec) *reasonError {
	if repo.Spec.Type != "" && repo.Spec.Type != repoTypeGit {
		return fail("UnsupportedRepository", "repository type %q is not supported yet", repo.Spec.Type)
	}
	for _, s := range spec.Stages {
		if err := configrepo.CheckPath(repo, spec.Project, s.Path); err != nil {
			return fail("ProjectDenied", "stage %q: %v", s.Name, err)
		}
	}
	return nil
}

// stagePath is where a stage keeps what is promoted, inside a checkout. The leading slash makes ".." harmless:
// the path can never leave the checkout.
func stagePath(root string, s gitopsv1alpha1.Stage) string {
	return filepath.Join(root, filepath.Clean("/"+s.Path))
}

// compute plans what moves from stage i-1 to stage i: the files of its folder, or the whole file, by layout.
func (run *pipelineRun) compute(root string, i int) (promotion.Plan, error) {
	stages := run.p.Spec.Stages
	if run.p.Spec.Layout == layoutFile {
		return promotion.ComputeFile(stagePath(root, stages[i-1]), stagePath(root, stages[i]), path.Clean(stages[i].Path))
	}
	return promotion.Compute(stagePath(root, stages[i-1]), stagePath(root, stages[i]), run.p.Spec.Files)
}

// apply writes what compute planned.
func (run *pipelineRun) apply(root string, i int, id string) (promotion.Plan, error) {
	stages := run.p.Spec.Stages
	if run.p.Spec.Layout == layoutFile {
		return promotion.ApplyFile(stagePath(root, stages[i-1]), stagePath(root, stages[i]), path.Clean(stages[i].Path), id)
	}
	return promotion.Apply(stagePath(root, stages[i-1]), stagePath(root, stages[i]), run.p.Spec.Files, id)
}

// applicationsFor returns the applications that deploy to an environment.
func applicationsFor(apps []gitopsv1alpha1.Application, env gitopsv1alpha1.Environment) []gitopsv1alpha1.Application {
	var out []gitopsv1alpha1.Application
	for _, a := range apps {
		if a.Spec.Project == env.Spec.Project &&
			a.Spec.Destination.Cluster == env.Spec.Cluster &&
			a.Spec.Destination.Namespace == env.Spec.Namespace {
			out = append(out, a)
		}
	}
	return out
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// pipelinesForApplication wakes the pipelines of the same project when an application changes.
func (r *PipelineReconciler) pipelinesForApplication(ctx context.Context, obj client.Object) []reconcile.Request {
	app, ok := obj.(*gitopsv1alpha1.Application)
	if !ok {
		return nil
	}
	var list gitopsv1alpha1.PipelineList
	if err := r.List(ctx, &list, client.InNamespace(app.Namespace)); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for _, p := range list.Items {
		if p.Spec.Project == app.Spec.Project {
			reqs = append(reqs, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: p.Namespace, Name: p.Name}})
		}
	}
	return reqs
}

// SetupWithManager sets up the controller with the Manager.
func (r *PipelineReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		// Status updates must not wake the controller; spec and annotation (approval) changes must.
		For(&gitopsv1alpha1.Pipeline{}, builder.WithPredicates(
			predicate.Or(predicate.GenerationChangedPredicate{}, predicate.AnnotationChangedPredicate{}))).
		Watches(&gitopsv1alpha1.Application{}, handler.EnqueueRequestsFromMapFunc(r.pipelinesForApplication)).
		Named("pipeline").
		Complete(r)
}

// followPullRequest makes sure a pull request exists for the promotion branch
// and reports where it stands. The branch is already pushed.
func (run *pipelineRun) followPullRequest(st *gitopsv1alpha1.StageStatus, from, to, branch string, plan promotion.Plan, files string) {
	st.Phase, st.Branch = PhasePromoting, branch
	manual := fmt.Sprintf("Pushed %s to branch %s; open a pull request into %s", files, branch, run.branch)

	token := run.forgeToken
	if a := run.gitOpts.Auth; token == "" && a != nil {
		if token = a.Token; token == "" {
			token = a.Password
		}
	}
	fc, err := run.newForge(forge.Options{
		RepoURL: run.repo.Spec.URL, Provider: run.repo.Spec.Provider, APIURL: run.repo.Spec.APIURL,
		Token: token, InsecureSkipTLSVerify: run.repo.Spec.InsecureSkipTLSVerify,
	})
	if errors.Is(err, forge.ErrNoProvider) {
		st.Message = manual + " (set provider on the Repository to open it automatically)"
		return
	}
	if err != nil {
		st.Phase, st.Message = PhaseFailed, fmt.Sprintf("%s; cannot open it automatically: %v", manual, err)
		return
	}

	ctx, cancel := context.WithTimeout(run.ctx, forgeTimeout)
	defer cancel()
	pr, err := fc.Find(ctx, branch)
	if err == nil && pr == nil {
		pr, err = fc.Create(ctx, forge.New{
			Title: fmt.Sprintf("Promote %s from %s to %s", run.p.Name, from, to),
			Head:  branch, Base: run.branch,
			Description: pullRequestBody(run.p, from, to, plan, files, run.p.Annotations[ApproverAnnotationPrefix+to]),
		})
	}
	if err != nil {
		st.Phase, st.Message = PhaseFailed, fmt.Sprintf("%s; cannot open it automatically: %v", manual, err)
		return
	}

	st.PullRequest = pr.URL
	switch pr.State {
	case forge.StateClosed:
		st.Phase = PhaseFailed
		st.Message = fmt.Sprintf("%s was closed without merging. Delete the branch %s to propose the change again", pr.URL, branch)
	default:
		st.Message = fmt.Sprintf("%s is waiting to be merged into %s", pr.URL, run.branch)
	}
}

func pullRequestBody(p *gitopsv1alpha1.Pipeline, from, to string, plan promotion.Plan, files, approver string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Promotion proposed by ProaCD.\n\n- Pipeline: `%s`\n- From: `%s`\n- To: `%s`\n- Files: %s\n- Proposal: `%s`\n",
		p.Name, from, to, files, plan.ID)
	if approver != "" {
		fmt.Fprintf(&b, "- Approved by: %s\n", approver)
	}
	b.WriteString("\nMerge this request to promote the change. Closing it without merging stops this promotion.\n")
	return b.String()
}
