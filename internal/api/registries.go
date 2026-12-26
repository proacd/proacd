package api

import (
	"net/http"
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
	"github.com/proacd/proacd/internal/imageupdate"
)

// registrySecretSuffix names the Secret the hub keeps for the credential of a registry.
const registrySecretSuffix = "-registry-credential"

type registryBody struct {
	Name     string   `json:"name,omitempty"`
	Host     string   `json:"host"`
	Projects []string `json:"projects"`
	// Username and Password are only written: the hub never sends them back.
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type registryView struct {
	Name     string   `json:"name"`
	Host     string   `json:"host"`
	Projects []string `json:"projects"`
}

// listRegistries gives the administrators of the hub every registry, and those of a project the ones it may use.
func (s *Server) listRegistries(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	admin := s.Authorizer.IsAdmin(id)
	mine := map[string]bool{}
	if !admin {
		projects, err := s.projectsByKey(r)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list projects")
			return
		}
		for _, p := range projects {
			if s.Authorizer.Allowed(id, p, auth.PermAdmin) {
				mine[p.Name] = true
			}
		}
	}
	var list gitopsv1alpha1.RegistryList
	if err := s.Client.List(r.Context(), &list, client.InNamespace(s.Namespace)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list registries")
		return
	}
	items := []registryView{}
	for _, reg := range list.Items {
		projects := []string{}
		for _, p := range reg.Spec.Projects {
			if admin || mine[p] {
				projects = append(projects, p)
			}
		}
		if admin || len(projects) > 0 {
			items = append(items, registryView{Name: reg.Name, Host: reg.Spec.Host, Projects: projects})
		}
	}
	slices.SortFunc(items, func(a, b registryView) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}

// checkRegistry cleans what was typed about a registry.
func checkRegistry(in *registryBody) error {
	in.Host = imageupdate.NormalizeHost(in.Host)
	if typed := strings.TrimSpace(in.Host); typed == "" || strings.ContainsAny(typed, " /@?#") {
		return &fieldError{"the address must be a host, such as registry.gitlab.com"}
	}
	in.Username = strings.TrimSpace(in.Username)
	in.Password = strings.TrimSpace(in.Password)
	if (in.Username == "") != (in.Password == "") || len(in.Password) > maxTokenLength {
		return &fieldError{"give both the user name and the token"}
	}
	projects := []string{}
	for _, p := range in.Projects {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(projects, p) {
			projects = append(projects, p)
		}
	}
	in.Projects = projects
	return nil
}

func (s *Server) createRegistry(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "create registries in") {
		return
	}
	var in registryBody
	if !decode(w, r, &in) {
		return
	}
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the registry name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	if err := checkRegistry(&in); err != nil {
		s.rejected(w, err)
		return
	}
	if in.Password == "" {
		writeError(w, http.StatusBadRequest, "give the user name and the token")
		return
	}
	reg := &gitopsv1alpha1.Registry{
		ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: s.Namespace},
		Spec: gitopsv1alpha1.RegistrySpec{
			Host: in.Host, Projects: in.Projects,
			SecretRef: gitopsv1alpha1.SecretReference{Name: in.Name + registrySecretSuffix},
		},
	}
	if err := s.Client.Create(r.Context(), reg); err != nil {
		failed(w, err, "the registry")
		return
	}
	if err := s.saveRegistryCredential(r, reg, &in); err != nil {
		_ = s.Client.Delete(r.Context(), reg)
		s.rejected(w, err)
		return
	}
	s.audit(r, "Created Registry", "registry", reg.Name)
	writeJSON(w, http.StatusCreated, registryView{Name: reg.Name, Host: reg.Spec.Host, Projects: in.Projects})
}

func (s *Server) updateRegistry(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "change registries in") {
		return
	}
	var in registryBody
	if !decode(w, r, &in) {
		return
	}
	if err := checkRegistry(&in); err != nil {
		s.rejected(w, err)
		return
	}
	var reg gitopsv1alpha1.Registry
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: s.Namespace, Name: r.PathValue("name")}, &reg); err != nil {
		notFoundOrFail(w, err)
		return
	}
	// A saved token is never sent to an address it was not typed for.
	if in.Password == "" && imageupdate.NormalizeHost(reg.Spec.Host) != in.Host {
		writeError(w, http.StatusBadRequest, "type the user name and the token again to change the address")
		return
	}
	reg.Spec.Host, reg.Spec.Projects = in.Host, in.Projects
	if in.Password != "" {
		reg.Spec.SecretRef = gitopsv1alpha1.SecretReference{Name: reg.Name + registrySecretSuffix}
		if err := s.saveRegistryCredential(r, &reg, &in); err != nil {
			s.rejected(w, err)
			return
		}
	}
	if err := s.Client.Update(r.Context(), &reg); err != nil {
		failed(w, err, "the registry")
		return
	}
	s.audit(r, "Updated Registry", "registry", reg.Name)
	writeJSON(w, http.StatusOK, registryView{Name: reg.Name, Host: reg.Spec.Host, Projects: in.Projects})
}

// saveRegistryCredential writes the Secret of a registry, never over one the hub did not make.
func (s *Server) saveRegistryCredential(r *http.Request, reg *gitopsv1alpha1.Registry, in *registryBody) error {
	config, err := imageupdate.DockerConfig(in.Host, imageupdate.Credential{Username: in.Username, Password: in.Password})
	if err != nil {
		return err
	}
	data := map[string][]byte{corev1.DockerConfigJsonKey: config}
	var secret corev1.Secret
	err = s.Client.Get(r.Context(), types.NamespacedName{Namespace: reg.Namespace, Name: reg.Name + registrySecretSuffix}, &secret)
	switch {
	case apierrors.IsNotFound(err):
		secret = corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: reg.Namespace, Name: reg.Name + registrySecretSuffix},
			Type:       corev1.SecretTypeDockerConfigJson, Data: data,
		}
		if err := controllerutil.SetControllerReference(reg, &secret, s.Client.Scheme()); err != nil {
			return err
		}
		return s.Client.Create(r.Context(), &secret)
	case err != nil:
		return err
	case !metav1.IsControlledBy(&secret, reg):
		return &fieldError{"there is already a Secret " + secret.Name + " that this registry does not own"}
	}
	secret.Data = data
	return s.Client.Update(r.Context(), &secret)
}

func (s *Server) deleteRegistry(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "delete registries in") {
		return
	}
	reg := gitopsv1alpha1.Registry{ObjectMeta: metav1.ObjectMeta{Namespace: s.Namespace, Name: r.PathValue("name")}}
	if err := s.Client.Delete(r.Context(), &reg); err != nil {
		notFoundOrFail(w, err)
		return
	}
	s.audit(r, "Deleted Registry", "registry", reg.Name)
	w.WriteHeader(http.StatusNoContent)
}
