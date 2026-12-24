package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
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
	// pushAttempts covers a commit made by somebody else between the clone and the push.
	pushAttempts = 3
)

var (
	imageTag    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	imageName   = regexp.MustCompile(`^[a-z0-9]+([._:/-]+[a-z0-9]+)*$`)
	envVariable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func (s *Server) gitClient() GitClient {
	if s.Git != nil {
		return s.Git
	}
	return &git.Client{}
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
		Spec: gitopsv1alpha1.RepositorySpec{URL: strings.TrimSpace(in.URL), Type: "git", InsecureSkipTLSVerify: in.InsecureSkipTLSVerify},
	}
	if !in.Credentials.empty() {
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
	if err := checkSSH(repo.Spec.URL, data, data != nil); err != nil {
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
	Replicas    int    `json:"replicas"`
	Domain      string `json:"domain,omitempty"`
}

type managedBody struct {
	Name         string               `json:"name"`
	Project      string               `json:"project"`
	Image        string               `json:"image"`
	Tag          string               `json:"tag"`
	Port         int                  `json:"port"`
	Env          map[string]string    `json:"env,omitempty"`
	Environments []managedEnvironment `json:"environments"`
	Automated    bool                 `json:"automated"`
}

// maxName leaves room for the environment in the name of an application.
const maxName = 40

func checkManaged(in *managedBody) error {
	in.Image, in.Tag = strings.TrimSpace(in.Image), strings.TrimSpace(in.Tag)
	if errs := validation.IsDNS1035Label(in.Name); len(errs) > 0 || len(in.Name) > maxName {
		return &fieldError{fmt.Sprintf("the name must start with a letter, use lowercase letters, digits and dashes, and have at most %d characters", maxName)}
	}
	if !imageName.MatchString(in.Image) || strings.Contains(filepath.Base(in.Image), ":") {
		return &fieldError{"the image must be an address without a version, for example ghcr.io/acme/api"}
	}
	if !imageTag.MatchString(in.Tag) {
		return &fieldError{"the version is not a valid image tag"}
	}
	if in.Port < 1 || in.Port > 65535 {
		return &fieldError{"the port must be between 1 and 65535"}
	}
	for name := range in.Env {
		if !envVariable.MatchString(name) {
			return &fieldError{"the variable " + name + " may only have letters, digits and _, and not start with a digit"}
		}
	}
	if len(in.Environments) == 0 {
		return &fieldError{"choose at least one environment"}
	}
	seen := map[string]bool{}
	for i := range in.Environments {
		e := &in.Environments[i]
		e.Domain = strings.TrimSpace(e.Domain)
		if seen[e.Environment] || len(validation.IsDNS1123Subdomain(e.Environment)) > 0 {
			return &fieldError{"each environment must be chosen once"}
		}
		seen[e.Environment] = true
		if e.Replicas < 0 || e.Replicas > 100 {
			return &fieldError{"replicas must be between 0 and 100"}
		}
		if e.Domain != "" && len(validation.IsDNS1123Subdomain(e.Domain)) > 0 {
			return &fieldError{"the domain " + e.Domain + " is not a host name"}
		}
	}
	return nil
}

// createManagedApplication writes the folder of an application in the configuration repository and creates one
// Application for each environment.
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
	apps, err := s.managedApplications(r.Context(), project, repo, &in)
	if err != nil {
		s.rejected(w, err)
		return
	}

	app := configrepo.App{Name: in.Name, Image: in.Image, Tag: in.Tag, Port: in.Port, Env: in.Env}
	for _, e := range in.Environments {
		app.Environments = append(app.Environments, configrepo.Environment{Name: e.Environment, Replicas: e.Replicas, Domain: e.Domain})
	}
	message := fmt.Sprintf("Create %s in project %s", in.Name, project.Name)
	if err := s.commit(r, repo, message, false, func(dir string) error { return configrepo.Write(dir, project.Name, app) }); err != nil {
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
	s.audit(r, "Created a managed application", "application", in.Name, "project", project.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"applications": names})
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
				Repository: repo.Name, Path: configrepo.AppDir(project.Name, in.Name), TargetRevision: configrepo.Branch(repo), Type: render.TypeHelm,
				Helm: &gitopsv1alpha1.HelmSource{ReleaseName: in.Name, ValueFiles: []string{e.Environment + "/" + configrepo.ValuesFile, e.Environment + "/" + configrepo.ReleaseFile}},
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
	app   *gitopsv1alpha1.Application
	repo  *gitopsv1alpha1.Repository
	files [3]string // relative to the root of the repository: common, environment, release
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
	src := app.Spec.Source
	dir := configrepo.AppDir(project.Name, strings.TrimPrefix(src.Path, configrepo.ProjectDir(project.Name)+"/apps/"))
	ok := repo != nil && src.Repository == repo.Name && src.Path == dir && configrepo.CheckPath(repo, project.Name, src.Path) == nil &&
		src.Helm != nil && len(src.Helm.ValueFiles) == 2
	if ok {
		env := filepath.Dir(src.Helm.ValueFiles[0])
		ok = len(validation.IsDNS1123Subdomain(env)) == 0 &&
			src.Helm.ValueFiles[0] == env+"/"+configrepo.ValuesFile && src.Helm.ValueFiles[1] == env+"/"+configrepo.ReleaseFile
	}
	if !ok {
		writeError(w, http.StatusConflict, "the values of this application are not managed by ProaCD")
		return nil
	}
	return &managedSource{app: &app, repo: repo, files: [3]string{
		dir + "/" + configrepo.ValuesFile, dir + "/" + src.Helm.ValueFiles[0], dir + "/" + src.Helm.ValueFiles[1],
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
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()
	opts, err := s.gitOptions(ctx, m.repo)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp, err := os.MkdirTemp("", "proacd-values-")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not make a work directory")
		return
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	dest := filepath.Join(tmp, "src")
	if _, err := s.gitClient().Fetch(ctx, opts, configrepo.Branch(m.repo), dest); err != nil {
		writeError(w, http.StatusBadGateway, "could not read the configuration repository: "+err.Error())
		return
	}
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
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			writeError(w, http.StatusBadRequest, m.files[i]+" is not a YAML object: "+err.Error())
			return
		}
	}
	var invalid error
	message := fmt.Sprintf("Change the values of %s", m.app.Name)
	err := s.commit(r, m.repo, message, false, func(dir string) error {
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
		src := m.app.Spec.Source
		_, invalid = render.Render(r.Context(), filepath.Join(dir, filepath.FromSlash(src.Path)), render.Options{
			Type: render.TypeHelm, Namespace: m.app.Spec.Destination.Namespace,
			Helm: render.HelmOptions{ReleaseName: src.Helm.ReleaseName, ValueFiles: src.Helm.ValueFiles},
		})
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
