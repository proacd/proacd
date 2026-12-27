package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/imageupdate"
	"github.com/proacd/proacd/internal/render"
)

// GitClient is what the API needs of Git to write the configuration repository.
type GitClient interface {
	Fetch(ctx context.Context, o git.Options, revision, dest string) (string, error)
	CommitAndPush(ctx context.Context, o git.Options, co git.CommitOptions, edit func(workdir string) error) (string, error)
}

const (
	configRepositoryName = "proacd-config"
	gitTimeout           = time.Minute
	repoTypeGit          = "git"
	// pushAttempts covers a commit made by somebody else between the clone and the push.
	pushAttempts = 3
)

var (
	imageTag  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	imageName = regexp.MustCompile(`^[a-z0-9]+([._:/-]+[a-z0-9]+)*$`)
)

func (s *Server) gitClient() GitClient {
	if s.Git != nil {
		return s.Git
	}
	return &git.Client{Cache: git.Shared}
}

// configRepository finds the Repository ProaCD writes to, or nil when none is connected.
func (s *Server) configRepository(ctx context.Context) (*gitopsv1alpha1.Repository, error) {
	var list gitopsv1alpha1.RepositoryList
	if err := s.Client.List(ctx, &list, client.InNamespace(s.Namespace)); err != nil {
		return nil, err
	}
	for i := range list.Items {
		if configrepo.Is(&list.Items[i]) {
			return &list.Items[i], nil
		}
	}
	return nil, nil
}

func (s *Server) gitOptions(ctx context.Context, repo *gitopsv1alpha1.Repository) (git.Options, error) {
	creds, err := controller.LoadGitAuth(ctx, s.Client, repo)
	if err != nil {
		return git.Options{}, err
	}
	return git.Options{URL: repo.Spec.URL, Auth: creds, InsecureSkipTLSVerify: repo.Spec.InsecureSkipTLSVerify}, nil
}

// commit writes a change to the configuration repository, one at a time, in the name of the caller. It tries
// again when somebody else pushed in between; an error of edit is returned at once.
func (s *Server) commit(r *http.Request, repo *gitopsv1alpha1.Repository, message string, initEmpty bool, edit func(dir string) error) error {
	s.configWrites.Lock()
	defer s.configWrites.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()
	opts, err := s.gitOptions(ctx, repo)
	if err != nil {
		return err
	}
	id := identity(r)
	co := git.CommitOptions{BaseBranch: configrepo.Branch(repo), Message: message, AuthorName: id.Display(), AuthorEmail: id.Email, InitEmpty: initEmpty}
	for attempt := 1; ; attempt++ {
		var editErr error
		_, err := s.gitClient().CommitAndPush(ctx, opts, co, func(dir string) error {
			editErr = edit(dir)
			return editErr
		})
		if err == nil || editErr != nil || attempt == pushAttempts {
			return err
		}
	}
}

// checkoutConfig downloads the configuration repository into a work directory that cleanup removes.
func (s *Server) checkoutConfig(ctx context.Context, repo *gitopsv1alpha1.Repository) (dir string, cleanup func(), err error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	opts, err := s.gitOptions(ctx, repo)
	if err != nil {
		return "", nil, err
	}
	tmp, err := os.MkdirTemp("", "proacd-config-")
	if err != nil {
		return "", nil, err
	}
	cleanup = func() { _ = os.RemoveAll(tmp) }
	dir = filepath.Join(tmp, "src")
	if _, err := s.gitClient().Fetch(ctx, opts, configrepo.Branch(repo), dir); err != nil {
		cleanup()
		return "", nil, err
	}
	return dir, cleanup, nil
}

type configRepositoryView struct {
	Connected bool   `json:"connected"`
	Name      string `json:"name,omitempty"`
	URL       string `json:"url,omitempty"`
	Branch    string `json:"branch,omitempty"`
}

func viewOfConfig(repo *gitopsv1alpha1.Repository, admin bool) configRepositoryView {
	if repo == nil {
		return configRepositoryView{}
	}
	v := configRepositoryView{Connected: true, Name: repo.Name, Branch: configrepo.Branch(repo)}
	if admin {
		v.URL = repo.Spec.URL
	}
	return v
}

func (s *Server) getConfigRepository(w http.ResponseWriter, r *http.Request) {
	repo, err := s.configRepository(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list repositories")
		return
	}
	writeJSON(w, http.StatusOK, viewOfConfig(repo, s.Authorizer.IsAdmin(identity(r))))
}

type connectBody struct {
	URL                   string           `json:"url"`
	Branch                string           `json:"branch,omitempty"`
	InsecureSkipTLSVerify bool             `json:"insecureSkipTLSVerify,omitempty"`
	Credentials           *credentialsBody `json:"credentials,omitempty"`
	// SSHKey names a key saved in the hub, used in place of credentials of its own.
	SSHKey string `json:"sshKey,omitempty"`
}

// connectConfigRepository takes an empty repository, or one ProaCD wrote before, and writes the layout in it.
// The commit is also the proof that the credentials may write.
func (s *Server) connectConfigRepository(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "connect the configuration repository of") {
		return
	}
	var in connectBody
	if !decode(w, r, &in) {
		return
	}
	current, err := s.configRepository(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list repositories")
		return
	}
	if current != nil {
		writeError(w, http.StatusConflict, "a configuration repository is already connected: "+current.Name)
		return
	}
	branch := strings.TrimSpace(in.Branch)
	if branch == "" {
		branch = configrepo.DefaultBranch
	}
	if strings.ContainsAny(branch, " ~^:?*[\\") || strings.Contains(branch, "..") || strings.HasPrefix(branch, "-") {
		writeError(w, http.StatusBadRequest, "the branch name is not valid")
		return
	}
	repo := &gitopsv1alpha1.Repository{
		ObjectMeta: metav1.ObjectMeta{
			Name: configRepositoryName, Namespace: s.Namespace,
			Annotations: map[string]string{configrepo.Annotation: "true", configrepo.BranchAnnotation: branch},
		},
		Spec: gitopsv1alpha1.RepositorySpec{URL: strings.TrimSpace(in.URL), Type: repoTypeGit, InsecureSkipTLSVerify: in.InsecureSkipTLSVerify},
	}
	switch {
	case in.SSHKey != "":
		if repo.Spec.SecretRef, err = s.useSSHKey(r.Context(), in.SSHKey, s.Namespace, repo.Spec.URL); err != nil {
			s.rejected(w, err)
			return
		}
		in.Credentials = nil
	case !in.Credentials.empty():
		repo.Spec.SecretRef = &gitopsv1alpha1.SecretReference{Name: repo.Name + managedSecretSuffix}
	}
	if err := checkSettings(repo.Spec); err != nil {
		s.rejected(w, err)
		return
	}
	var data map[string][]byte
	if !in.Credentials.empty() {
		if data, _, err = s.credentialData(r.Context(), repo, in.Credentials); err != nil {
			s.rejected(w, err)
			return
		}
	}
	if err := checkSSH(repo.Spec.URL, data, repo.Spec.SecretRef != nil); err != nil {
		s.rejected(w, err)
		return
	}
	if err := s.Client.Create(r.Context(), repo); err != nil {
		failed(w, err, "the repository "+repo.Name)
		return
	}
	// Whatever goes wrong from here on leaves nothing behind; the Secret is owned by the Repository.
	undo := func() { _ = s.Client.Delete(context.WithoutCancel(r.Context()), repo) }
	if data != nil {
		if err := s.saveCredentials(r.Context(), repo, nil, data); err != nil {
			undo()
			s.rejected(w, err)
			return
		}
	}
	if err := s.commit(r, repo, "Start the ProaCD configuration repository", true, configrepo.Prepare); err != nil {
		undo()
		writeError(w, http.StatusBadRequest, "could not write to the repository: "+err.Error())
		return
	}
	s.audit(r, "Connected the configuration repository", "repository", repo.Name)
	writeJSON(w, http.StatusCreated, viewOfConfig(repo, true))
}

type managedEnvironment struct {
	Environment string `json:"environment"`
	// Values are those of this environment only, as YAML.
	Values string `json:"values,omitempty"`
}

// managedSourceBody is where the templates of an application are.
type managedSourceBody struct {
	Repository string `json:"repository"`
	// Path is the folder of the templates, proacd when empty.
	Path   string `json:"path,omitempty"`
	Branch string `json:"branch,omitempty"`
}

type managedBody struct {
	Name    string            `json:"name"`
	Project string            `json:"project"`
	Source  managedSourceBody `json:"source"`
	Image   string            `json:"image"`
	Tag     string            `json:"tag"`
	// Values are common to every environment, as YAML.
	Values string `json:"values,omitempty"`
	// Environments are in the order a version goes through them.
	Environments []managedEnvironment `json:"environments"`
	// Automated syncs each environment as soon as its version or values change.
	Automated bool `json:"automated"`
	// Follow takes a new image or a change of the templates to the first environment by itself.
	Follow bool `json:"follow"`
	// Policy says which image tags are followed. Any version of at least 0.0.0 when empty.
	Policy gitopsv1alpha1.ImagePolicy `json:"policy,omitzero"`
}

const (
	// maxName leaves room for the environment in the name of an application.
	maxName = 40
	// defaultTemplates is the folder of templates when none is chosen.
	defaultTemplates = "proacd"
)

func checkManaged(in *managedBody) error {
	in.Image, in.Tag = strings.TrimSpace(in.Image), strings.TrimSpace(in.Tag)
	in.Source.Path = strings.Trim(path.Clean("/"+strings.TrimSpace(in.Source.Path)), "/")
	if in.Source.Path == "" {
		in.Source.Path = defaultTemplates
	}
	if in.Source.Branch = strings.TrimSpace(in.Source.Branch); in.Source.Branch == "" {
		in.Source.Branch = "HEAD"
	}
	if errs := validation.IsDNS1035Label(in.Name); len(errs) > 0 || len(in.Name) > maxName {
		return &fieldError{fmt.Sprintf("the name must start with a letter, use lowercase letters, digits and dashes, and have at most %d characters", maxName)}
	}
	if in.Source.Repository == "" {
		return &fieldError{"choose the repository of the application"}
	}
	if !imageName.MatchString(in.Image) || strings.Contains(path.Base(in.Image), ":") {
		return &fieldError{"the image must be an address without a version, for example ghcr.io/acme/api"}
	}
	if !imageTag.MatchString(in.Tag) {
		return &fieldError{"the version is not a valid image tag"}
	}
	if len(in.Environments) == 0 {
		return &fieldError{"choose at least one environment"}
	}
	seen := map[string]bool{}
	for _, e := range in.Environments {
		if seen[e.Environment] || len(validation.IsDNS1123Subdomain(e.Environment)) > 0 {
			return &fieldError{"each environment must be chosen once"}
		}
		seen[e.Environment] = true
		if _, err := parseValues(e.Values, "the values of "+e.Environment); err != nil {
			return err
		}
	}
	if !in.Follow {
		return nil
	}
	if in.Policy.Semver == "" && in.Policy.Pattern == "" {
		in.Policy.Semver = ">=0.0.0"
	}
	if _, err := imageupdate.NewSelector(imageupdate.Policy{Semver: in.Policy.Semver, Pattern: in.Policy.Pattern}); err != nil {
		return &fieldError{err.Error()}
	}
	return nil
}

func parseValues(text, what string) (map[string]any, error) {
	doc := map[string]any{}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, &fieldError{what + " are not a YAML object: " + err.Error()}
	}
	if doc == nil {
		doc = map[string]any{}
	}
	return doc, nil
}

// commonValues are the values of every environment: what the person wrote, and the image.
func commonValues(text, image string) (map[string]any, error) {
	values, err := parseValues(text, "the common values")
	if err != nil {
		return nil, err
	}
	section, _ := values["image"].(map[string]any)
	if section == nil {
		section = map[string]any{}
	}
	section["repository"] = image
	values["image"] = section
	return values, nil
}

// fetchTemplates checks that the project may read the repository of the application and downloads it. The
// caller removes the work directory, which holds dir.
func (s *Server) fetchTemplates(ctx context.Context, project *gitopsv1alpha1.Project, src managedSourceBody, revision string) (work, dir, sha string, err error) {
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: src.Repository}, &repo); err != nil {
		if apierrors.IsNotFound(err) {
			return "", "", "", &fieldError{"the repository " + src.Repository + " does not exist"}
		}
		return "", "", "", err
	}
	if !controller.RepositoryAllowed(project, repo.Name) {
		return "", "", "", &fieldError{"the project " + project.Name + " does not allow the repository " + repo.Name}
	}
	if configrepo.Is(&repo) || (repo.Spec.Type != "" && repo.Spec.Type != repoTypeGit) {
		return "", "", "", &fieldError{"the templates must be in a Git repository of the application"}
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	opts, err := s.gitOptions(ctx, &repo)
	if err != nil {
		return "", "", "", &fieldError{"could not use the repository " + repo.Name + ": " + err.Error()}
	}
	work, err = os.MkdirTemp("", "proacd-templates-")
	if err != nil {
		return "", "", "", err
	}
	checkout := filepath.Join(work, "src")
	sha, err = s.gitClient().Fetch(ctx, opts, revision, checkout)
	if err != nil {
		_ = os.RemoveAll(work)
		return "", "", "", &fieldError{"could not read the repository of the application: " + err.Error()}
	}
	// The leading slash makes ".." harmless; a link on the way could still lead out.
	dir = filepath.Join(checkout, filepath.Clean("/"+src.Path))
	base, err1 := filepath.EvalSymlinks(checkout)
	real, err2 := filepath.EvalSymlinks(dir)
	if err1 != nil || err2 != nil || (real != base && !strings.HasPrefix(real, base+string(filepath.Separator))) {
		_ = os.RemoveAll(work)
		return "", "", "", &fieldError{"there is no folder " + src.Path + " in the repository " + repo.Name}
	}
	return work, real, sha, nil
}

// renderManaged makes sure the templates render with the values of one environment, as the controller will do it.
func renderManaged(ctx context.Context, templates, config string, app *gitopsv1alpha1.Application) error {
	source := app.Spec.Source
	values, err := render.Values(filepath.Join(config, filepath.Clean("/"+source.Values.Path)), source.Values.Files)
	if err != nil {
		return err
	}
	_, err = render.Templates(ctx, templates, source.Helm.ReleaseName, values, render.Options{
		Namespace: app.Spec.Destination.Namespace, Helm: render.HelmOptions{ReleaseName: source.Helm.ReleaseName},
	})
	return err
}

// releasePipeline promotes the version of a managed application from each environment to the next, asking for
// approval after the first one, and brings new versions to the first when the application follows them.
func releasePipeline(in *managedBody, repo *gitopsv1alpha1.Repository) *gitopsv1alpha1.Pipeline {
	dir := configrepo.AppDir(in.Project, in.Name)
	p := &gitopsv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: controller.ProjectNamespace(in.Project)},
		Spec: gitopsv1alpha1.PipelineSpec{
			Project: in.Project, Repository: repo.Name, Branch: configrepo.Branch(repo), Strategy: strategyCommit,
		},
	}
	for i, e := range in.Environments {
		stage := gitopsv1alpha1.Stage{Name: e.Environment, Environment: e.Environment, Path: path.Join(dir, e.Environment, configrepo.ReleaseFile), RequireHealthy: true}
		if i > 0 {
			stage.Approval = &gitopsv1alpha1.Approval{Required: true}
		}
		p.Spec.Stages = append(p.Spec.Stages, stage)
	}
	if in.Follow {
		p.Spec.Templates = &gitopsv1alpha1.TemplatesWatch{Repository: in.Source.Repository, Path: in.Source.Path, Branch: in.Source.Branch}
		p.Spec.Images = []gitopsv1alpha1.ImageUpdate{{Name: in.Name, Repository: in.Image, Policy: in.Policy, Write: gitopsv1alpha1.ImageWrite{Key: "image.tag"}}}
	}
	return p
}

// createManagedApplication writes the values and the version of an application in the configuration repository,
// and creates one Application for each environment and the pipeline between them.
func (s *Server) createManagedApplication(w http.ResponseWriter, r *http.Request) {
	var in managedBody
	if !decode(w, r, &in) {
		return
	}
	project := s.projectToAdminister(w, r, controller.ProjectNamespace(in.Project), in.Project, "create")
	if project == nil {
		return
	}
	if err := checkManaged(&in); err != nil {
		s.rejected(w, err)
		return
	}
	repo, err := s.configRepository(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list repositories")
		return
	}
	if repo == nil {
		writeError(w, http.StatusConflict, "no configuration repository is connected")
		return
	}
	common, err := commonValues(in.Values, in.Image)
	if err != nil {
		s.rejected(w, err)
		return
	}
	apps, err := s.managedApplications(r.Context(), project, repo, &in)
	if err != nil {
		s.rejected(w, err)
		return
	}
	pipeline := releasePipeline(&in, repo)
	if err := s.checkReleasePipeline(r.Context(), project, pipeline); err != nil {
		s.rejected(w, err)
		return
	}
	work, templates, sha, err := s.fetchTemplates(r.Context(), project, in.Source, in.Source.Branch)
	if err != nil {
		s.rejected(w, err)
		return
	}
	defer func() { _ = os.RemoveAll(work) }()

	app := configrepo.App{Name: in.Name, Values: common, Tag: in.Tag, Templates: sha, Environments: map[string]string{}}
	for _, e := range in.Environments {
		app.Environments[e.Environment] = e.Values
	}
	message := fmt.Sprintf("Create %s in project %s", in.Name, project.Name)
	var invalid error
	err = s.commit(r, repo, message, false, func(dir string) error {
		if invalid = configrepo.Write(dir, project.Name, app); invalid != nil {
			return invalid
		}
		for _, a := range apps {
			if err := renderManaged(r.Context(), templates, dir, a); err != nil {
				invalid = fmt.Errorf("the templates do not render in %s: %w", a.Spec.Environment, err)
				return invalid
			}
		}
		return nil
	})
	switch {
	case invalid != nil:
		writeError(w, http.StatusBadRequest, invalid.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "could not write to the configuration repository: "+err.Error())
		return
	}
	names := make([]string, 0, len(apps))
	for _, a := range apps {
		if err := s.Client.Create(r.Context(), a); err != nil {
			failed(w, err, "the application "+a.Name)
			return
		}
		names = append(names, a.Name)
	}
	if err := s.Client.Create(r.Context(), pipeline); err != nil {
		failed(w, err, "the pipeline "+pipeline.Name)
		return
	}
	s.audit(r, "Created a managed application", "application", in.Name, "project", project.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"applications": names, "pipeline": pipeline.Name})
}

// checkReleasePipeline refuses, before anything is written, what would leave the application half made.
func (s *Server) checkReleasePipeline(ctx context.Context, project *gitopsv1alpha1.Project, p *gitopsv1alpha1.Pipeline) error {
	var existing gitopsv1alpha1.Pipeline
	err := s.Client.Get(ctx, client.ObjectKeyFromObject(p), &existing)
	if err == nil {
		return &fieldError{"the pipeline " + p.Name + " already exists"}
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	return checkImages(project, &p.Spec)
}

// managedApplications builds and checks the Applications before anything is written.
func (s *Server) managedApplications(ctx context.Context, project *gitopsv1alpha1.Project, repo *gitopsv1alpha1.Repository, in *managedBody) ([]*gitopsv1alpha1.Application, error) {
	ns := controller.ProjectNamespace(project.Name)
	places := map[gitopsv1alpha1.ApplicationDestination]string{}
	apps := make([]*gitopsv1alpha1.Application, 0, len(in.Environments))
	for _, e := range in.Environments {
		sync := &gitopsv1alpha1.SyncPolicy{CreateNamespace: true}
		if in.Automated {
			sync.Automated = &gitopsv1alpha1.AutomatedSync{Prune: true, SelfHeal: true}
		}
		spec := gitopsv1alpha1.ApplicationSpec{
			Project: project.Name, Environment: e.Environment, SyncPolicy: sync, DeletionPolicy: "Orphan",
			Source: gitopsv1alpha1.ApplicationSource{
				Repository: in.Source.Repository, Path: in.Source.Path, TargetRevision: in.Source.Branch,
				Helm: &gitopsv1alpha1.HelmSource{ReleaseName: in.Name},
				Values: &gitopsv1alpha1.ValuesSource{
					Repository: repo.Name, Path: configrepo.AppDir(project.Name, in.Name), TargetRevision: configrepo.Branch(repo),
					Files: valueFiles(e.Environment),
				},
			},
		}
		if err := s.checkApplication(ctx, project, &spec); err != nil {
			return nil, err
		}
		if other, ok := places[spec.Destination]; ok {
			return nil, &fieldError{"the environments " + other + " and " + e.Environment + " deploy to the same cluster and namespace: they would overwrite each other"}
		}
		places[spec.Destination] = e.Environment
		app := &gitopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: in.Name + "-" + e.Environment, Namespace: ns}, Spec: spec}
		var existing gitopsv1alpha1.Application
		err := s.Client.Get(ctx, client.ObjectKeyFromObject(app), &existing)
		if err == nil {
			return nil, &fieldError{"the application " + app.Name + " already exists"}
		}
		if !apierrors.IsNotFound(err) {
			return nil, err
		}
		apps = append(apps, app)
	}
	return apps, nil
}

// valueFiles are the files of the folder of an application that one environment reads, the later ones winning.
func valueFiles(environment string) []string {
	return []string{configrepo.ValuesFile, environment + "/" + configrepo.ValuesFile, environment + "/" + configrepo.ReleaseFile}
}

// values are the files of a managed application that can be edited: the common ones and those of its environment.
type valuesBody struct {
	Common      string `json:"common"`
	Environment string `json:"environment"`
	Release     string `json:"release"`
	// Revision identifies the text that was read, so that an edit does not undo somebody else's.
	Revision string `json:"revision"`
}

func revisionOf(v valuesBody) string {
	sum := sha256.Sum256([]byte(v.Common + "\x00" + v.Environment + "\x00" + v.Release))
	return hex.EncodeToString(sum[:8])
}

// managedSource is an application whose files are in the configuration repository.
type managedSource struct {
	app     *gitopsv1alpha1.Application
	project *gitopsv1alpha1.Project
	repo    *gitopsv1alpha1.Repository
	files   [3]string // relative to the root of the repository: common, environment, release
}

// managed finds the application of the request, for an administrator of its project.
func (s *Server) managed(w http.ResponseWriter, r *http.Request) *managedSource {
	var app gitopsv1alpha1.Application
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &app); err != nil {
		notFoundOrFail(w, err)
		return nil
	}
	project, err := s.getProject(r.Context(), app.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return nil
	}
	if project == nil || !s.holdsSomewhere(identity(r), project, auth.PermView) {
		writeError(w, http.StatusNotFound, "not found")
		return nil
	}
	if !s.Authorizer.Allowed(identity(r), project, auth.PermAdmin) {
		s.deny(w, identity(r), "edit the values of", app.Namespace+"/"+app.Name)
		return nil
	}
	repo, err := s.configRepository(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list repositories")
		return nil
	}
	source := app.Spec.Source.Values
	if repo == nil || source == nil || source.Repository != repo.Name || app.Spec.Source.Helm == nil || len(source.Files) != 3 {
		writeError(w, http.StatusConflict, "the values of this application are not managed by ProaCD")
		return nil
	}
	env := path.Dir(source.Files[1])
	dir := configrepo.AppDir(project.Name, path.Base(source.Path))
	if source.Path != dir || len(validation.IsDNS1123Subdomain(env)) > 0 || !slices.Equal(source.Files, valueFiles(env)) {
		writeError(w, http.StatusConflict, "the values of this application are not managed by ProaCD")
		return nil
	}
	return &managedSource{app: &app, project: project, repo: repo, files: [3]string{
		dir + "/" + source.Files[0], dir + "/" + source.Files[1], dir + "/" + source.Files[2],
	}}
}

// readValues reads the three files of a checkout. A link is refused: it could point outside the folder.
func readValues(root string, files [3]string) (valuesBody, error) {
	var out [3]string
	for i, f := range files {
		name := filepath.Join(root, filepath.FromSlash(f))
		real, err := filepath.EvalSymlinks(name)
		if err != nil {
			return valuesBody{}, fmt.Errorf("reading %s: %w", f, err)
		}
		base, err := filepath.EvalSymlinks(root)
		if err != nil {
			return valuesBody{}, err
		}
		if real != filepath.Join(base, filepath.FromSlash(f)) {
			return valuesBody{}, fmt.Errorf("%s is a link", f)
		}
		data, err := os.ReadFile(real)
		if err != nil {
			return valuesBody{}, fmt.Errorf("reading %s: %w", f, err)
		}
		out[i] = string(data)
	}
	v := valuesBody{Common: out[0], Environment: out[1], Release: out[2]}
	v.Revision = revisionOf(v)
	return v, nil
}

func (s *Server) getValues(w http.ResponseWriter, r *http.Request) {
	m := s.managed(w, r)
	if m == nil {
		return
	}
	dest, cleanup, err := s.checkoutConfig(r.Context(), m.repo)
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not read the configuration repository: "+err.Error())
		return
	}
	defer cleanup()
	v, err := readValues(dest, m.files)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

var errValuesChanged = errors.New("the files changed since they were opened: open them again")

// putValues commits new values, after checking that the application still renders with them.
func (s *Server) putValues(w http.ResponseWriter, r *http.Request) {
	m := s.managed(w, r)
	if m == nil {
		return
	}
	var in valuesBody
	if !decode(w, r, &in) {
		return
	}
	texts := [3]string{in.Common, in.Environment, in.Release}
	for i, text := range texts {
		if _, err := parseValues(text, "the values in "+m.files[i]); err != nil {
			s.rejected(w, err)
			return
		}
	}
	var release struct {
		Templates struct {
			Revision string `json:"revision"`
		} `json:"templates"`
	}
	if err := yaml.Unmarshal([]byte(in.Release), &release); err != nil || release.Templates.Revision == "" {
		writeError(w, http.StatusBadRequest, "the version must say the commit of the templates, in templates.revision")
		return
	}
	// What is saved must render with the templates of the version it names.
	src := m.app.Spec.Source
	work, templates, _, err := s.fetchTemplates(r.Context(), m.project, managedSourceBody{Repository: src.Repository, Path: src.Path}, release.Templates.Revision)
	if err != nil {
		s.rejected(w, err)
		return
	}
	defer func() { _ = os.RemoveAll(work) }()
	var invalid error
	message := fmt.Sprintf("Change the values of %s", m.app.Name)
	err = s.commit(r, m.repo, message, false, func(dir string) error {
		now, err := readValues(dir, m.files)
		if err != nil {
			return err
		}
		if now.Revision != in.Revision {
			return errValuesChanged
		}
		for i, f := range m.files {
			if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(f)), []byte(texts[i]), 0o644); err != nil {
				return err
			}
		}
		invalid = renderManaged(r.Context(), templates, dir, m.app)
		return invalid
	})
	switch {
	case errors.Is(err, errValuesChanged):
		writeError(w, http.StatusConflict, err.Error())
		return
	case invalid != nil:
		writeError(w, http.StatusBadRequest, "the application does not render with these values: "+invalid.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "could not write to the configuration repository: "+err.Error())
		return
	}
	s.audit(r, "Changed the values of a managed application", "application", m.app.Name)
	if _, _, err := s.refresh(r.Context(), m.repo.Name); err != nil {
		writeError(w, http.StatusInternalServerError, "the values were saved, but the applications could not be refreshed")
		return
	}
	in.Revision = revisionOf(in)
	writeJSON(w, http.StatusOK, in)
}
