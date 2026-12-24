package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/imageupdate"
)

const templatesKey = "templates.revision"

// templatesDue says whether the repository of the templates has to be read now: after an edit of the pipeline, a
// push told by a webhook, or the time between checks.
func templatesDue(run *pipelineRun) bool {
	last := run.p.Status.Templates
	if last == nil || last.CheckedAt == nil {
		return true
	}
	ready := meta.FindStatusCondition(run.p.Status.Conditions, ConditionReady)
	if ready == nil || ready.ObservedGeneration != run.p.Generation {
		return true
	}
	if told, err := time.Parse(time.RFC3339Nano, run.p.Annotations[AnnotationRefresh]); err == nil && told.After(last.CheckedAt.Time) {
		return true
	}
	interval := defaultImageInterval
	if d := run.p.Spec.ImageCheckInterval; d != nil && d.Duration > 0 {
		interval = max(d.Duration, minImageInterval)
	}
	return run.now.Sub(last.CheckedAt.Time) >= interval
}

// updateTemplates writes to the first stage the newest commit that changed the folder of templates, from where it
// goes through the pipeline with the image.
func (r *PipelineReconciler) updateTemplates(run *pipelineRun) {
	if run.p.Spec.Templates == nil {
		run.p.Status.Templates = nil
		return
	}
	if !templatesDue(run) {
		return
	}
	st := &gitopsv1alpha1.TemplatesStatus{}
	if last := run.p.Status.Templates; last != nil {
		st = last.DeepCopy()
	}
	st.CheckedAt, st.Message = &metav1.Time{Time: run.now}, ""
	if err := r.followTemplates(run, st); err != nil {
		st.Message = err.Error()
		logf.FromContext(run.ctx).Info("Could not follow templates", "pipeline", run.p.Name, "error", err.Error())
	}
	run.p.Status.Templates = st
}

func (r *PipelineReconciler) followTemplates(run *pipelineRun, st *gitopsv1alpha1.TemplatesStatus) error {
	watch := *run.p.Spec.Templates
	var project gitopsv1alpha1.Project
	if err := r.Get(run.ctx, types.NamespacedName{Namespace: HubNamespace, Name: run.p.Spec.Project}, &project); err != nil {
		return fmt.Errorf("reading project %q: %w", run.p.Spec.Project, err)
	}
	if !RepositoryAllowed(&project, watch.Repository) {
		return fmt.Errorf("the project %q does not allow the repository %q", project.Name, watch.Repository)
	}
	var repo gitopsv1alpha1.Repository
	if err := r.Get(run.ctx, types.NamespacedName{Namespace: HubNamespace, Name: watch.Repository}, &repo); err != nil {
		return fmt.Errorf("reading the repository %q: %w", watch.Repository, err)
	}
	if configrepo.Is(&repo) {
		return errors.New("the templates cannot come from the configuration repository")
	}
	auth, err := LoadGitAuth(run.ctx, r.Client, &repo)
	if err != nil {
		return err
	}
	branch := watch.Branch
	if branch == "" {
		branch = "HEAD"
	}

	if len(run.p.Spec.Stages) == 0 {
		return errors.New("the pipeline has no stage")
	}
	file := strings.TrimPrefix(filepath.Clean("/"+run.p.Spec.Stages[0].Path), "/")
	config, _, err := run.co.get()
	if err != nil {
		return fmt.Errorf("reading %s: %w", run.branch, err)
	}
	_, data, _, err := readInside(config, file)
	if err != nil {
		return err
	}
	current, err := imageupdate.Value(data, templatesKey)
	if err != nil {
		return fmt.Errorf("%s in %s: %w", templatesKey, file, err)
	}

	tmp, err := os.MkdirTemp("", "proacd-templates-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	ctx, cancel := context.WithTimeout(run.ctx, fetchTimeout)
	defer cancel()
	opts := git.Options{URL: repo.Spec.URL, Auth: auth, InsecureSkipTLSVerify: repo.Spec.InsecureSkipTLSVerify}
	read := func(revision, name string) (sha, hash string, err error) {
		dest := filepath.Join(tmp, name)
		if sha, err = run.gp.Fetch(ctx, opts, revision, dest); err != nil {
			return "", "", err
		}
		hash, err = folderHash(filepath.Join(dest, filepath.Clean("/"+watch.Path)))
		if err != nil {
			return "", "", fmt.Errorf("the folder %s at %s: %w", watch.Path, short(sha), err)
		}
		return sha, hash, nil
	}

	tip, hash, err := read(branch, "tip")
	if err != nil {
		return err
	}
	switch {
	case current == tip:
		st.Revision, st.Hash = tip, hash
		return nil
	case st.Hash == hash:
		// The folder did not change. A version chosen by a person stays.
		return nil
	case st.Hash == "":
		if _, before, err := read(current, "current"); err == nil && before == hash {
			st.Revision, st.Hash = current, hash
			return nil
		}
	}
	switch {
	case run.p.Spec.Paused:
		return errors.New("the pipeline is paused: the new templates are not written")
	case run.p.Spec.Strategy == strategyPullRequest:
		return errors.New("following templates is not supported yet with the PullRequest strategy")
	}

	message := fmt.Sprintf("Update templates to %s in %s\n\nPipeline: %s", short(tip), run.p.Spec.Stages[0].Name, run.p.Name)
	_, err = run.gp.CommitAndPush(run.ctx, run.gitOpts, git.CommitOptions{BaseBranch: run.branch, PushBranch: run.branch, Message: message},
		func(workdir string) error {
			full, data, mode, err := readInside(workdir, file)
			if err != nil {
				return err
			}
			out, err := imageupdate.SetValue(data, templatesKey, tip)
			if err != nil {
				return fmt.Errorf("%s in %s: %w", templatesKey, file, err)
			}
			return os.WriteFile(full, out, mode)
		})
	if err != nil {
		return fmt.Errorf("writing to Git: %w", err)
	}
	st.Revision, st.Hash = tip, hash
	logf.FromContext(run.ctx).Info("Updated templates", "pipeline", run.p.Name, "revision", short(tip))
	return nil
}

// folderHash identifies the names and the content of the files of a folder.
func folderHash(dir string) (string, error) {
	sum := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Unwrap(err)
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(sum, "%s\x00%d\x00", filepath.ToSlash(rel), len(data))
		_, _ = sum.Write(data)
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)[:16]), nil
}
