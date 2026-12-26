package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
)

// The calls in this file change the hub: users, projects and the roles inside projects. Who may do
// what is decided here, never by the UI, and every change is written to the log with the caller's name.

func (s *Server) audit(r *http.Request, msg string, kv ...any) {
	logf.FromContext(r.Context()).Info(msg, append([]any{"by", identity(r).Display()}, kv...)...)
}

// admin answers 403 unless the caller is an administrator of the hub.
func (s *Server) admin(w http.ResponseWriter, r *http.Request, action string) bool {
	if s.Authorizer.IsAdmin(identity(r)) {
		return true
	}
	s.deny(w, identity(r), action, "the hub")
	return false
}

// decode reads a JSON body that holds only the fields we know.
func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, "the body is not valid: "+err.Error())
		return false
	}
	return true
}

// failed turns an error of the Kubernetes API into the answer that tells the caller what to fix.
func failed(w http.ResponseWriter, err error, what string) {
	switch {
	case apierrors.IsNotFound(err):
		writeError(w, http.StatusNotFound, "not found")
	case apierrors.IsAlreadyExists(err):
		writeError(w, http.StatusConflict, what+" already exists")
	case apierrors.IsConflict(err):
		writeError(w, http.StatusConflict, what+" was changed by someone else: reload and try again")
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "could not save "+what)
	}
}

// ---- users ----

type userBody struct {
	Name        string   `json:"name,omitempty"`
	DisplayName string   `json:"displayName"`
	Email       string   `json:"email"`
	Groups      []string `json:"groups"`
	Disabled    bool     `json:"disabled"`
	// Password is optional when creating a user: without it, ProaCD generates one.
	Password string `json:"password,omitempty"`
}

func cleanGroups(in []string) ([]string, error) {
	out := []string{}
	for _, g := range in {
		g = strings.TrimSpace(g)
		switch {
		case g == "":
			continue
		case len(g) > 253:
			return nil, errors.New("a group name is longer than 253 characters")
		case !slices.Contains(out, g):
			out = append(out, g)
		}
	}
	if len(out) > 50 {
		return nil, errors.New("a user can be in at most 50 groups")
	}
	return out, nil
}

// passwordFor returns the password to store: the one given, or a new one. generated is true for the latter.
func passwordFor(given string) (pw string, generated bool, err error) {
	if given == "" {
		pw, err = auth.GeneratePassword()
		return pw, true, err
	}
	if len(given) < auth.MinPasswordLength {
		return "", false, fmt.Errorf("the password needs at least %d characters", auth.MinPasswordLength)
	}
	if len(given) > 128 {
		return "", false, errors.New("the password is too long (128 characters at most)")
	}
	return given, false, nil
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "create users in") {
		return
	}
	var in userBody
	if !decode(w, r, &in) {
		return
	}
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the user name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	groups, err := cleanGroups(in.Groups)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pw, generated, err := passwordFor(in.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	user := &gitopsv1alpha1.User{
		ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: s.Namespace},
		Spec:       gitopsv1alpha1.UserSpec{DisplayName: in.DisplayName, Email: in.Email, Groups: groups, Disabled: in.Disabled},
	}
	name, key := auth.PasswordSecret(user)
	// The password goes in first: the controller would otherwise make its own before this one is stored.
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: s.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{key: []byte(pw)},
	}
	if err := s.Client.Create(ctx, secret); err != nil {
		if apierrors.IsAlreadyExists(err) {
			writeError(w, http.StatusConflict, fmt.Sprintf("the Secret %s already exists: delete it or choose another user name", name))
			return
		}
		failed(w, err, "the password")
		return
	}
	if err := s.Client.Create(ctx, user); err != nil {
		_ = s.Client.Delete(ctx, secret)
		failed(w, err, "the user")
		return
	}
	// The Secret goes away with the user.
	if err := controllerutil.SetControllerReference(user, secret, s.Client.Scheme()); err == nil {
		_ = s.Client.Update(ctx, secret)
	}
	s.audit(r, "Created User", "user", user.Name)
	out := map[string]any{keyName: user.Name}
	if generated {
		out[keyPassword] = pw // shown once: it is the only time anyone but the Secret holds it
	}
	writeJSON(w, http.StatusCreated, out)
}

// wouldLockOut tells whether a change to a user would take the caller's own administrator access away.
func (s *Server) wouldLockOut(r *http.Request, name string, disabled bool, groups []string) bool {
	id := identity(r)
	if id.Subject != name || !s.Authorizer.IsAdmin(id) {
		return false
	}
	return disabled || !s.Authorizer.IsAdmin(auth.Identity{Groups: groups})
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "change users of") {
		return
	}
	var in userBody
	if !decode(w, r, &in) {
		return
	}
	groups, err := cleanGroups(in.Groups)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := r.PathValue("name")
	if s.wouldLockOut(r, name, in.Disabled, groups) {
		writeError(w, http.StatusConflict, "you cannot disable yourself or take yourself out of the administrator groups")
		return
	}
	var user gitopsv1alpha1.User
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: s.Namespace, Name: name}, &user); err != nil {
		failed(w, err, "the user")
		return
	}
	user.Spec.DisplayName, user.Spec.Email, user.Spec.Groups, user.Spec.Disabled = in.DisplayName, in.Email, groups, in.Disabled
	if err := s.Client.Update(r.Context(), &user); err != nil {
		failed(w, err, "the user")
		return
	}
	s.audit(r, "Updated User", "user", name, "disabled", in.Disabled)
	writeJSON(w, http.StatusOK, map[string]string{keyName: name})
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "delete users of") {
		return
	}
	name := r.PathValue("name")
	if identity(r).Subject == name {
		writeError(w, http.StatusConflict, "you cannot delete yourself")
		return
	}
	user := &gitopsv1alpha1.User{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: s.Namespace}}
	if err := s.Client.Delete(r.Context(), user); err != nil {
		failed(w, err, "the user")
		return
	}
	s.audit(r, "Deleted User", "user", name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "change passwords of") {
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	pw, generated, err := passwordFor(in.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	var user gitopsv1alpha1.User
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: r.PathValue("name")}, &user); err != nil {
		failed(w, err, "the user")
		return
	}
	if user.Spec.PasswordSecretRef != nil {
		writeError(w, http.StatusConflict, "the password of this user is in a Secret that you manage: change that Secret")
		return
	}
	name, key := auth.PasswordSecret(&user)
	var secret corev1.Secret
	switch err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: name}, &secret); {
	case apierrors.IsNotFound(err):
		secret = corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: s.Namespace}, Type: corev1.SecretTypeOpaque}
		_ = controllerutil.SetControllerReference(&user, &secret, s.Client.Scheme())
		secret.Data = map[string][]byte{key: []byte(pw)}
		if err := s.Client.Create(ctx, &secret); err != nil {
			failed(w, err, "the password")
			return
		}
	case err != nil:
		failed(w, err, "the password")
		return
	default:
		secret.Data = map[string][]byte{key: []byte(pw)}
		if err := s.Client.Update(ctx, &secret); err != nil {
			failed(w, err, "the password")
			return
		}
	}
	s.audit(r, "Changed the password of User", "user", user.Name)
	out := map[string]any{keyName: user.Name}
	if generated {
		out[keyPassword] = pw
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- projects ----

type projectBody struct {
	Name string                     `json:"name,omitempty"`
	Spec gitopsv1alpha1.ProjectSpec `json:"spec"`
	// ResourceVersion, when sent on a change, makes it fail if someone else changed the project meanwhile.
	ResourceVersion string `json:"resourceVersion,omitempty"`
}

// checkRoles rejects roles that could never work.
func checkRoles(roles []gitopsv1alpha1.ProjectRole) error {
	seen := map[string]bool{}
	for _, role := range roles {
		switch {
		case strings.TrimSpace(role.Name) == "":
			return errors.New("every role needs a name")
		case seen[role.Name]:
			return fmt.Errorf("the role %q is listed twice", role.Name)
		case len(role.Groups) == 0:
			return fmt.Errorf("the role %q needs at least one group: nobody would hold it", role.Name)
		case len(role.Permissions) == 0:
			return fmt.Errorf("the role %q needs at least one permission", role.Name)
		}
		seen[role.Name] = true
		for _, p := range role.Permissions {
			if !slices.Contains(auth.Permissions, p) {
				return fmt.Errorf("the role %q has an unknown permission %q", role.Name, p)
			}
		}
	}
	return nil
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "create projects in") {
		return
	}
	var in projectBody
	if !decode(w, r, &in) {
		return
	}
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the project name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	if err := checkRoles(in.Spec.Roles); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(in.Name) > controller.MaxProjectNameLength {
		writeError(w, http.StatusBadRequest, "the project name can have at most "+strconv.Itoa(controller.MaxProjectNameLength)+" characters, because its namespace is "+controller.ProjectNamespacePrefix+"<name>")
		return
	}
	p := &gitopsv1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: s.Namespace}, Spec: in.Spec}
	if err := controller.EnsureProjectNamespace(r.Context(), s.Client, in.Name); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err := s.Client.Create(r.Context(), p); err != nil {
		failed(w, err, "the project")
		return
	}
	s.audit(r, "Created Project", "project", p.Name)
	clean(&p.ObjectMeta)
	writeJSON(w, http.StatusCreated, p)
}

func sameStrings(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || slices.Equal(a, b))
}

func sameDestinations(a, b []gitopsv1alpha1.ProjectDestination) bool {
	return len(a) == len(b) && (len(a) == 0 || slices.Equal(a, b))
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	var in projectBody
	if !decode(w, r, &in) {
		return
	}
	project, err := s.getProject(r.Context(), r.PathValue("name"))
	if err != nil || project == nil {
		// A project the caller cannot even view is not shown to exist.
		if err != nil && !apierrors.IsNotFound(err) {
			writeError(w, http.StatusInternalServerError, "could not read the project")
			return
		}
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !s.holdsSomewhere(id, project, auth.PermView) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !s.Authorizer.Allowed(id, project, auth.PermAdmin) {
		s.deny(w, id, "change", project.Name)
		return
	}
	if err := checkRoles(in.Spec.Roles); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	next, old := in.Spec, project.Spec
	// The notifications of a project are chosen on their own page.
	next.Notifications = old.Notifications
	if !s.Authorizer.IsAdmin(id) {
		// A project administrator manages who may do what in the project. Where it may deploy from and to
		// is the hub administrator's decision: it would let them reach clusters they were never given.
		if !sameStrings(next.SourceRepositories, old.SourceRepositories) || !sameDestinations(next.Destinations, old.Destinations) ||
			!sameStrings(next.ClusterResources, old.ClusterResources) || !sameStrings(next.AllowedImages, old.AllowedImages) {
			writeError(w, http.StatusForbidden, "only an administrator of the hub changes the repositories, images, destinations and cluster resources of a project")
			return
		}
	}
	project.Spec = next
	if in.ResourceVersion != "" {
		project.ResourceVersion = in.ResourceVersion
	}
	if err := s.Client.Update(r.Context(), project); err != nil {
		failed(w, err, "the project")
		return
	}
	s.audit(r, "Updated Project", "project", project.Name)
	clean(&project.ObjectMeta)
	writeJSON(w, http.StatusOK, project)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "delete projects of") {
		return
	}
	name := r.PathValue("name")
	ns := s.Namespace
	if used, err := s.projectInUse(r.Context(), name); err != nil {
		writeError(w, http.StatusInternalServerError, "could not check what uses the project")
		return
	} else if used != "" {
		writeError(w, http.StatusConflict, "the project is still used by "+used+": delete those first")
		return
	}
	p := &gitopsv1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	if err := s.Client.Delete(r.Context(), p); err != nil {
		failed(w, err, "the project")
		return
	}
	// Nothing is left in its namespace: the check above made sure of it.
	var projectNS corev1.Namespace
	if err := s.Client.Get(r.Context(), client.ObjectKey{Name: controller.ProjectNamespace(name)}, &projectNS); err == nil && projectNS.Labels[controller.LabelProject] == name {
		_ = s.Client.Delete(r.Context(), &projectNS)
	}
	s.audit(r, "Deleted Project", "project", name)
	w.WriteHeader(http.StatusNoContent)
}

// projectInUse says what still points at a project, or returns "".
func (s *Server) projectInUse(ctx context.Context, name string) (string, error) {
	var apps gitopsv1alpha1.ApplicationList
	if err := s.Client.List(ctx, &apps, client.InNamespace(controller.ProjectNamespace(name))); err != nil {
		return "", err
	}
	for _, a := range apps.Items {
		if a.Spec.Project == name {
			return "the application " + a.Name, nil
		}
	}
	var envs gitopsv1alpha1.EnvironmentList
	if err := s.Client.List(ctx, &envs, client.InNamespace(controller.ProjectNamespace(name))); err != nil {
		return "", err
	}
	for _, e := range envs.Items {
		if e.Spec.Project == name {
			return "the environment " + e.Name, nil
		}
	}
	var pipes gitopsv1alpha1.PipelineList
	if err := s.Client.List(ctx, &pipes, client.InNamespace(controller.ProjectNamespace(name))); err != nil {
		return "", err
	}
	for _, p := range pipes.Items {
		if p.Spec.Project == name {
			return "the pipeline " + p.Name, nil
		}
	}
	return "", nil
}

// listEnvironments shows the environments of the projects the caller can view. Roles name them, so the
// UI needs the list to offer them.
func (s *Server) listEnvironments(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	projects, err := s.projectsByKey(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list projects")
		return
	}
	var list gitopsv1alpha1.EnvironmentList
	if err := s.Client.List(r.Context(), &list); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list environments")
		return
	}
	items := []gitopsv1alpha1.Environment{}
	for _, e := range list.Items {
		p := projects[s.projectKey(e.Spec.Project)]
		if p == nil || !s.holdsSomewhere(id, p, auth.PermView) {
			continue
		}
		clean(&e.ObjectMeta)
		items = append(items, e)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}
