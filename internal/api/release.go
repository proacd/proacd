package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/types"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/imageupdate"
)

const releaseTimeout = 2 * time.Minute

var (
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// shortCommit is what a person types, or what an image tag looks like when it is named after its commit.
	shortCommit = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// Tagger creates and lists the tags of Git repositories.
type Tagger interface {
	CreateTag(ctx context.Context, o git.Options, name, commit, message, author string) error
	Tags(ctx context.Context, o git.Options) ([]string, error)
}

// ImageReader says which commit an image was built from.
type ImageReader interface {
	Revision(ctx context.Context, s imageupdate.Source, tag string) (string, error)
	Digest(ctx context.Context, s imageupdate.Source, tag string) (string, error)
}

// releasePlan is the tag an approval will create.
type releasePlan struct {
	Repository string `json:"repository"`
	// Tag is the name of the image tag being promoted: whoever approves may give another one.
	Tag string `json:"tag"`
	// Commit is empty when the image does not say which commit built it: whoever approves gives it.
	Commit string `json:"commit,omitempty"`
	// SuggestedCommit is the image tag, when it looks like a commit and the image does not say which one built it.
	SuggestedCommit string `json:"suggestedCommit,omitempty"`
	// Latest is the highest version the repository already has a tag of, so the next one is not typed from nothing.
	Latest string `json:"latest,omitempty"`
}

func (s *Server) planRelease(ctx context.Context, p *gitopsv1alpha1.Pipeline, stageName string) (*releasePlan, error) {
	for i, stage := range p.Spec.Stages {
		if stage.Name != stageName || stage.CreateTag == nil {
			continue
		}
		src, tag, err := controller.PromotedImage(ctx, s.Client, p, i, stage.CreateTag.Image)
		if err != nil {
			return nil, &fieldError{err.Error()}
		}
		var images ImageReader = imageupdate.Client{}
		if s.Images != nil {
			images = s.Images
		}
		commit, err := images.Revision(ctx, src, tag)
		if err != nil {
			return nil, &fieldError{"could not read the image " + src.Repository + ":" + tag + " in its registry: " + err.Error()}
		}
		plan := &releasePlan{Repository: stage.CreateTag.Repository, Tag: tag}
		switch {
		case commitPattern.MatchString(commit):
			plan.Commit = commit
		case announcedCommit(p, tag) != "":
			// What the CI said, when the image itself does not.
			plan.SuggestedCommit = announcedCommit(p, tag)
		case shortCommit.MatchString(tag):
			plan.SuggestedCommit = tag
		}
		return plan, nil
	}
	return nil, nil
}

// pipelineRelease shows the tag that approving a stage will create.
func (s *Server) pipelineRelease(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	var p gitopsv1alpha1.Pipeline
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &p); err != nil {
		notFoundOrFail(w, err)
		return
	}
	stage, ok := findStage(&p, r.PathValue("stage"))
	if !ok {
		writeError(w, http.StatusNotFound, "stage not found")
		return
	}
	project, err := s.getProject(r.Context(), p.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	// Reading the registry is for those who may approve.
	if !s.Authorizer.Allowed(id, project, auth.PermApprove, stage.Environment) {
		s.deny(w, id, "approve", p.Name+"/"+stage.Name)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), releaseTimeout)
	defer cancel()
	plan, err := s.planRelease(ctx, &p, stage.Name)
	if err != nil {
		s.rejected(w, err)
		return
	}
	if plan == nil {
		writeError(w, http.StatusNotFound, "this stage creates no tag")
		return
	}
	plan.Latest = s.latestTag(ctx, project, plan.Repository)
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) tagger() Tagger {
	if s.Tagger != nil {
		return s.Tagger
	}
	return &git.Client{}
}

// latestTag is the highest version tagged in a repository, or nothing. It only helps to choose the next name, so
// what goes wrong here does not stop an approval: creating the tag will say it.
func (s *Server) latestTag(ctx context.Context, project *gitopsv1alpha1.Project, name string) string {
	if project == nil || !controller.RepositoryAllowed(project, name) {
		return ""
	}
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: name}, &repo); err != nil {
		return ""
	}
	opts, err := s.gitOptions(ctx, &repo)
	if err != nil {
		return ""
	}
	tags, err := s.tagger().Tags(ctx, opts)
	if err != nil {
		logf.FromContext(ctx).Info("Could not list the tags of Repository", "repository", name, "error", err.Error())
		return ""
	}
	versions, err := imageupdate.NewSelector(imageupdate.Policy{Semver: ">=0.0.0"})
	if err != nil {
		return ""
	}
	latest, _ := versions.Newest(tags)
	return latest
}

// createRelease creates the tag of a stage that asks for one, before its approval is recorded. It returns the
// name of the tag, or empty when the stage creates none.
func (s *Server) createRelease(ctx context.Context, p *gitopsv1alpha1.Pipeline, project *gitopsv1alpha1.Project, stage, typedTag, typedCommit, approver string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()
	plan, err := s.planRelease(ctx, p, stage)
	if err != nil || plan == nil {
		return "", err
	}
	if name := strings.TrimSpace(typedTag); name != "" {
		plan.Tag = name
	}
	typedCommit = strings.ToLower(strings.TrimSpace(typedCommit))
	if typedCommit != "" && !shortCommit.MatchString(typedCommit) {
		return "", &fieldError{"the commit must have from 7 to 40 characters of its hash"}
	}
	switch {
	case plan.Commit != "" && !strings.HasPrefix(plan.Commit, typedCommit):
		return "", &fieldError{"the image was built from the commit " + plan.Commit + ", not from the one given"}
	case plan.Commit == "":
		if plan.Commit = cmp.Or(typedCommit, plan.SuggestedCommit); plan.Commit == "" {
			return "", &fieldError{"the image does not say which commit built it (label org.opencontainers.image.revision): give the commit"}
		}
	}
	if project == nil || !controller.RepositoryAllowed(project, plan.Repository) {
		return "", &fieldError{fmt.Sprintf("the project does not allow the repository %q", plan.Repository)}
	}
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: plan.Repository}, &repo); err != nil {
		return "", &fieldError{fmt.Sprintf("the repository %q to tag was not found", plan.Repository)}
	}
	gitAuth, err := controller.LoadGitAuth(ctx, s.Client, &repo)
	if err != nil {
		return "", &fieldError{err.Error()}
	}
	message := fmt.Sprintf("Release %s\n\nPipeline %s, stage %s, approved by %s.\n", plan.Tag, p.Name, stage, approver)
	err = s.tagger().CreateTag(ctx, git.Options{URL: repo.Spec.URL, Auth: gitAuth, InsecureSkipTLSVerify: repo.Spec.InsecureSkipTLSVerify},
		plan.Tag, plan.Commit, message, approver)
	if err != nil {
		return "", &fieldError{err.Error()}
	}
	return plan.Tag, nil
}
