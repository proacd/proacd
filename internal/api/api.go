// Package api is the REST API of the hub. Every call is made by a user who
// proved their identity with an OIDC token or with a user name and password,
// and is checked against the roles of the project the call touches.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/notify"
)

const (
	keyName     = "name"
	jsonType    = "application/json"
	maxBody     = 1 << 20
	fieldAdmin  = "admin"
	keyToken    = "token"
	keyPassword = "password"
)

// Server serves the REST API.
type Server struct {
	Client     client.Client
	Verifier   auth.Verifier
	Authorizer auth.Authorizer

	// OIDCIssuer and OIDCClientID are handed to the UI and the CLI so they can sign users in.
	OIDCIssuer   string
	OIDCClientID string
	// Namespace is where the hub lives: its Users, and what the interface creates (projects, repositories).
	Namespace string
	// AgentPublicURL is the address agents of other clusters reach the hub at, when it is known.
	AgentPublicURL string
	// AgentImage is the image of the agent in the install manifest. Empty keeps the one of the manifest.
	// AgentChartVersion is the version of the chart of the agent offered to new clusters. Empty is the latest.
	// Tagger and Images create the release tag of an approval; nil uses Git and the registries.
	Tagger Tagger
	Images ImageReader
	// Notifier delivers test messages; nil uses the real services.
	Notifier          *notify.Sender
	AgentChartVersion string
	AgentImage        string
	// Clusters, when set, lets the API read the live resources of applications.
	Clusters controller.ClusterResolver
	// Local, when set, lets the User resources of the hub sign in with a password.
	Local  *auth.Local
	addons addonCache
	// Git reads and writes the configuration repository. The default talks to the real one.
	Git GitClient
	// configWrites queues the commits to the configuration repository.
	configWrites sync.Mutex
	// UI, when set, is served at "/". Unknown paths answer with index.html.
	UI fs.FS
}

type ctxKey struct{}

// Handler returns the HTTP handler of the API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/me", s.me)
	mux.HandleFunc("GET /api/v1/applications", s.listApplications)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/applications/{name}", s.getApplication)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/applications/{name}/tree", s.applicationTree)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/applications/{name}/resource", s.applicationResource)
	mux.HandleFunc("GET /api/v1/pipelines", s.listPipelines)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/pipelines/{name}", s.getPipeline)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/pipelines/{name}/stages/{stage}/changes", s.pipelineChanges)
	mux.HandleFunc("GET /api/v1/clusters", s.listClusters)
	mux.HandleFunc("POST /api/v1/clusters", s.createCluster)
	mux.HandleFunc("GET /api/v1/clusters/{name}/agent", s.agentManifest)
	mux.HandleFunc("POST /api/v1/clusters/{name}/addons/external-secrets", s.enableExternalSecrets)
	mux.HandleFunc("DELETE /api/v1/clusters/{name}/addons/external-secrets", s.disableExternalSecrets)
	mux.HandleFunc("GET /api/v1/projects", s.listProjects)
	mux.HandleFunc("GET /api/v1/users", s.listUsers)
	mux.HandleFunc("POST /api/v1/users", s.createUser)
	mux.HandleFunc("PUT /api/v1/users/{name}", s.updateUser)
	mux.HandleFunc("DELETE /api/v1/users/{name}", s.deleteUser)
	mux.HandleFunc("POST /api/v1/users/{name}/password", s.resetPassword)
	mux.HandleFunc("GET /api/v1/environments", s.listEnvironments)
	mux.HandleFunc("GET /api/v1/groups", s.listGroups)
	mux.HandleFunc("PUT /api/v1/groups/{name}", s.putGroup)
	mux.HandleFunc("DELETE /api/v1/groups/{name}", s.deleteGroup)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/projects", s.createProject)
	mux.HandleFunc("PUT /api/v1/namespaces/{namespace}/projects/{name}", s.updateProject)
	mux.HandleFunc("DELETE /api/v1/namespaces/{namespace}/projects/{name}", s.deleteProject)
	mux.HandleFunc("GET /api/v1/repositories", s.listRepositories)
	mux.HandleFunc("GET /api/v1/notification-channels", s.listChannels)
	mux.HandleFunc("POST /api/v1/notification-channels", s.createChannel)
	mux.HandleFunc("PUT /api/v1/notification-channels/{name}", s.updateChannel)
	mux.HandleFunc("DELETE /api/v1/notification-channels/{name}", s.deleteChannel)
	mux.HandleFunc("POST /api/v1/notification-channels/{name}/test", s.testChannel)
	mux.HandleFunc("PUT /api/v1/namespaces/{namespace}/projects/{name}/notifications", s.updateProjectNotifications)
	mux.HandleFunc("GET /api/v1/ssh-keys", s.listSSHKeys)
	mux.HandleFunc("POST /api/v1/ssh-keys", s.createSSHKey)
	mux.HandleFunc("PUT /api/v1/ssh-keys/{name}", s.updateSSHKey)
	mux.HandleFunc("DELETE /api/v1/ssh-keys/{name}", s.deleteSSHKey)
	mux.HandleFunc("GET /api/v1/registries", s.listRegistries)
	mux.HandleFunc("POST /api/v1/registries", s.createRegistry)
	mux.HandleFunc("PUT /api/v1/registries/{name}", s.updateRegistry)
	mux.HandleFunc("DELETE /api/v1/registries/{name}", s.deleteRegistry)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/repositories", s.createRepository)
	mux.HandleFunc("PUT /api/v1/namespaces/{namespace}/repositories/{name}", s.updateRepository)
	mux.HandleFunc("DELETE /api/v1/namespaces/{namespace}/repositories/{name}", s.deleteRepository)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/repositories/{name}/webhook", s.createWebhook)
	mux.HandleFunc("DELETE /api/v1/namespaces/{namespace}/repositories/{name}/webhook", s.deleteWebhook)
	mux.HandleFunc("GET /api/v1/config-repository", s.getConfigRepository)
	mux.HandleFunc("POST /api/v1/config-repository", s.connectConfigRepository)
	mux.HandleFunc("POST /api/v1/config-repository/applications", s.createManagedApplication)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/applications/{name}/values", s.getValues)
	mux.HandleFunc("PUT /api/v1/namespaces/{namespace}/applications/{name}/values", s.putValues)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/applications/{name}/environments", s.addApplicationEnvironment)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/applications", s.createApplication)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/environments", s.createEnvironment)
	mux.HandleFunc("PUT /api/v1/namespaces/{namespace}/environments/{name}", s.updateEnvironment)
	mux.HandleFunc("DELETE /api/v1/namespaces/{namespace}/environments/{name}", s.deleteEnvironment)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/pipelines", s.createPipeline)
	mux.HandleFunc("PUT /api/v1/namespaces/{namespace}/pipelines/{name}", s.updatePipeline)
	mux.HandleFunc("DELETE /api/v1/namespaces/{namespace}/pipelines/{name}", s.deletePipeline)
	mux.HandleFunc("PUT /api/v1/namespaces/{namespace}/applications/{name}", s.updateApplication)
	mux.HandleFunc("DELETE /api/v1/namespaces/{namespace}/applications/{name}", s.deleteApplication)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/applications/{name}/sync", s.sync)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/applications/{name}/rollback", s.rollback)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/applications/{name}/pause", s.pauseApplication)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/pipelines/{name}/stages/{stage}/release", s.pipelineRelease)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/pipelines/{name}/stages/{stage}/approve", s.approve)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/pipelines/{name}/stages/{stage}/promote", s.promoteNow)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/pipelines/{name}/pause", s.pause)
	mux.HandleFunc("GET /api/v1/namespaces/{namespace}/pipelines/{name}/deploy-webhook", s.getDeployWebhook)
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/pipelines/{name}/deploy-webhook", s.createDeployWebhook)
	mux.HandleFunc("DELETE /api/v1/namespaces/{namespace}/pipelines/{name}/deploy-webhook", s.deleteDeployWebhook)

	root := http.NewServeMux()
	root.HandleFunc("GET /api/v1/config", s.config)
	root.HandleFunc("POST /api/v1/login", s.login)
	// The Git hosts have no session: what they send is checked against the secret of the webhook.
	root.HandleFunc("POST "+webhookPathPrefix+"{namespace}/{name}", s.receiveWebhook)
	// Neither has a CI: the token of the pipeline is all it may use.
	root.HandleFunc("POST "+deployPathPrefix+"{namespace}/{name}", s.receiveDeploy)
	root.Handle("/api/", s.authenticate(mux))
	if s.UI != nil {
		root.Handle("/", spa(s.UI))
	}
	return securityHeaders(root)
}

// config tells clients how to sign in. It holds nothing secret.
func (s *Server) config(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer": s.OIDCIssuer, "clientId": s.OIDCClientID, "passwordLogin": s.Local != nil,
	})
}

// login starts a session for a User of the hub. It is the only call that needs no token.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.Local == nil {
		writeError(w, http.StatusNotFound, "signing in with a password is not enabled")
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != jsonType {
		writeError(w, http.StatusUnsupportedMediaType, "send the user name and password as JSON")
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || in.Username == "" || in.Password == "" {
		writeError(w, http.StatusBadRequest, "a user name and a password are required")
		return
	}
	session, err := s.Local.Login(r.Context(), in.Username, in.Password)
	var throttled *auth.ThrottledError
	switch {
	case errors.As(err, &throttled):
		w.Header().Set("Retry-After", strconv.Itoa(int(throttled.RetryAfter.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, throttled.Error())
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not sign in")
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			keyToken: session.Token, "expiresAt": session.ExpiresAt, "subject": session.Identity.Subject,
			keyName: session.Identity.Name, "email": session.Identity.Email,
		})
	}
}

// securityHeaders keeps browsers from sniffing, framing or caching API answers.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		} else {
			h.Set("Content-Security-Policy",
				"default-src 'self'; connect-src 'self' https: http:; img-src 'self' data: https:; font-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		}
		next.ServeHTTP(w, r)
	})
}

// spa serves the files of the UI and falls back to index.html for client side routes.
func spa(files fs.FS) http.Handler {
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if info, err := fs.Stat(files, name); err != nil || info.IsDir() {
			r.URL.Path = "/"
		}
		fileServer.ServeHTTP(w, r)
	})
}

// authenticate rejects every call that does not carry a valid token.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || raw == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="proacd"`)
			writeError(w, http.StatusUnauthorized, "a bearer token is required")
			return
		}
		id, err := s.Verifier.Verify(r.Context(), raw)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="proacd", error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, "the token is not valid")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, id)))
	})
}

func identity(r *http.Request) auth.Identity {
	id, _ := r.Context().Value(ctxKey{}).(auth.Identity)
	return id
}

// me describes the caller and what they may do in each project.
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	var projects gitopsv1alpha1.ProjectList
	if err := s.Client.List(r.Context(), &projects); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list projects")
		return
	}
	type projectAccess struct {
		Namespace   string                         `json:"namespace"`
		Name        string                         `json:"name"`
		Permissions []string                       `json:"permissions"`
		Display     *gitopsv1alpha1.ProjectDisplay `json:"display,omitempty"`
	}
	access := []projectAccess{}
	for i := range projects.Items {
		p := &projects.Items[i]
		var perms []string
		for _, perm := range auth.Permissions {
			// Environment limited roles are listed too: the question here is
			// "does this user hold the permission somewhere in the project".
			if s.holdsSomewhere(id, p, perm) {
				perms = append(perms, perm)
			}
		}
		if len(perms) > 0 {
			access = append(access, projectAccess{Namespace: p.Namespace, Name: p.Name, Permissions: perms, Display: p.Spec.Display})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"identity": id, fieldAdmin: s.Authorizer.IsAdmin(id), "projects": access, "hubNamespace": s.Namespace, "projectNamespacePrefix": controller.ProjectNamespacePrefix,
	})
}

func (s *Server) holdsSomewhere(id auth.Identity, p *gitopsv1alpha1.Project, perm string) bool {
	if s.Authorizer.IsAdmin(id) {
		return true
	}
	if p == nil {
		return false
	}
	for _, role := range p.Spec.Roles {
		one := &gitopsv1alpha1.Project{Spec: gitopsv1alpha1.ProjectSpec{Roles: []gitopsv1alpha1.ProjectRole{
			{Groups: role.Groups, Permissions: role.Permissions, Environments: role.Environments},
		}}}
		// A role without environments answers for the whole project; a limited
		// one answers for the environments it names.
		if len(role.Environments) == 0 && s.Authorizer.Allowed(id, one, perm) {
			return true
		}
		if len(role.Environments) > 0 && s.Authorizer.Allowed(id, one, perm, role.Environments...) {
			return true
		}
	}
	return false
}

// projectKey is where a project is kept: Projects are shared by the whole hub, so they live in its
// namespace, while what a project holds lives in a namespace of its own.
func (s *Server) projectKey(name string) client.ObjectKey {
	return client.ObjectKey{Namespace: s.Namespace, Name: name}
}

// getProject loads the project of a namespaced resource. A missing project
// is not an error for global admins only; for everyone else it means no access.
func (s *Server) getProject(ctx context.Context, name string) (*gitopsv1alpha1.Project, error) {
	var p gitopsv1alpha1.Project
	if err := s.Client.Get(ctx, s.projectKey(name), &p); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

// environmentsOf returns the names of the environments an application deploys to.
func (s *Server) environmentsOf(ctx context.Context, app *gitopsv1alpha1.Application) ([]string, error) {
	var envs gitopsv1alpha1.EnvironmentList
	if err := s.Client.List(ctx, &envs, client.InNamespace(app.Namespace)); err != nil {
		return nil, err
	}
	var out []string
	for _, e := range envs.Items {
		if e.Spec.Project == app.Spec.Project &&
			e.Spec.Cluster == app.Spec.Destination.Cluster &&
			e.Spec.Namespace == app.Spec.Destination.Namespace {
			out = append(out, e.Name)
		}
	}
	return out, nil
}

// sync asks for one sync of an application.
func (s *Server) sync(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	ctx := r.Context()
	var app gitopsv1alpha1.Application
	key := types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}
	if err := s.Client.Get(ctx, key, &app); err != nil {
		notFoundOrFail(w, err)
		return
	}
	project, err := s.getProject(ctx, app.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	envs, err := s.environmentsOf(ctx, &app)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the environments")
		return
	}
	if !s.Authorizer.Allowed(id, project, auth.PermSync, envs...) {
		s.deny(w, id, "sync", key.String())
		return
	}

	orig := app.DeepCopy()
	if app.Annotations == nil {
		app.Annotations = map[string]string{}
	}
	app.Annotations[controller.AnnotationSync] = id.Display()
	if err := s.Client.Patch(ctx, &app, client.MergeFrom(orig)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not request the sync")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{fieldStatus: "requested", "by": id.Display()})
}

// pauseApplication stops the automatic sync of an application, or resumes it.
func (s *Server) pauseApplication(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	ctx := r.Context()
	var body pauseRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, `the body must be {"paused": true} or {"paused": false}`)
		return
	}
	var app gitopsv1alpha1.Application
	key := types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}
	if err := s.Client.Get(ctx, key, &app); err != nil {
		notFoundOrFail(w, err)
		return
	}
	project, err := s.getProject(ctx, app.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	envs, err := s.environmentsOf(ctx, &app)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the environments")
		return
	}
	// Whoever may sync an environment may hold its sync back.
	if !s.Authorizer.Allowed(id, project, auth.PermSync, envs...) {
		s.deny(w, id, "pause or resume", key.String())
		return
	}
	if app.Spec.Paused != body.Paused {
		orig := app.DeepCopy()
		app.Spec.Paused = body.Paused
		if err := s.Client.Patch(ctx, &app, client.MergeFrom(orig)); err != nil {
			writeError(w, http.StatusInternalServerError, "could not change the application")
			return
		}
		s.audit(r, "Changed the pause of an application", "application", key.String(), "paused", body.Paused)
	}
	writeJSON(w, http.StatusOK, map[string]any{"paused": body.Paused, "by": id.Display()})
}

type approveRequest struct {
	Proposal string `json:"proposal"`
	// Tag names the Git tag of a stage that creates one; without it, it has the name of the image tag.
	Tag string `json:"tag,omitempty"`
	// Commit is asked for only when the stage creates a tag and its image does not say which commit built it.
	Commit string `json:"commit,omitempty"`
}

// approve approves the pending promotion into a stage.
func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	ctx := r.Context()
	var body approveRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Proposal == "" {
		writeError(w, http.StatusBadRequest, `the body must be {"proposal": "<id>"}`)
		return
	}

	var p gitopsv1alpha1.Pipeline
	key := types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}
	if err := s.Client.Get(ctx, key, &p); err != nil {
		notFoundOrFail(w, err)
		return
	}
	stageName := r.PathValue("stage")
	stage, ok := findStage(&p, stageName)
	if !ok {
		writeError(w, http.StatusNotFound, "stage not found")
		return
	}

	project, err := s.getProject(ctx, p.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	// The approval is checked for the environment the change is going into.
	if !s.Authorizer.Allowed(id, project, auth.PermApprove, stage.Environment) {
		s.deny(w, id, "approve", key.String()+"/"+stageName)
		return
	}
	// The stage can narrow approval to some groups, on top of the project role.
	if stage.Approval != nil && !s.Authorizer.IsAdmin(id) && !auth.InGroups(id, stage.Approval.Groups) {
		s.deny(w, id, "approve", key.String()+"/"+stageName)
		return
	}

	if stage.Approval == nil || !stage.Approval.Required {
		writeError(w, http.StatusConflict, "this stage does not require approval")
		return
	}
	pending := ""
	for _, st := range p.Status.Stages {
		if st.Name == stageName {
			pending = st.Proposal
		}
	}
	if pending == "" || pending != body.Proposal {
		// Approvals are bound to the exact change that was reviewed.
		writeError(w, http.StatusConflict, fmt.Sprintf("the pending proposal is %q", pending))
		return
	}

	// The tag comes first: without it the approval is not recorded, so nothing is promoted without its release.
	tag, err := s.createRelease(ctx, &p, project, stageName, body.Tag, body.Commit, id.Display())
	if err != nil {
		s.rejected(w, err)
		return
	}
	if tag != "" {
		s.audit(r, "Created a release tag", "pipeline", key.String(), "stage", stageName, "tag", tag)
	}

	orig := p.DeepCopy()
	if p.Annotations == nil {
		p.Annotations = map[string]string{}
	}
	p.Annotations[controller.ApprovalAnnotationPrefix+stageName] = body.Proposal
	p.Annotations[controller.ApproverAnnotationPrefix+stageName] = id.Display()
	if err := s.Client.Patch(ctx, &p, client.MergeFrom(orig)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not record the approval")
		return
	}
	answer := map[string]string{fieldStatus: "approved", "by": id.Display(), "proposal": body.Proposal}
	if tag != "" {
		answer["tag"] = tag
	}
	writeJSON(w, http.StatusAccepted, answer)
}

// promoteNow skips the wait (promoteAfter) of the change pending for a stage.
func (s *Server) promoteNow(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	ctx := r.Context()
	var body approveRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Proposal == "" {
		writeError(w, http.StatusBadRequest, `the body must be {"proposal": "<id>"}`)
		return
	}
	var p gitopsv1alpha1.Pipeline
	key := types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}
	if err := s.Client.Get(ctx, key, &p); err != nil {
		notFoundOrFail(w, err)
		return
	}
	stageName := r.PathValue("stage")
	stage, ok := findStage(&p, stageName)
	if !ok {
		writeError(w, http.StatusNotFound, "stage not found")
		return
	}
	project, err := s.getProject(ctx, p.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	// Promoting is checked for the environment the change is going into, as the approval is.
	if !s.Authorizer.Allowed(id, project, auth.PermPromote, stage.Environment) {
		s.deny(w, id, "promote", key.String()+"/"+stageName)
		return
	}
	if p.Spec.Paused {
		writeError(w, http.StatusConflict, "the pipeline is paused: resume it first")
		return
	}
	if stage.PromoteAfter == nil {
		writeError(w, http.StatusConflict, "this stage has no wait to skip")
		return
	}
	pending, phase := "", ""
	for _, st := range p.Status.Stages {
		if st.Name == stageName {
			pending, phase = st.Proposal, st.Phase
		}
	}
	if phase != controller.PhaseScheduled || pending != body.Proposal {
		// Like an approval, skipping the wait is bound to the exact change that was shown.
		writeError(w, http.StatusConflict, fmt.Sprintf("the change waiting for its time is %q", pending))
		return
	}
	orig := p.DeepCopy()
	if p.Annotations == nil {
		p.Annotations = map[string]string{}
	}
	p.Annotations[controller.PromoteNowAnnotationPrefix+stageName] = body.Proposal
	if err := s.Client.Patch(ctx, &p, client.MergeFrom(orig)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not record the request")
		return
	}
	s.audit(r, "Skipped the wait of a stage", "pipeline", key.String(), "stage", stageName, "proposal", body.Proposal)
	writeJSON(w, http.StatusAccepted, map[string]string{fieldStatus: "promoting", "by": id.Display(), "proposal": body.Proposal})
}

type pauseRequest struct {
	Paused bool `json:"paused"`
}

// pause freezes a pipeline, or resumes it: while it is paused nothing is promoted.
func (s *Server) pause(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	ctx := r.Context()
	var body pauseRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, `the body must be {"paused": true} or {"paused": false}`)
		return
	}
	var p gitopsv1alpha1.Pipeline
	key := types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}
	if err := s.Client.Get(ctx, key, &p); err != nil {
		notFoundOrFail(w, err)
		return
	}
	project, err := s.getProject(ctx, p.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	// A freeze stops every stage, so it takes the promote permission for the whole project, not for some environments.
	if !s.Authorizer.Allowed(id, project, auth.PermPromote) {
		s.deny(w, id, "pause or resume", key.String())
		return
	}
	if p.Spec.Paused != body.Paused {
		orig := p.DeepCopy()
		p.Spec.Paused = body.Paused
		if err := s.Client.Patch(ctx, &p, client.MergeFrom(orig)); err != nil {
			writeError(w, http.StatusInternalServerError, "could not change the pipeline")
			return
		}
		s.audit(r, "Changed the pause of a pipeline", "pipeline", key.String(), "paused", body.Paused)
	}
	writeJSON(w, http.StatusOK, map[string]any{"paused": body.Paused, "by": id.Display()})
}

func findStage(p *gitopsv1alpha1.Pipeline, name string) (gitopsv1alpha1.Stage, bool) {
	for _, st := range p.Spec.Stages {
		if st.Name == name {
			return st, true
		}
	}
	return gitopsv1alpha1.Stage{}, false
}

// notFoundOrFail answers a failed read.
func notFoundOrFail(w http.ResponseWriter, err error) {
	if apierrors.IsNotFound(err) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeError(w, http.StatusInternalServerError, "could not read the resource")
}

func (s *Server) deny(w http.ResponseWriter, id auth.Identity, action, target string) {
	writeError(w, http.StatusForbidden, fmt.Sprintf("%s is not allowed to %s %s", id.Display(), action, target))
}

// fieldStatus is the key of the answer that says what was done.
const fieldStatus = "status"

const fieldApplication = "application"

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", jsonType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
