package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/tree"
)

const (
	keyItems = "items"
	// treeTimeout bounds the reading of a whole cluster for one tree.
	treeTimeout = 20 * time.Second
)

// clean drops what a UI never needs and a user should not have to see.
func clean(m *metav1.ObjectMeta) {
	m.ManagedFields = nil
	delete(m.Annotations, "kubectl.kubernetes.io/last-applied-configuration")
}

// projectsByKey loads every project once, by namespace and name.
func (s *Server) projectsByKey(r *http.Request) (map[client.ObjectKey]*gitopsv1alpha1.Project, error) {
	var list gitopsv1alpha1.ProjectList
	if err := s.Client.List(r.Context(), &list); err != nil {
		return nil, err
	}
	out := make(map[client.ObjectKey]*gitopsv1alpha1.Project, len(list.Items))
	for i := range list.Items {
		out[client.ObjectKeyFromObject(&list.Items[i])] = &list.Items[i]
	}
	return out, nil
}

// canView says whether the caller may see an application.
func (s *Server) canView(id auth.Identity, project *gitopsv1alpha1.Project, app *gitopsv1alpha1.Application, envs []gitopsv1alpha1.Environment) bool {
	var names []string
	for _, e := range envs {
		if e.Namespace == app.Namespace && e.Spec.Project == app.Spec.Project &&
			e.Spec.Cluster == app.Spec.Destination.Cluster && e.Spec.Namespace == app.Spec.Destination.Namespace {
			names = append(names, e.Name)
		}
	}
	return s.Authorizer.Allowed(id, project, auth.PermView, names...)
}

func (s *Server) listApplications(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	ctx := r.Context()
	projects, err := s.projectsByKey(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list projects")
		return
	}
	var apps gitopsv1alpha1.ApplicationList
	var envs gitopsv1alpha1.EnvironmentList
	if err := s.Client.List(ctx, &apps); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list applications")
		return
	}
	if err := s.Client.List(ctx, &envs); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list environments")
		return
	}
	items := []gitopsv1alpha1.Application{}
	for i := range apps.Items {
		app := &apps.Items[i]
		project := projects[s.projectKey(app.Spec.Project)]
		if !s.canView(id, project, app, envs.Items) {
			continue
		}
		clean(&app.ObjectMeta)
		items = append(items, *app)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}

// visibleApplication reads the application of the request, and answers 404 when it is missing or the
// caller may not view it (the same answer, so names are not revealed). It returns nil after answering.
func (s *Server) visibleApplication(w http.ResponseWriter, r *http.Request) *gitopsv1alpha1.Application {
	id := identity(r)
	ctx := r.Context()
	var app gitopsv1alpha1.Application
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &app); err != nil {
		notFoundOrFail(w, err)
		return nil
	}
	project, err := s.getProject(ctx, app.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return nil
	}
	var envs gitopsv1alpha1.EnvironmentList
	if err := s.Client.List(ctx, &envs, client.InNamespace(app.Namespace)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the environments")
		return nil
	}
	if !s.canView(id, project, &app, envs.Items) {
		writeError(w, http.StatusNotFound, "not found")
		return nil
	}
	return &app
}

func (s *Server) getApplication(w http.ResponseWriter, r *http.Request) {
	app := s.visibleApplication(w, r)
	if app == nil {
		return
	}
	clean(&app.ObjectMeta)
	writeJSON(w, http.StatusOK, app)
}

// applicationTarget finds the cluster of an application the caller may see. It answers the error itself
// and returns nil when it cannot.
func (s *Server) applicationTarget(w http.ResponseWriter, r *http.Request) (*gitopsv1alpha1.Application, *controller.TargetCluster) {
	app := s.visibleApplication(w, r)
	if app == nil {
		return nil, nil
	}
	if s.Clusters == nil {
		writeError(w, http.StatusNotImplemented, "this hub cannot read the clusters of applications")
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), treeTimeout)
	defer cancel()
	target, err := s.Clusters.Resolve(ctx, controller.HubNamespace, app.Spec.Destination.Cluster)
	if err != nil {
		writeError(w, http.StatusBadGateway, "the cluster is not reachable: "+err.Error())
		return nil, nil
	}
	return app, target
}

// applicationTree answers with what the application runs in its cluster, read live.
func (s *Server) applicationTree(w http.ResponseWriter, r *http.Request) {
	app, target := s.applicationTarget(w, r)
	if app == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), treeTimeout)
	defer cancel()
	nodes, err := tree.Build(ctx, target, app.Status.Resources)
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not read the cluster: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

// applicationResource answers with the YAML of one object of the application, as it is in the cluster.
// The object is named by the query (group, version, kind, namespace, name) and must be in the
// application's tree: this is not a way to read the rest of the cluster.
func (s *Server) applicationResource(w http.ResponseWriter, r *http.Request) {
	app, target := s.applicationTarget(w, r)
	if app == nil {
		return
	}
	q := r.URL.Query()
	ref := gitopsv1alpha1.ResourceRef{Group: q.Get("group"), Version: q.Get("version"), Kind: q.Get("kind"), Namespace: q.Get("namespace"), Name: q.Get("name")}
	if ref.Version == "" || ref.Kind == "" || ref.Name == "" {
		writeError(w, http.StatusBadRequest, "version, kind and name are required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), treeTimeout)
	defer cancel()
	out, err := tree.Manifest(ctx, target, app.Status.Resources, ref)
	switch {
	case errors.Is(err, tree.ErrNotInTree), errors.Is(err, tree.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeError(w, http.StatusBadGateway, "could not read the cluster: "+err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]string{"yaml": string(out)})
	}
}

func (s *Server) listPipelines(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	projects, err := s.projectsByKey(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list projects")
		return
	}
	var list gitopsv1alpha1.PipelineList
	if err := s.Client.List(r.Context(), &list); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list pipelines")
		return
	}
	items := []gitopsv1alpha1.Pipeline{}
	for i := range list.Items {
		p := &list.Items[i]
		if !s.holdsSomewhere(id, projects[s.projectKey(p.Spec.Project)], auth.PermView) {
			continue
		}
		clean(&p.ObjectMeta)
		items = append(items, *p)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}

func (s *Server) getPipeline(w http.ResponseWriter, r *http.Request) {
	var p gitopsv1alpha1.Pipeline
	if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &p); err != nil {
		notFoundOrFail(w, err)
		return
	}
	project, err := s.getProject(r.Context(), p.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	if !s.holdsSomewhere(identity(r), project, auth.PermView) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	clean(&p.ObjectMeta)
	writeJSON(w, http.StatusOK, p)
}

// listClusters shows the registered clusters to anyone who can see a project.
// Cluster specs hold only names, never credentials.
func (s *Server) listClusters(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	if !s.Authorizer.IsAdmin(id) {
		projects, err := s.projectsByKey(r)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list projects")
			return
		}
		seen := false
		for _, p := range projects {
			if s.holdsSomewhere(id, p, auth.PermView) {
				seen = true
				break
			}
		}
		if !seen {
			writeJSON(w, http.StatusOK, map[string]any{keyItems: []any{}})
			return
		}
	}
	var list gitopsv1alpha1.ClusterList
	if err := s.Client.List(r.Context(), &list); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list clusters")
		return
	}
	items := slices.Clone(list.Items)
	for i := range items {
		clean(&items[i].ObjectMeta)
	}
	// The cluster the hub runs in has no Cluster object, but applications deploy to it all the same.
	if !slices.ContainsFunc(items, func(c gitopsv1alpha1.Cluster) bool { return c.Name == controller.InClusterName }) {
		hubCluster := gitopsv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: controller.InClusterName, Namespace: s.Namespace}}
		hubCluster.Spec.DisplayName = "Hub cluster"
		hubCluster.Status.Connected = true
		items = append([]gitopsv1alpha1.Cluster{hubCluster}, items...)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyItems: s.withAddons(r.Context(), items)})
}

// listUsers shows the users of the hub to its administrators. Passwords are never part of the answer:
// only the name of the Secret that holds each one.
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	if !s.Authorizer.IsAdmin(identity(r)) {
		writeError(w, http.StatusForbidden, "only administrators can list users")
		return
	}
	var list gitopsv1alpha1.UserList
	if err := s.Client.List(r.Context(), &list, client.InNamespace(s.Namespace)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list users")
		return
	}
	type user struct {
		Name           string   `json:"name"`
		DisplayName    string   `json:"displayName,omitempty"`
		Email          string   `json:"email,omitempty"`
		Groups         []string `json:"groups"`
		Disabled       bool     `json:"disabled"`
		Ready          bool     `json:"ready"`
		Message        string   `json:"message,omitempty"`
		PasswordSecret string   `json:"passwordSecret,omitempty"`
		OwnSecret      bool     `json:"ownSecret"`
	}
	items := make([]user, 0, len(list.Items))
	for _, u := range list.Items {
		item := user{
			Name: u.Name, DisplayName: u.Spec.DisplayName, Email: u.Spec.Email, Groups: slices.Clone(u.Spec.Groups),
			Disabled: u.Spec.Disabled, PasswordSecret: u.Status.PasswordSecret, OwnSecret: u.Spec.PasswordSecretRef != nil,
		}
		if item.Groups == nil {
			item.Groups = []string{}
		}
		if c := meta.FindStatusCondition(u.Status.Conditions, controller.ConditionReady); c != nil {
			item.Ready, item.Message = c.Status == metav1.ConditionTrue, c.Message
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b user) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}

// listProjects returns the projects the caller can see. Who holds which role is
// shown only to project administrators: it names groups, and that is theirs to manage.
func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	var list gitopsv1alpha1.ProjectList
	if err := s.Client.List(r.Context(), &list); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list projects")
		return
	}
	items := []gitopsv1alpha1.Project{}
	for i := range list.Items {
		p := &list.Items[i]
		if !s.holdsSomewhere(id, p, auth.PermView) {
			continue
		}
		if !s.holdsSomewhere(id, p, auth.PermAdmin) {
			p.Spec.Roles = nil
		}
		clean(&p.ObjectMeta)
		items = append(items, *p)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}
