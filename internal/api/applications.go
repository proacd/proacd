package api

import (
	"context"
	"net/http"
	"path"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/render"
)

type applicationBody struct {
	Name            string                         `json:"name,omitempty"`
	Spec            gitopsv1alpha1.ApplicationSpec `json:"spec"`
	ResourceVersion string                         `json:"resourceVersion,omitempty"`
}

// projectToAdminister finds the project of an application and answers when the caller may not manage
// applications in it: a project the caller cannot view does not exist for them.
func (s *Server) projectToAdminister(w http.ResponseWriter, r *http.Request, namespace, name, action string) *gitopsv1alpha1.Project {
	return s.projectToManage(w, r, namespace, name, action, "applications")
}

// projectToManage is projectToAdminister for any kind of thing a project holds: what names it in the refusal.
func (s *Server) projectToManage(w http.ResponseWriter, r *http.Request, namespace, name, action, what string) *gitopsv1alpha1.Project {
	id := identity(r)
	project, err := s.getProject(r.Context(), name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return nil
	}
	if project == nil || !s.holdsSomewhere(id, project, auth.PermView) {
		writeError(w, http.StatusBadRequest, "the project "+name+" does not exist")
		return nil
	}
	if !s.Authorizer.Allowed(id, project, auth.PermAdmin) {
		s.deny(w, id, action+" "+what+" in", project.Name)
		return nil
	}
	if want := controller.ProjectNamespace(project.Name); namespace != want {
		writeError(w, http.StatusBadRequest, what+" of the project "+project.Name+" live in the namespace "+want)
		return nil
	}
	// The project made its namespace when it was created; this is for the one made with kubectl.
	if err := controller.EnsureProjectNamespace(r.Context(), s.Client, project.Name); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil
	}
	return project
}

// checkApplication validates what the form of the UI cannot: that the repository and the cluster exist
// and that the project lets the application use them.
func (s *Server) checkApplication(ctx context.Context, project *gitopsv1alpha1.Project, spec *gitopsv1alpha1.ApplicationSpec) error {
	spec.Source.Repository = strings.TrimSpace(spec.Source.Repository)
	spec.Source.Path = strings.TrimSpace(spec.Source.Path)
	spec.Source.TargetRevision = strings.TrimSpace(spec.Source.TargetRevision)
	if err := checkRendering(&spec.Source); err != nil {
		return err
	}
	spec.Environment = strings.TrimSpace(spec.Environment)
	if spec.Environment != "" {
		// The environment says where to deploy: what came in the destination is not used.
		var env gitopsv1alpha1.Environment
		if err := s.Client.Get(ctx, types.NamespacedName{Namespace: controller.ProjectNamespace(project.Name), Name: spec.Environment}, &env); err != nil {
			if apierrors.IsNotFound(err) {
				return &fieldError{"the environment " + spec.Environment + " does not exist"}
			}
			return err
		}
		if env.Spec.Project != project.Name {
			return &fieldError{"the environment " + spec.Environment + " belongs to another project"}
		}
		spec.Destination = gitopsv1alpha1.ApplicationDestination{Cluster: env.Spec.Cluster, Namespace: env.Spec.Namespace}
	}
	spec.Destination.Cluster = strings.TrimSpace(spec.Destination.Cluster)
	spec.Destination.Namespace = strings.TrimSpace(spec.Destination.Namespace)
	if spec.Source.Repository == "" || (spec.Destination.Cluster == "" && spec.Environment == "") {
		return &fieldError{"choose the repository and the environment or the cluster of the application"}
	}
	if spec.Destination.Cluster == "" {
		return &fieldError{"the environment " + spec.Environment + " has no cluster"}
	}
	if spec.Destination.Namespace != "" {
		if errs := validation.IsDNS1123Label(spec.Destination.Namespace); len(errs) > 0 {
			return &fieldError{"the namespace must be lowercase letters, digits and dashes: " + errs[0]}
		}
	}
	var repo gitopsv1alpha1.Repository
	repoErr := s.Client.Get(ctx, types.NamespacedName{Namespace: project.Namespace, Name: spec.Source.Repository}, &repo)
	if repoErr != nil && !apierrors.IsNotFound(repoErr) {
		return repoErr
	}
	if repoErr == nil {
		// The configuration repository is open to every project, each in its own folder.
		project = project.DeepCopy()
		configrepo.Allow(project, &repo)
	}
	if err := controller.CheckProject(project, *spec); err != nil {
		return &fieldError{err.Error()}
	}
	if repoErr != nil {
		return &fieldError{"the repository " + spec.Source.Repository + " does not exist"}
	}
	if err := configrepo.CheckPath(&repo, project.Name, spec.Source.Path); err != nil {
		return &fieldError{err.Error()}
	}
	if spec.Destination.Cluster == controller.InClusterName {
		// The cluster the hub runs in is always there, with no Cluster object.
		return nil
	}
	var cluster gitopsv1alpha1.Cluster
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: project.Namespace, Name: spec.Destination.Cluster}, &cluster); err != nil {
		if apierrors.IsNotFound(err) {
			return &fieldError{"the cluster " + spec.Destination.Cluster + " does not exist"}
		}
		return err
	}
	return nil
}

// fieldError is a mistake of the caller, as opposed to a failure of the hub.
type fieldError struct{ msg string }

func (e *fieldError) Error() string { return e.msg }

func (s *Server) rejected(w http.ResponseWriter, err error) {
	if fe, ok := err.(*fieldError); ok { //nolint:errorlint // fieldError is only ever returned as is
		writeError(w, http.StatusBadRequest, fe.msg)
		return
	}
	writeError(w, http.StatusInternalServerError, "could not check the application")
}

func (s *Server) createApplication(w http.ResponseWriter, r *http.Request) {
	var in applicationBody
	if !decode(w, r, &in) {
		return
	}
	ns := r.PathValue("namespace")
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the application name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	project := s.projectToAdminister(w, r, ns, in.Spec.Project, "create")
	if project == nil {
		return
	}
	if err := s.checkApplication(r.Context(), project, &in.Spec); err != nil {
		s.rejected(w, err)
		return
	}
	app := &gitopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: ns}, Spec: in.Spec}
	if err := s.Client.Create(r.Context(), app); err != nil {
		failed(w, err, "the application")
		return
	}
	s.audit(r, "Created Application", "application", app.Name, "project", project.Name)
	clean(&app.ObjectMeta)
	writeJSON(w, http.StatusCreated, app)
}

func (s *Server) updateApplication(w http.ResponseWriter, r *http.Request) {
	var in applicationBody
	if !decode(w, r, &in) {
		return
	}
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	var app gitopsv1alpha1.Application
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: name}, &app); err != nil {
		notFoundOrFail(w, err)
		return
	}
	project, err := s.getProject(r.Context(), app.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	// An application the caller cannot even view is not shown to exist.
	if project == nil || !s.holdsSomewhere(identity(r), project, auth.PermView) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !s.Authorizer.Allowed(identity(r), project, auth.PermAdmin) {
		s.deny(w, identity(r), "change", ns+"/"+name)
		return
	}
	if in.Spec.Project != app.Spec.Project {
		// Moving an application to another project would hand it the rights of that project.
		writeError(w, http.StatusBadRequest, "an application cannot move to another project: create it there and delete this one")
		return
	}
	if err := s.checkApplication(r.Context(), project, &in.Spec); err != nil {
		s.rejected(w, err)
		return
	}
	// Pausing has its own action and permission: editing an application does not resume it.
	in.Spec.Paused = app.Spec.Paused
	app.Spec = in.Spec
	if in.ResourceVersion != "" {
		app.ResourceVersion = in.ResourceVersion
	}
	if err := s.Client.Update(r.Context(), &app); err != nil {
		failed(w, err, "the application")
		return
	}
	s.audit(r, "Updated Application", "application", name)
	clean(&app.ObjectMeta)
	writeJSON(w, http.StatusOK, &app)
}

func (s *Server) deleteApplication(w http.ResponseWriter, r *http.Request) {
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	var app gitopsv1alpha1.Application
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: name}, &app); err != nil {
		notFoundOrFail(w, err)
		return
	}
	project, err := s.getProject(r.Context(), app.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	if project == nil || !s.holdsSomewhere(identity(r), project, auth.PermView) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !s.Authorizer.Allowed(identity(r), project, auth.PermAdmin) {
		s.deny(w, identity(r), "delete", ns+"/"+name)
		return
	}
	if err := s.Client.Delete(r.Context(), &app); err != nil {
		failed(w, err, "the application")
		return
	}
	s.audit(r, "Deleted Application", "application", name, "deletionPolicy", app.Spec.DeletionPolicy)
	w.WriteHeader(http.StatusNoContent)
}

// checkRendering cleans how the manifests are made: the renderer, and the Helm options, which only
// mean something to Helm.
func checkRendering(src *gitopsv1alpha1.ApplicationSource) error {
	switch src.Type {
	case "", render.TypeDirectory, render.TypeKustomize, render.TypeHelm:
	default:
		return &fieldError{"the way to apply must be Directory, Kustomize or Helm"}
	}
	if src.Type != render.TypeHelm && (src.Type != "" || src.Helm == nil) {
		src.Helm = nil
		return nil
	}
	if src.Helm == nil {
		return nil
	}
	src.Helm.ReleaseName = strings.TrimSpace(src.Helm.ReleaseName)
	if src.Helm.ReleaseName != "" {
		if len(src.Helm.ReleaseName) > 53 {
			return &fieldError{"the release name can have at most 53 characters"}
		}
		if errs := validation.IsDNS1123Label(src.Helm.ReleaseName); len(errs) > 0 {
			return &fieldError{"the release name must be lowercase letters, digits and dashes: " + errs[0]}
		}
	}
	files := make([]string, 0, len(src.Helm.ValueFiles))
	for _, f := range src.Helm.ValueFiles {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if clean := path.Clean(f); path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
			return &fieldError{"the values file " + f + " must be inside the folder of the application"}
		}
		files = append(files, f)
	}
	src.Helm.ValueFiles = files
	if src.Helm.ReleaseName == "" && len(files) == 0 {
		src.Helm = nil
	}
	return nil
}
