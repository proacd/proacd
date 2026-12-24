package api

import (
	"context"
	"net/http"
	"path"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/controller"
)

const (
	strategyCommit      = "Commit"
	strategyPullRequest = "PullRequest"
	layoutDirectory     = "Directory"
	layoutFile          = "File"
	whatEnvironments    = "environments"
	whatPipelines       = "pipelines"
)

type environmentBody struct {
	Name            string                         `json:"name,omitempty"`
	Spec            gitopsv1alpha1.EnvironmentSpec `json:"spec"`
	ResourceVersion string                         `json:"resourceVersion,omitempty"`
}

type pipelineBody struct {
	Name            string                      `json:"name,omitempty"`
	Spec            gitopsv1alpha1.PipelineSpec `json:"spec"`
	ResourceVersion string                      `json:"resourceVersion,omitempty"`

	// PullRequestToken is an access token of the Git host (GitHub or GitLab) to open pull requests. It is only
	// written: the hub keeps it in a Secret of the pipeline and never sends it back.
	PullRequestToken string `json:"pullRequestToken,omitempty"`
	// RemovePullRequestToken drops the token the pipeline keeps, so the credentials of the repository are used.
	RemovePullRequestToken bool `json:"removePullRequestToken,omitempty"`

	// ImageCredentials are typed for private registries, by the name of the image.
	ImageCredentials map[string]imageCredential `json:"imageCredentials,omitempty"`
	// RemoveImageCredentials names the images whose saved credential is dropped.
	RemoveImageCredentials []string `json:"removeImageCredentials,omitempty"`
}

// forgeSecretSuffix names the Secret the hub keeps for the token of a pipeline.
const forgeSecretSuffix = "-pull-request"

const maxTokenLength = 2048

// checkForgeToken cleans the token typed and refuses what cannot be one, which is usually a bad paste.
func checkForgeToken(token string) (string, error) {
	token = strings.TrimSpace(token)
	switch {
	case len(token) > maxTokenLength:
		return "", &fieldError{"the token is too long"}
	case strings.ContainsAny(token, " \t\r\n"):
		return "", &fieldError{"the token cannot have spaces or line breaks: paste only the token"}
	}
	return token, nil
}

// forgeSecretOf finds the Secret the hub keeps for a pipeline. It is nil when there is none, and an error when a
// Secret of that name exists but is not one ProaCD made, which is never overwritten.
func (s *Server) forgeSecretOf(ctx context.Context, p *gitopsv1alpha1.Pipeline) (*corev1.Secret, error) {
	var secret corev1.Secret
	switch err := s.Client.Get(ctx, types.NamespacedName{Namespace: p.Namespace, Name: p.Name + forgeSecretSuffix}, &secret); {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	case !metav1.IsControlledBy(&secret, p):
		// A pipeline that is not created yet has no UID, so nothing can be controlled by it: any Secret there is foreign.
		return nil, &fieldError{"a Secret named " + secret.Name + " already exists and is not kept by ProaCD: use another name for the pipeline"}
	}
	return &secret, nil
}

// saveForgeSecret writes the token in the Secret of the pipeline, owned by it so that it goes away with it.
func (s *Server) saveForgeSecret(ctx context.Context, p *gitopsv1alpha1.Pipeline, existing *corev1.Secret, token string) error {
	data := map[string][]byte{keyToken: []byte(token)}
	if existing != nil {
		existing.Data = data
		return s.Client.Update(ctx, existing)
	}
	secret := corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: p.Name + forgeSecretSuffix, Namespace: p.Namespace}, Data: data}
	if err := controllerutil.SetControllerReference(p, &secret, s.Client.Scheme()); err != nil {
		return err
	}
	return s.Client.Create(ctx, &secret)
}

func (s *Server) dropForgeSecret(ctx context.Context, p *gitopsv1alpha1.Pipeline) {
	if secret, err := s.forgeSecretOf(ctx, p); err == nil && secret != nil {
		_ = s.Client.Delete(ctx, secret)
	}
}

// forgeSettings is what the pipeline keeps about its token after this request: the one it has, a new one, or none.
// What the client sends in spec.pullRequest is not used, so a token cannot point at another Secret.
func forgeSettings(p *gitopsv1alpha1.Pipeline, in *pipelineBody, token string) *gitopsv1alpha1.PullRequestSettings {
	switch {
	case token != "":
		return &gitopsv1alpha1.PullRequestSettings{SecretRef: &gitopsv1alpha1.SecretReference{Name: p.Name + forgeSecretSuffix}}
	case in.RemovePullRequestToken:
		return nil
	}
	return p.Spec.PullRequest
}

// cleanRelativePath makes a directory of a repository safe to store: relative, with no way out of the checkout.
func cleanRelativePath(p, what string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", nil
	}
	if strings.HasPrefix(p, "/") {
		return "", &fieldError{what + " must be a path inside the repository, without a leading slash"}
	}
	if slices.Contains(strings.Split(p, "/"), "..") {
		return "", &fieldError{what + " cannot leave the repository with .."}
	}
	return strings.TrimSuffix(path.Clean(p), "/"), nil
}

// checkEnvironment validates what the form cannot: the cluster exists and the project lets the environment use it.
func (s *Server) checkEnvironment(ctx context.Context, project *gitopsv1alpha1.Project, spec *gitopsv1alpha1.EnvironmentSpec) error {
	spec.Cluster = strings.TrimSpace(spec.Cluster)
	spec.Namespace = strings.TrimSpace(spec.Namespace)
	if spec.Cluster == "" {
		return &fieldError{"choose the cluster of the environment"}
	}
	if spec.Namespace != "" {
		if errs := validation.IsDNS1123Label(spec.Namespace); len(errs) > 0 {
			return &fieldError{"the namespace must be lowercase letters, digits and dashes: " + errs[0]}
		}
	}
	if !controller.DestinationAllowed(project, spec.Cluster, spec.Namespace) {
		return &fieldError{"the project " + project.Name + " does not allow this cluster and namespace"}
	}
	if spec.Cluster == controller.InClusterName {
		return nil
	}
	var cluster gitopsv1alpha1.Cluster
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: project.Namespace, Name: spec.Cluster}, &cluster); err != nil {
		if apierrors.IsNotFound(err) {
			return &fieldError{"the cluster " + spec.Cluster + " does not exist"}
		}
		return err
	}
	return nil
}

func (s *Server) createEnvironment(w http.ResponseWriter, r *http.Request) {
	var in environmentBody
	if !decode(w, r, &in) {
		return
	}
	ns := r.PathValue("namespace")
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the environment name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	project := s.projectToManage(w, r, ns, in.Spec.Project, "create", whatEnvironments)
	if project == nil {
		return
	}
	if err := s.checkEnvironment(r.Context(), project, &in.Spec); err != nil {
		s.rejected(w, err)
		return
	}
	env := &gitopsv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: ns}, Spec: in.Spec}
	if err := s.Client.Create(r.Context(), env); err != nil {
		failed(w, err, "the environment")
		return
	}
	s.audit(r, "Created Environment", "environment", env.Name, "project", project.Name)
	clean(&env.ObjectMeta)
	writeJSON(w, http.StatusCreated, env)
}

// environmentToManage loads an environment and its project, and answers when the caller may not change it.
func (s *Server) environmentToManage(w http.ResponseWriter, r *http.Request, action string) (*gitopsv1alpha1.Environment, *gitopsv1alpha1.Project) {
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	var env gitopsv1alpha1.Environment
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: name}, &env); err != nil {
		notFoundOrFail(w, err)
		return nil, nil
	}
	project, err := s.getProject(r.Context(), env.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return nil, nil
	}
	if project == nil || !s.holdsSomewhere(identity(r), project, auth.PermView) {
		writeError(w, http.StatusNotFound, "not found")
		return nil, nil
	}
	if !s.Authorizer.Allowed(identity(r), project, auth.PermAdmin) {
		s.deny(w, identity(r), action, ns+"/"+name)
		return nil, nil
	}
	return &env, project
}

func (s *Server) updateEnvironment(w http.ResponseWriter, r *http.Request) {
	var in environmentBody
	if !decode(w, r, &in) {
		return
	}
	env, project := s.environmentToManage(w, r, "change")
	if env == nil {
		return
	}
	if in.Spec.Project != env.Spec.Project {
		writeError(w, http.StatusBadRequest, "an environment cannot move to another project: create it there and delete this one")
		return
	}
	if err := s.checkEnvironment(r.Context(), project, &in.Spec); err != nil {
		s.rejected(w, err)
		return
	}
	env.Spec = in.Spec
	if in.ResourceVersion != "" {
		env.ResourceVersion = in.ResourceVersion
	}
	if err := s.Client.Update(r.Context(), env); err != nil {
		failed(w, err, "the environment")
		return
	}
	s.audit(r, "Updated Environment", "environment", env.Name)
	clean(&env.ObjectMeta)
	writeJSON(w, http.StatusOK, env)
}

func (s *Server) deleteEnvironment(w http.ResponseWriter, r *http.Request) {
	env, _ := s.environmentToManage(w, r, "delete")
	if env == nil {
		return
	}
	var pipelines gitopsv1alpha1.PipelineList
	if err := s.Client.List(r.Context(), &pipelines, client.InNamespace(env.Namespace)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list pipelines")
		return
	}
	for i := range pipelines.Items {
		for _, st := range pipelines.Items[i].Spec.Stages {
			if st.Environment == env.Name {
				writeError(w, http.StatusConflict, "the pipeline "+pipelines.Items[i].Name+" uses this environment: change or delete the pipeline first")
				return
			}
		}
	}
	if err := s.Client.Delete(r.Context(), env); err != nil {
		failed(w, err, "the environment")
		return
	}
	s.audit(r, "Deleted Environment", "environment", env.Name)
	w.WriteHeader(http.StatusNoContent)
}

// checkPipeline validates what the form cannot: the repository and the environments exist, belong to the project and
// are not repeated, and the files and the approval groups are well formed. It normalises the spec.
func (s *Server) checkPipeline(ctx context.Context, project *gitopsv1alpha1.Project, spec *gitopsv1alpha1.PipelineSpec) error {
	spec.Repository = strings.TrimSpace(spec.Repository)
	spec.Branch = strings.TrimSpace(spec.Branch)
	if spec.Repository == "" {
		return &fieldError{"choose the repository where promotions are written"}
	}
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: project.Namespace, Name: spec.Repository}, &repo); err != nil {
		if apierrors.IsNotFound(err) {
			return &fieldError{"the repository " + spec.Repository + " does not exist"}
		}
		return err
	}
	if configrepo.Is(&repo) {
		spec.Branch = configrepo.Branch(&repo)
	}
	allowed := project.DeepCopy()
	configrepo.Allow(allowed, &repo)
	if !controller.RepositoryAllowed(allowed, spec.Repository) {
		return &fieldError{"the project " + project.Name + " does not allow the repository " + spec.Repository}
	}
	for _, st := range spec.Stages {
		if err := configrepo.CheckPath(&repo, project.Name, strings.TrimSpace(st.Path)); err != nil {
			return &fieldError{err.Error()}
		}
	}
	switch spec.Strategy {
	case "", strategyCommit, strategyPullRequest:
	default:
		return &fieldError{"the strategy must be Commit or PullRequest"}
	}
	switch spec.Layout {
	case "", layoutDirectory, layoutFile:
	default:
		return &fieldError{"the layout must be Directory or File"}
	}
	if spec.Layout == layoutFile {
		// A file is copied whole: there are no patterns to keep.
		spec.Files = nil
		if err := checkImages(project, spec); err != nil {
			return err
		}
		return s.checkStages(ctx, project, spec)
	}
	files := make([]string, 0, len(spec.Files))
	for _, f := range spec.Files {
		f = strings.TrimSpace(f)
		if f == "" || slices.Contains(files, f) {
			continue
		}
		if strings.HasPrefix(f, "/") || slices.Contains(strings.Split(f, "/"), "..") {
			return &fieldError{"the file " + f + " must stay inside the directory of each environment"}
		}
		if _, err := path.Match(f, ""); err != nil {
			return &fieldError{"the file pattern " + f + " is not valid"}
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		return &fieldError{"list at least one file to copy between stages, for example image.yaml"}
	}
	spec.Files = files
	if err := checkImages(project, spec); err != nil {
		return err
	}
	return s.checkStages(ctx, project, spec)
}

func (s *Server) checkStages(ctx context.Context, project *gitopsv1alpha1.Project, spec *gitopsv1alpha1.PipelineSpec) error {
	if len(spec.Stages) == 0 {
		return &fieldError{"add at least one stage"}
	}
	names, envs, paths := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i := range spec.Stages {
		st := &spec.Stages[i]
		st.Name, st.Environment = strings.TrimSpace(st.Name), strings.TrimSpace(st.Environment)
		if errs := validation.IsDNS1123Label(st.Name); len(errs) > 0 {
			return &fieldError{"the stage name " + st.Name + " must be lowercase letters, digits and dashes"}
		}
		if names[st.Name] {
			return &fieldError{"the stage " + st.Name + " is repeated"}
		}
		names[st.Name] = true
		if st.Environment == "" {
			return &fieldError{"choose the environment of the stage " + st.Name}
		}
		stagePath, err := cleanRelativePath(st.Path, "the path of the stage "+st.Name)
		if err != nil {
			return err
		}
		if stagePath == "" || stagePath == "." {
			return &fieldError{"enter where the stage " + st.Name + " keeps what is promoted: a folder, or a file with the File layout"}
		}
		if paths[stagePath] {
			return &fieldError{"two stages use the path " + stagePath}
		}
		paths[stagePath] = true
		st.Path = stagePath
		if st.PromoteAfter != nil {
			switch {
			case st.PromoteAfter.Duration < 0:
				return &fieldError{"the wait of the stage " + st.Name + " cannot be negative"}
			case st.PromoteAfter.Duration > 0 && i == 0:
				return &fieldError{"the first stage receives no promotion, so it has no wait"}
			case st.PromoteAfter.Duration == 0:
				st.PromoteAfter = nil
			}
		}
		if envs[st.Environment] {
			return &fieldError{"the environment " + st.Environment + " is used by two stages"}
		}
		envs[st.Environment] = true
		var env gitopsv1alpha1.Environment
		if err := s.Client.Get(ctx, types.NamespacedName{Namespace: controller.ProjectNamespace(project.Name), Name: st.Environment}, &env); err != nil {
			if apierrors.IsNotFound(err) {
				return &fieldError{"the environment " + st.Environment + " does not exist"}
			}
			return err
		}
		if env.Spec.Project != project.Name {
			return &fieldError{"the environment " + st.Environment + " belongs to another project"}
		}
		if st.Approval != nil {
			groups, err := cleanGroups(st.Approval.Groups)
			if err != nil {
				return &fieldError{err.Error()}
			}
			if !st.Approval.Required && len(groups) == 0 {
				st.Approval = nil
			} else {
				st.Approval.Groups = groups
			}
		}
	}
	return nil
}

func (s *Server) createPipeline(w http.ResponseWriter, r *http.Request) {
	var in pipelineBody
	if !decode(w, r, &in) {
		return
	}
	ns := r.PathValue("namespace")
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the pipeline name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	project := s.projectToManage(w, r, ns, in.Spec.Project, "create", whatPipelines)
	if project == nil {
		return
	}
	if err := s.checkPipeline(r.Context(), project, &in.Spec); err != nil {
		s.rejected(w, err)
		return
	}
	token, err := checkForgeToken(in.PullRequestToken)
	if err != nil {
		s.rejected(w, err)
		return
	}
	p := &gitopsv1alpha1.Pipeline{ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: ns}, Spec: in.Spec}
	p.Spec.PullRequest = forgeSettings(&gitopsv1alpha1.Pipeline{ObjectMeta: p.ObjectMeta}, &in, token)
	if token != "" {
		if _, err := s.forgeSecretOf(r.Context(), p); err != nil {
			s.rejected(w, err)
			return
		}
	}
	if err := setImageSecrets(p, nil, &in); err != nil {
		s.rejected(w, err)
		return
	}
	if err := s.checkImageSecrets(r.Context(), p, &in); err != nil {
		s.rejected(w, err)
		return
	}
	if err := s.Client.Create(r.Context(), p); err != nil {
		failed(w, err, "the pipeline")
		return
	}
	if token != "" {
		if err := s.saveForgeSecret(r.Context(), p, nil, token); err != nil {
			_ = s.Client.Delete(r.Context(), p)
			writeError(w, http.StatusInternalServerError, "could not keep the token, so the pipeline was not created")
			return
		}
	}
	if err := s.saveImageSecrets(r.Context(), p, nil, &in); err != nil {
		s.dropForgeSecret(r.Context(), p)
		_ = s.Client.Delete(r.Context(), p)
		writeError(w, http.StatusInternalServerError, "could not keep the registry credential, so the pipeline was not created")
		return
	}
	s.audit(r, "Created Pipeline", "pipeline", p.Name, "project", project.Name)
	clean(&p.ObjectMeta)
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) pipelineToManage(w http.ResponseWriter, r *http.Request, action string) (*gitopsv1alpha1.Pipeline, *gitopsv1alpha1.Project) {
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	var p gitopsv1alpha1.Pipeline
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: name}, &p); err != nil {
		notFoundOrFail(w, err)
		return nil, nil
	}
	project, err := s.getProject(r.Context(), p.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return nil, nil
	}
	if project == nil || !s.holdsSomewhere(identity(r), project, auth.PermView) {
		writeError(w, http.StatusNotFound, "not found")
		return nil, nil
	}
	if !s.Authorizer.Allowed(identity(r), project, auth.PermAdmin) {
		s.deny(w, identity(r), action, ns+"/"+name)
		return nil, nil
	}
	return &p, project
}

func (s *Server) updatePipeline(w http.ResponseWriter, r *http.Request) {
	var in pipelineBody
	if !decode(w, r, &in) {
		return
	}
	p, project := s.pipelineToManage(w, r, "change")
	if p == nil {
		return
	}
	if in.Spec.Project != p.Spec.Project {
		writeError(w, http.StatusBadRequest, "a pipeline cannot move to another project: create it there and delete this one")
		return
	}
	if err := s.checkPipeline(r.Context(), project, &in.Spec); err != nil {
		s.rejected(w, err)
		return
	}
	token, err := checkForgeToken(in.PullRequestToken)
	if err != nil {
		s.rejected(w, err)
		return
	}
	var secret *corev1.Secret
	if token != "" {
		if secret, err = s.forgeSecretOf(r.Context(), p); err != nil {
			s.rejected(w, err)
			return
		}
	}
	in.Spec.PullRequest = forgeSettings(p, &in, token)
	oldImages := p.Spec.Images
	p.Spec = in.Spec
	if err := setImageSecrets(p, oldImages, &in); err != nil {
		s.rejected(w, err)
		return
	}
	if err := s.checkImageSecrets(r.Context(), p, &in); err != nil {
		s.rejected(w, err)
		return
	}
	if in.ResourceVersion != "" {
		p.ResourceVersion = in.ResourceVersion
	}
	if err := s.Client.Update(r.Context(), p); err != nil {
		failed(w, err, "the pipeline")
		return
	}
	switch {
	case token != "":
		if err := s.saveForgeSecret(r.Context(), p, secret, token); err != nil {
			writeError(w, http.StatusInternalServerError, "the pipeline was saved, but the token could not be kept")
			return
		}
	case in.RemovePullRequestToken:
		s.dropForgeSecret(r.Context(), p)
	}
	if err := s.saveImageSecrets(r.Context(), p, oldImages, &in); err != nil {
		writeError(w, http.StatusInternalServerError, "the pipeline was saved, but the registry credential could not be kept")
		return
	}
	s.audit(r, "Updated Pipeline", "pipeline", p.Name)
	clean(&p.ObjectMeta)
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) deletePipeline(w http.ResponseWriter, r *http.Request) {
	p, _ := s.pipelineToManage(w, r, "delete")
	if p == nil {
		return
	}
	if err := s.Client.Delete(r.Context(), p); err != nil {
		failed(w, err, "the pipeline")
		return
	}
	s.dropForgeSecret(r.Context(), p)
	// Without images, saving drops the credentials that were kept.
	gone := p.DeepCopy()
	gone.Spec.Images = nil
	_ = s.saveImageSecrets(r.Context(), gone, p.Spec.Images, &pipelineBody{})
	s.audit(r, "Deleted Pipeline", "pipeline", p.Name)
	w.WriteHeader(http.StatusNoContent)
}
