package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/imageupdate"
)

const (
	// deployPathPrefix is where a CI announces a new version; the pipeline follows it as namespace/name.
	deployPathPrefix = "/api/v1/deploy/"
	// deployTokenPrefix lets secret scanners, and people, tell what a leaked token is.
	deployTokenPrefix = "proa_"
	// keptDeploys is how many announced versions are remembered, for the commit of each one.
	keptDeploys = 20
)

// deploy is a version a CI announced.
type deploy struct {
	Tag    string    `json:"tag"`
	Commit string    `json:"commit,omitempty"`
	At     time.Time `json:"at"`
}

type deployRequest struct {
	Tag string `json:"tag"`
	// Commit is the one that built the image: it is offered when a release tag is created.
	Commit string `json:"commit,omitempty"`
	// Image names one of the watched images, for a pipeline that has more than one.
	Image string `json:"image,omitempty"`
}

// deployWebhookView is what an administrator sees of the webhook of a pipeline. The token is only there right
// after it is made.
type deployWebhookView struct {
	Enabled     bool    `json:"enabled"`
	Path        string  `json:"path"`
	Environment string  `json:"environment"`
	Token       string  `json:"token,omitempty"`
	Last        *deploy `json:"last,omitempty"`
}

func deploysOf(p *gitopsv1alpha1.Pipeline) []deploy {
	var list []deploy
	_ = json.Unmarshal([]byte(p.Annotations[controller.DeploysAnnotation]), &list)
	return list
}

// announcedCommit is the commit a CI said built the image of a tag.
func announcedCommit(p *gitopsv1alpha1.Pipeline, tag string) string {
	for _, d := range deploysOf(p) {
		if d.Tag == tag {
			return d.Commit
		}
	}
	return ""
}

func viewOfDeployWebhook(p *gitopsv1alpha1.Pipeline) deployWebhookView {
	view := deployWebhookView{Enabled: p.Annotations[controller.DeployTokenAnnotation] != "", Path: deployPathPrefix + p.Namespace + "/" + p.Name}
	if len(p.Spec.Stages) > 0 {
		view.Environment = p.Spec.Stages[0].Environment
	}
	if list := deploysOf(p); len(list) > 0 {
		view.Last = &list[0]
	}
	return view
}

func (s *Server) getDeployWebhook(w http.ResponseWriter, r *http.Request) {
	p, _ := s.pipelineToManage(w, r, "read the webhook of")
	if p == nil {
		return
	}
	writeJSON(w, http.StatusOK, viewOfDeployWebhook(p))
}

// createDeployWebhook makes the token a CI announces versions with, replacing the one there was.
func (s *Server) createDeployWebhook(w http.ResponseWriter, r *http.Request) {
	p, _ := s.pipelineToManage(w, r, "set the webhook of")
	if p == nil {
		return
	}
	switch {
	case p.Spec.Strategy == strategyPullRequest:
		writeError(w, http.StatusBadRequest, "a webhook writes the version with a commit: it does not work with the PullRequest strategy")
		return
	case len(p.Spec.Stages) == 0 || p.Spec.Stages[0].Path == "":
		writeError(w, http.StatusBadRequest, "the first stage needs a path")
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		writeError(w, http.StatusInternalServerError, "could not make a token")
		return
	}
	token := deployTokenPrefix + hex.EncodeToString(raw)
	if err := s.patchPipeline(r.Context(), p, func(a map[string]string) { a[controller.DeployTokenAnnotation] = tokenHash(token) }); err != nil {
		failed(w, err, "the webhook")
		return
	}
	s.audit(r, "Set the deploy webhook of Pipeline", "pipeline", p.Name)
	view := viewOfDeployWebhook(p)
	view.Token = token
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) deleteDeployWebhook(w http.ResponseWriter, r *http.Request) {
	p, _ := s.pipelineToManage(w, r, "remove the webhook of")
	if p == nil {
		return
	}
	if err := s.patchPipeline(r.Context(), p, func(a map[string]string) { delete(a, controller.DeployTokenAnnotation) }); err != nil {
		failed(w, err, "the webhook")
		return
	}
	s.audit(r, "Removed the deploy webhook of Pipeline", "pipeline", p.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) patchPipeline(ctx context.Context, p *gitopsv1alpha1.Pipeline, change func(map[string]string)) error {
	orig := p.DeepCopy()
	if p.Annotations == nil {
		p.Annotations = map[string]string{}
	}
	change(p.Annotations)
	return s.Client.Patch(ctx, p, client.MergeFrom(orig))
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// receiveDeploy takes a new version announced by a CI and writes it into the first stage, from where it goes
// through the pipeline like any other. It needs no session: the token is what authenticates it, and it can do
// nothing else. A pipeline that does not exist and a wrong token answer the same.
func (s *Server) receiveDeploy(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), releaseTimeout)
	defer cancel()
	var p gitopsv1alpha1.Pipeline
	err := s.Client.Get(ctx, types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &p)
	if err != nil && !apierrors.IsNotFound(err) {
		writeError(w, http.StatusInternalServerError, "could not read the pipeline")
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	want := p.Annotations[controller.DeployTokenAnnotation]
	if !ok || want == "" || subtle.ConstantTimeCompare([]byte(tokenHash(token)), []byte(want)) != 1 {
		writeError(w, http.StatusUnauthorized, "the token is not valid for this webhook")
		return
	}
	var in deployRequest
	if !decode(w, r, &in) {
		return
	}
	in.Tag, in.Commit = strings.TrimSpace(in.Tag), strings.ToLower(strings.TrimSpace(in.Commit))
	switch {
	case !imageTag.MatchString(in.Tag):
		writeError(w, http.StatusBadRequest, "tag is required, and must be a valid image tag")
		return
	case in.Commit != "" && !shortCommit.MatchString(in.Commit):
		writeError(w, http.StatusBadRequest, "commit must have from 7 to 40 characters of its hash")
		return
	case p.Spec.Paused:
		writeError(w, http.StatusConflict, "the pipeline is paused: the new version is not written")
		return
	case p.Spec.Strategy == strategyPullRequest || len(p.Spec.Stages) == 0 || p.Spec.Stages[0].Path == "":
		writeError(w, http.StatusConflict, "this pipeline cannot take a version from a webhook")
		return
	}
	written, err := s.writeDeploy(ctx, &p, in)
	if err != nil {
		if _, refused := errors.AsType[*fieldError](err); refused {
			s.rejected(w, err)
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	list := append([]deploy{{Tag: in.Tag, Commit: in.Commit, At: time.Now().UTC()}},
		slices.DeleteFunc(deploysOf(&p), func(d deploy) bool { return d.Tag == in.Tag })...)
	data, _ := json.Marshal(list[:min(len(list), keptDeploys)])
	if err := s.patchPipeline(ctx, &p, func(a map[string]string) { a[controller.DeploysAnnotation] = string(data) }); err != nil {
		logf.FromContext(ctx).Error(err, "Could not remember the announced version", "pipeline", p.Name)
	}
	// So the applications of the first environment read it now.
	if _, _, err := s.refresh(ctx, p.Spec.Repository); err != nil {
		logf.FromContext(ctx).Error(err, "Could not ask for the refresh", "pipeline", p.Name)
	}
	status := "unchanged"
	if written {
		status = "written"
		logf.FromContext(ctx).Info("Wrote the version a CI announced", "pipeline", p.Name, "tag", in.Tag)
	}
	writeJSON(w, http.StatusOK, map[string]string{fieldStatus: status, "environment": p.Spec.Stages[0].Environment, "tag": in.Tag})
}

// writeDeploy checks that the announced image exists and commits it in the first stage. It says whether anything
// changed: announcing the same version again does nothing.
func (s *Server) writeDeploy(ctx context.Context, p *gitopsv1alpha1.Pipeline, in deployRequest) (bool, error) {
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: p.Spec.Repository}, &repo); err != nil {
		return false, fmt.Errorf("reading the repository %q: %w", p.Spec.Repository, err)
	}
	opts, err := s.gitOptions(ctx, &repo)
	if err != nil {
		return false, err
	}
	branch := p.Spec.Branch
	if branch == "" {
		branch = configrepo.DefaultBranch
	}
	// The leading slash makes ".." harmless.
	file := strings.TrimPrefix(path.Clean("/"+p.Spec.Stages[0].Path), "/")
	images, err := s.deployImages(ctx, p, &repo, opts, branch, file, in.Image)
	if err != nil {
		return false, err
	}

	source, err := controller.ImageSource(ctx, s.Client, p, images[0])
	if err != nil {
		return false, &fieldError{err.Error()}
	}
	var registry ImageReader = imageupdate.Client{}
	if s.Images != nil {
		registry = s.Images
	}
	digest, err := registry.Digest(ctx, source, in.Tag)
	if err != nil {
		return false, &fieldError{"could not find the image " + source.Repository + ":" + in.Tag + " in its registry: " + err.Error()}
	}

	s.configWrites.Lock()
	defer s.configWrites.Unlock()
	co := git.CommitOptions{
		BaseBranch: branch,
		Message:    fmt.Sprintf("Update %s to %s in %s\n\nPipeline: %s\nAnnounced by the CI: %s:%s@%s", images[0].Name, in.Tag, p.Spec.Stages[0].Name, p.Name, source.Repository, in.Tag, digest),
	}
	for attempt := 1; ; attempt++ {
		var editErr error
		sha, err := s.gitClient().CommitAndPush(ctx, opts, co, func(dir string) error {
			editErr = writeVersion(dir, file, images, in.Tag, digest)
			return editErr
		})
		switch {
		case editErr != nil:
			return false, &fieldError{editErr.Error()}
		case err == nil:
			return sha != "", nil
		case attempt == pushAttempts:
			return false, fmt.Errorf("could not write to Git: %w", err)
		}
	}
}

// deployImages says which values of the version file a webhook writes: those of the watched images, or, for an
// application managed by ProaCD that watches none, the tag of the image in its values.
func (s *Server) deployImages(ctx context.Context, p *gitopsv1alpha1.Pipeline, repo *gitopsv1alpha1.Repository, opts git.Options, branch, file, name string) ([]gitopsv1alpha1.ImageUpdate, error) {
	images := p.Spec.Images
	if name != "" {
		i := slices.IndexFunc(images, func(x gitopsv1alpha1.ImageUpdate) bool { return x.Name == name })
		if i < 0 {
			return nil, &fieldError{"the pipeline has no image called " + name}
		}
		name = images[i].Repository
		images = slices.DeleteFunc(slices.Clone(images), func(x gitopsv1alpha1.ImageUpdate) bool { return x.Repository != name })
	}
	if len(images) > 0 {
		if slices.ContainsFunc(images, func(x gitopsv1alpha1.ImageUpdate) bool { return x.Repository != images[0].Repository }) {
			return nil, &fieldError{"the pipeline has more than one image: say which one in image"}
		}
		return images, nil
	}
	app := configrepo.AppOf(file)
	if !configrepo.Is(repo) || app == "" {
		return nil, &fieldError{"the pipeline has no image to write: add one to it"}
	}
	tmp, err := os.MkdirTemp("", "proacd-deploy-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	dir := filepath.Join(tmp, "src")
	if _, err := s.gitClient().Fetch(ctx, opts, branch, dir); err != nil {
		return nil, fmt.Errorf("could not read the configuration repository: %w", err)
	}
	data, err := readRegular(dir, path.Join(app, configrepo.ValuesFile))
	if err != nil {
		return nil, err
	}
	var values struct {
		Image struct {
			Repository string `json:"repository"`
		} `json:"image"`
	}
	if err := yaml.Unmarshal(data, &values); err != nil || values.Image.Repository == "" {
		return nil, &fieldError{"the values of the application do not say the image, in image.repository"}
	}
	return []gitopsv1alpha1.ImageUpdate{{Name: path.Base(app), Repository: values.Image.Repository, Write: gitopsv1alpha1.ImageWrite{Key: "image.tag"}}}, nil
}

// readRegular reads a file of a checkout. A link is refused: it could point outside of it.
func readRegular(root, name string) ([]byte, error) {
	full := filepath.Join(root, filepath.FromSlash(name))
	base, err1 := filepath.EvalSymlinks(root)
	real, err2 := filepath.EvalSymlinks(full)
	if err1 != nil || err2 != nil || real != filepath.Join(base, filepath.FromSlash(name)) {
		return nil, &fieldError{name + " is not a file of the repository"}
	}
	return os.ReadFile(real)
}

// writeVersion sets the version in the file, in the form each image is written in.
func writeVersion(root, file string, images []gitopsv1alpha1.ImageUpdate, tag, digest string) error {
	data, err := readRegular(root, file)
	if err != nil {
		return err
	}
	for _, img := range images {
		value := tag
		switch img.Write.Value {
		case "Image":
			value = strings.TrimSpace(img.Repository) + ":" + tag
		case "Digest":
			value = digest
		}
		if data, err = imageupdate.SetValue(data, img.Write.Key, value); err != nil {
			return fmt.Errorf("%s in %s: %w", img.Write.Key, file, err)
		}
	}
	return os.WriteFile(filepath.Join(root, filepath.FromSlash(file)), data, 0o644)
}
