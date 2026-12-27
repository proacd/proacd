package api

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/git"
)

// managedSecretSuffix names the Secret the hub keeps for the credentials typed in the UI.
const managedSecretSuffix = "-credentials"

// repositoryView is what the UI sees of a Repository: never the credentials themselves.
type repositoryView struct {
	Namespace             string `json:"namespace"`
	Name                  string `json:"name"`
	URL                   string `json:"url"`
	Type                  string `json:"type,omitempty"`
	Provider              string `json:"provider,omitempty"`
	APIURL                string `json:"apiURL,omitempty"`
	InsecureSkipTLSVerify bool   `json:"insecureSkipTLSVerify,omitempty"`
	HasCredentials        bool   `json:"hasCredentials"`
	// Webhook says the Git host can tell the hub about pushes. Only administrators are told.
	Webhook bool `json:"webhook,omitempty"`
	// SSH says the address is reached over SSH, so it needs a key and the known_hosts of the server.
	SSH bool `json:"ssh,omitempty"`
	// Managed says the Secret is kept by the hub; the name of one the owner keeps is shown to administrators.
	Managed         bool         `json:"managedCredentials,omitempty"`
	SSHKey          string       `json:"sshKey,omitempty"`
	Secret          string       `json:"secret,omitempty"`
	Ready           string       `json:"ready,omitempty"`
	Message         string       `json:"message,omitempty"`
	LastCheck       *metav1.Time `json:"lastCheck,omitempty"`
	Applications    int          `json:"applications"`
	ResourceVersion string       `json:"resourceVersion,omitempty"`
}

type repositorySettings struct {
	URL                   string `json:"url"`
	Type                  string `json:"type,omitempty"`
	Provider              string `json:"provider,omitempty"`
	APIURL                string `json:"apiURL,omitempty"`
	InsecureSkipTLSVerify bool   `json:"insecureSkipTLSVerify,omitempty"`
	// Secret names a Secret the owner keeps, with the keys username, password and token.
	Secret string `json:"secret,omitempty"`
	// SSHKey names a key saved in the hub, used in place of credentials of its own.
	SSHKey string `json:"sshKey,omitempty"`
}

type credentialsBody struct {
	Username      string `json:"username,omitempty"`
	Password      string `json:"password,omitempty"`
	Token         string `json:"token,omitempty"`
	SSHPrivateKey string `json:"sshPrivateKey,omitempty"`
	Passphrase    string `json:"passphrase,omitempty"`
	KnownHosts    string `json:"knownHosts,omitempty"`
}

func (c *credentialsBody) empty() bool {
	return c == nil || *c == credentialsBody{}
}

// The keys of the Secret that holds the credentials.
const (
	keyUsername   = "username"
	keySSHKey     = "ssh-privatekey"
	keyPassphrase = "passphrase"
	keyKnownHosts = "known_hosts"
)

type repositoryBody struct {
	Name              string             `json:"name,omitempty"`
	Spec              repositorySettings `json:"spec"`
	Credentials       *credentialsBody   `json:"credentials,omitempty"`
	RemoveCredentials bool               `json:"removeCredentials,omitempty"`
	ResourceVersion   string             `json:"resourceVersion,omitempty"`
}

var scpLike = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^\s]+$`)

// checkRepositoryURL accepts the addresses git can fetch over the network. A file:// address would read
// the disk of the hub.
func checkRepositoryURL(raw string) error {
	if raw == "" {
		return &fieldError{"the repository needs an address"}
	}
	if scpLike.MatchString(raw) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !slices.Contains([]string{"https", "http", "ssh", "git"}, u.Scheme) {
		return &fieldError{"the address must start with https://, http://, ssh:// or look like git@host:path"}
	}
	return nil
}

func (s *Server) viewOf(repo *gitopsv1alpha1.Repository, admin bool, apps int) repositoryView {
	v := repositoryView{
		Namespace: repo.Namespace, Name: repo.Name, URL: repo.Spec.URL, Type: repo.Spec.Type, Provider: repo.Spec.Provider,
		APIURL: repo.Spec.APIURL, InsecureSkipTLSVerify: repo.Spec.InsecureSkipTLSVerify, Applications: apps, SSH: git.IsSSH(repo.Spec.URL),
		LastCheck: repo.Status.LastCheck, ResourceVersion: repo.ResourceVersion,
	}
	if ref := repo.Spec.SecretRef; ref != nil {
		v.HasCredentials = true
		v.Managed = ref.Name == repo.Name+managedSecretSuffix
		if admin && !v.Managed {
			v.Secret = ref.Name
		}
	}
	if c := meta.FindStatusCondition(repo.Status.Conditions, controller.ConditionReady); c != nil {
		v.Ready, v.Message = string(c.Status), c.Message
	}
	return v
}

func (s *Server) countByRepository(ctx context.Context) (map[client.ObjectKey]int, error) {
	var apps gitopsv1alpha1.ApplicationList
	if err := s.Client.List(ctx, &apps); err != nil {
		return nil, err
	}
	n := map[client.ObjectKey]int{}
	for i := range apps.Items {
		src := apps.Items[i].Spec.Source
		n[client.ObjectKey{Namespace: s.Namespace, Name: src.Repository}]++
		if v := src.Values; v != nil && v.Repository != src.Repository {
			n[client.ObjectKey{Namespace: s.Namespace, Name: v.Repository}]++
		}
	}
	return n, nil
}

// listRepositories lists the repositories of the hub. Those who administer a project need them to see where
// their applications can come from; only the administrators of the hub change them.
func (s *Server) listRepositories(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	admin := s.Authorizer.IsAdmin(id)
	if !admin {
		projects, err := s.projectsByKey(r)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list projects")
			return
		}
		manages := false
		for _, p := range projects {
			if s.Authorizer.Allowed(id, p, auth.PermAdmin) {
				manages = true
				break
			}
		}
		if !manages {
			writeJSON(w, http.StatusOK, map[string]any{keyItems: []any{}})
			return
		}
	}
	var list gitopsv1alpha1.RepositoryList
	if err := s.Client.List(r.Context(), &list, client.InNamespace(metav1.NamespaceAll)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list repositories")
		return
	}
	counts, err := s.countByRepository(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list applications")
		return
	}
	keys, err := s.sshKeysBySecret(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list SSH keys")
		return
	}
	items := []repositoryView{}
	for i := range list.Items {
		repo := &list.Items[i]
		v := s.viewOf(repo, admin, counts[client.ObjectKeyFromObject(repo)])
		s.nameSSHKey(&v, repo, keys)
		if admin {
			secret, _, err := s.webhookSecret(r.Context(), repo)
			v.Webhook = err == nil && secret != ""
		}
		items = append(items, v)
	}
	slices.SortFunc(items, func(a, b repositoryView) int { return strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}

// nameSSHKey says which saved key a repository uses, if any.
func (s *Server) nameSSHKey(v *repositoryView, repo *gitopsv1alpha1.Repository, keys map[string]string) {
	if ref := repo.Spec.SecretRef; ref != nil && repo.Namespace == s.Namespace && keys[ref.Name] != "" {
		v.SSHKey, v.Secret = keys[ref.Name], ""
	}
}

func specOf(in repositorySettings, current *gitopsv1alpha1.SecretReference) gitopsv1alpha1.RepositorySpec {
	return gitopsv1alpha1.RepositorySpec{
		URL: strings.TrimSpace(in.URL), Type: in.Type, Provider: in.Provider, APIURL: strings.TrimSpace(in.APIURL),
		InsecureSkipTLSVerify: in.InsecureSkipTLSVerify, SecretRef: current,
	}
}

func checkSettings(spec gitopsv1alpha1.RepositorySpec) error {
	if err := checkRepositoryURL(spec.URL); err != nil {
		return err
	}
	if spec.APIURL != "" {
		if u, err := url.Parse(spec.APIURL); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return &fieldError{"the API address must start with https:// or http://"}
		}
	}
	return nil
}

// credentialData is what the Secret of a repository holds once the credentials typed are applied: what is typed
// replaces what was saved, and what is not typed stays. existing is the Secret the hub keeps now, if any.
func (s *Server) credentialData(ctx context.Context, repo *gitopsv1alpha1.Repository, c *credentialsBody) (map[string][]byte, *corev1.Secret, error) {
	var existing corev1.Secret
	data := map[string][]byte{}
	switch err := s.Client.Get(ctx, types.NamespacedName{Namespace: repo.Namespace, Name: repo.Name + managedSecretSuffix}, &existing); {
	case apierrors.IsNotFound(err):
		existing.Name = ""
	case err != nil:
		return nil, nil, err
	case !metav1.IsControlledBy(&existing, repo):
		return nil, nil, &fieldError{"a Secret named " + existing.Name + " already exists and is not kept by ProaCD: use another name for the repository"}
	default:
		maps.Copy(data, existing.Data)
	}
	for k, v := range map[string]string{
		keyUsername: c.Username, keyPassword: c.Password, keyToken: c.Token,
		keySSHKey: c.SSHPrivateKey, keyPassphrase: c.Passphrase, keyKnownHosts: c.KnownHosts,
	} {
		if v != "" {
			data[k] = []byte(v)
		}
	}
	if existing.Name == "" {
		return data, nil, nil
	}
	return data, &existing, nil
}

// checkSSH makes sure an SSH address has what it needs to be reached: a key that opens. data is nil when the Secret is one the owner keeps, which is left to the check of the hub.
func checkSSH(address string, data map[string][]byte, hasSecret bool) error {
	if !git.IsSSH(address) {
		return nil
	}
	if !hasSecret {
		return &fieldError{"an SSH address needs a private key"}
	}
	if data == nil {
		return nil
	}
	if len(data[keySSHKey]) == 0 {
		return &fieldError{"an SSH address needs a private key"}
	}
	if err := git.ValidateKey(string(data[keySSHKey]), string(data[keyPassphrase])); err != nil {
		return &fieldError{err.Error()}
	}
	// The host keys are optional: GitHub, GitLab and Bitbucket are known, and the hub can trust others.
	if hosts := string(data[keyKnownHosts]); strings.TrimSpace(hosts) != "" {
		if err := git.ValidateKnownHosts(hosts); err != nil {
			return &fieldError{"the known_hosts text is not valid: " + err.Error()}
		}
	}
	return nil
}

// saveCredentials writes the Secret the hub keeps for a repository, owned by it so that it goes away with it.
func (s *Server) saveCredentials(ctx context.Context, repo *gitopsv1alpha1.Repository, existing *corev1.Secret, data map[string][]byte) error {
	if existing != nil {
		existing.Data = data
		return s.Client.Update(ctx, existing)
	}
	secret := corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: repo.Name + managedSecretSuffix, Namespace: repo.Namespace}, Data: data}
	if err := controllerutil.SetControllerReference(repo, &secret, s.Client.Scheme()); err != nil {
		return err
	}
	return s.Client.Create(ctx, &secret)
}

func (s *Server) dropCredentials(ctx context.Context, repo *gitopsv1alpha1.Repository) {
	var secret corev1.Secret
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: repo.Namespace, Name: repo.Name + managedSecretSuffix}, &secret); err == nil && metav1.IsControlledBy(&secret, repo) {
		_ = s.Client.Delete(ctx, &secret)
	}
}

func (s *Server) createRepository(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "create repositories in") {
		return
	}
	var in repositoryBody
	if !decode(w, r, &in) {
		return
	}
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the repository name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	var ref *gitopsv1alpha1.SecretReference
	switch {
	case in.Spec.SSHKey != "":
		var err error
		if ref, err = s.useSSHKey(r.Context(), in.Spec.SSHKey, r.PathValue("namespace"), strings.TrimSpace(in.Spec.URL)); err != nil {
			s.rejected(w, err)
			return
		}
		in.Credentials = nil
	case !in.Credentials.empty():
		ref = &gitopsv1alpha1.SecretReference{Name: in.Name + managedSecretSuffix}
	case strings.TrimSpace(in.Spec.Secret) != "":
		ref = &gitopsv1alpha1.SecretReference{Name: strings.TrimSpace(in.Spec.Secret)}
	}
	repo := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: r.PathValue("namespace")}, Spec: specOf(in.Spec, ref)}
	if err := checkSettings(repo.Spec); err != nil {
		s.rejected(w, err)
		return
	}
	var data map[string][]byte
	if !in.Credentials.empty() {
		var err error
		if data, _, err = s.credentialData(r.Context(), repo, in.Credentials); err != nil {
			s.rejected(w, err)
			return
		}
	}
	if err := checkSSH(repo.Spec.URL, data, ref != nil); err != nil {
		s.rejected(w, err)
		return
	}
	if err := s.Client.Create(r.Context(), repo); err != nil {
		failed(w, err, "the repository")
		return
	}
	if data != nil {
		if err := s.saveCredentials(r.Context(), repo, nil, data); err != nil {
			_ = s.Client.Delete(r.Context(), repo)
			s.rejected(w, err)
			return
		}
	}
	s.audit(r, "Created Repository", "repository", repo.Name)
	view := s.viewOf(repo, true, 0)
	if in.Spec.SSHKey != "" {
		view.SSHKey, view.Secret = in.Spec.SSHKey, ""
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) updateRepository(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "change repositories in") {
		return
	}
	var in repositoryBody
	if !decode(w, r, &in) {
		return
	}
	var repo gitopsv1alpha1.Repository
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &repo); err != nil {
		notFoundOrFail(w, err)
		return
	}
	managed := repo.Name + managedSecretSuffix
	current := repo.Spec.SecretRef
	switch {
	case in.Spec.SSHKey != "":
		var err error
		if current, err = s.useSSHKey(r.Context(), in.Spec.SSHKey, repo.Namespace, strings.TrimSpace(in.Spec.URL)); err != nil {
			s.rejected(w, err)
			return
		}
		in.Credentials = nil
	case !in.Credentials.empty():
		current = &gitopsv1alpha1.SecretReference{Name: managed}
	case in.RemoveCredentials:
		current = nil
	case strings.TrimSpace(in.Spec.Secret) != "":
		current = &gitopsv1alpha1.SecretReference{Name: strings.TrimSpace(in.Spec.Secret)}
	}
	next := specOf(in.Spec, current)
	if err := checkSettings(next); err != nil {
		s.rejected(w, err)
		return
	}
	var data map[string][]byte
	var existing *corev1.Secret
	switch {
	case !in.Credentials.empty():
		var err error
		if data, existing, err = s.credentialData(r.Context(), &repo, in.Credentials); err != nil {
			s.rejected(w, err)
			return
		}
	case current != nil && current.Name == managed:
		// The saved credentials stay, but they have to fit the new address.
		var err error
		if data, existing, err = s.credentialData(r.Context(), &repo, &credentialsBody{}); err != nil {
			s.rejected(w, err)
			return
		}
	}
	if err := checkSSH(next.URL, data, current != nil); err != nil {
		s.rejected(w, err)
		return
	}
	if !in.Credentials.empty() {
		if err := s.saveCredentials(r.Context(), &repo, existing, data); err != nil {
			s.rejected(w, err)
			return
		}
	} else if current == nil || current.Name != managed {
		s.dropCredentials(r.Context(), &repo)
	}
	repo.Spec = next
	if in.ResourceVersion != "" {
		repo.ResourceVersion = in.ResourceVersion
	}
	if err := s.Client.Update(r.Context(), &repo); err != nil {
		failed(w, err, "the repository")
		return
	}
	counts, _ := s.countByRepository(r.Context())
	s.audit(r, "Updated Repository", "repository", repo.Name)
	view := s.viewOf(&repo, true, counts[client.ObjectKeyFromObject(&repo)])
	keys, _ := s.sshKeysBySecret(r.Context())
	s.nameSSHKey(&view, &repo, keys)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) deleteRepository(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "delete repositories of") {
		return
	}
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	// The applications of every project may use it.
	var apps gitopsv1alpha1.ApplicationList
	if err := s.Client.List(r.Context(), &apps); err != nil {
		writeError(w, http.StatusInternalServerError, "could not check what uses the repository")
		return
	}
	for i := range apps.Items {
		if apps.Items[i].Spec.Source.Uses(name) {
			writeError(w, http.StatusConflict, "the repository is still used by the application "+apps.Items[i].Name+": delete or change those first")
			return
		}
	}
	repo := &gitopsv1alpha1.Repository{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	if err := s.Client.Delete(r.Context(), repo); err != nil {
		failed(w, err, "the repository")
		return
	}
	s.audit(r, "Deleted Repository", "repository", name)
	w.WriteHeader(http.StatusNoContent)
}
