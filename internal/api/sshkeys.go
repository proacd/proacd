package api

import (
	"context"
	"maps"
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
	"github.com/proacd/proacd/internal/git"
)

// +kubebuilder:rbac:groups=gitops.proacd.io,resources=sshkeys,verbs=get;list;watch;create;update;patch;delete

// sshKeySecretSuffix names the Secret that holds a saved key.
const sshKeySecretSuffix = "-sshkey"

// sshKeyView is what the UI sees of a saved key: the public half, never the private one.
type sshKeyView struct {
	Name         string   `json:"name"`
	PublicKey    string   `json:"publicKey,omitempty"`
	KnownHosts   bool     `json:"knownHosts,omitempty"`
	Repositories []string `json:"repositories"`
}

type sshKeyBody struct {
	Name       string `json:"name,omitempty"`
	PrivateKey string `json:"privateKey,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
	KnownHosts string `json:"knownHosts,omitempty"`
}

// sshKeyRepositories names the repositories of the hub that use the Secret of a key.
func (s *Server) sshKeyRepositories(ctx context.Context, secret string) ([]string, error) {
	var repos gitopsv1alpha1.RepositoryList
	if err := s.Client.List(ctx, &repos, client.InNamespace(s.Namespace)); err != nil {
		return nil, err
	}
	names := []string{}
	for i := range repos.Items {
		if ref := repos.Items[i].Spec.SecretRef; ref != nil && ref.Name == secret {
			names = append(names, repos.Items[i].Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// sshKeysBySecret gives the name of each saved key by the name of its Secret.
func (s *Server) sshKeysBySecret(ctx context.Context) (map[string]string, error) {
	var keys gitopsv1alpha1.SSHKeyList
	if err := s.Client.List(ctx, &keys, client.InNamespace(s.Namespace)); err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, k := range keys.Items {
		names[k.Spec.SecretRef.Name] = k.Name
	}
	return names, nil
}

// sshKeyViewOf describes a saved key from what its Secret holds.
func (s *Server) sshKeyViewOf(ctx context.Context, key *gitopsv1alpha1.SSHKey) (sshKeyView, error) {
	v := sshKeyView{Name: key.Name}
	var err error
	if v.Repositories, err = s.sshKeyRepositories(ctx, key.Spec.SecretRef.Name); err != nil {
		return v, err
	}
	var secret corev1.Secret
	err = s.Client.Get(ctx, types.NamespacedName{Namespace: key.Namespace, Name: key.Spec.SecretRef.Name}, &secret)
	if apierrors.IsNotFound(err) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	v.KnownHosts = len(secret.Data[keyKnownHosts]) > 0
	// A key that no longer opens is still listed, so that it can be typed again.
	v.PublicKey, _ = git.PublicKey(string(secret.Data[keySSHKey]), string(secret.Data[keyPassphrase]))
	return v, nil
}

// listSSHKeys lists the saved keys for those who choose them: the administrators of the hub.
func (s *Server) listSSHKeys(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "see the SSH keys of") {
		return
	}
	var list gitopsv1alpha1.SSHKeyList
	if err := s.Client.List(r.Context(), &list, client.InNamespace(s.Namespace)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not list SSH keys")
		return
	}
	items := []sshKeyView{}
	for i := range list.Items {
		v, err := s.sshKeyViewOf(r.Context(), &list.Items[i])
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the SSH keys")
			return
		}
		items = append(items, v)
	}
	slices.SortFunc(items, func(a, b sshKeyView) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{keyItems: items})
}

// data applies what was typed to what a key already holds. A new private key drops the old passphrase.
func (in *sshKeyBody) data(current map[string][]byte) (map[string][]byte, error) {
	data := map[string][]byte{}
	maps.Copy(data, current)
	if key := strings.TrimSpace(in.PrivateKey); key != "" {
		data[keySSHKey] = []byte(key + "\n")
		delete(data, keyPassphrase)
	}
	if in.Passphrase != "" {
		data[keyPassphrase] = []byte(in.Passphrase)
	}
	if hosts := strings.TrimSpace(in.KnownHosts); hosts != "" {
		if err := git.ValidateKnownHosts(hosts); err != nil {
			return nil, &fieldError{"the known_hosts text is not valid: " + err.Error()}
		}
		data[keyKnownHosts] = []byte(hosts + "\n")
	}
	if len(data[keySSHKey]) == 0 {
		return nil, &fieldError{"give the private key"}
	}
	if err := git.ValidateKey(string(data[keySSHKey]), string(data[keyPassphrase])); err != nil {
		return nil, &fieldError{err.Error()}
	}
	return data, nil
}

func (s *Server) createSSHKey(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "create SSH keys in") {
		return
	}
	var in sshKeyBody
	if !decode(w, r, &in) {
		return
	}
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the key name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	data, err := in.data(nil)
	if err != nil {
		s.rejected(w, err)
		return
	}
	key := &gitopsv1alpha1.SSHKey{
		ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: s.Namespace},
		Spec:       gitopsv1alpha1.SSHKeySpec{SecretRef: gitopsv1alpha1.SecretReference{Name: in.Name + sshKeySecretSuffix}},
	}
	if err := s.Client.Create(r.Context(), key); err != nil {
		failed(w, err, "the SSH key")
		return
	}
	secret := corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Spec.SecretRef.Name, Namespace: s.Namespace}, Data: data}
	// Owned by the key, so that it goes away with it. A Secret that is already there is never written over.
	err = controllerutil.SetControllerReference(key, &secret, s.Client.Scheme())
	if err == nil {
		err = s.Client.Create(r.Context(), &secret)
	}
	if err != nil {
		_ = s.Client.Delete(r.Context(), key)
		failed(w, err, "the Secret of the SSH key")
		return
	}
	s.audit(r, "Created SSHKey", "sshKey", key.Name)
	s.writeSSHKey(w, r, http.StatusCreated, key)
}

// updateSSHKey replaces a key or its hosts: every repository that uses it gets the change.
func (s *Server) updateSSHKey(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "change SSH keys in") {
		return
	}
	var in sshKeyBody
	if !decode(w, r, &in) {
		return
	}
	var key gitopsv1alpha1.SSHKey
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: s.Namespace, Name: r.PathValue("name")}, &key); err != nil {
		notFoundOrFail(w, err)
		return
	}
	var secret corev1.Secret
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: s.Namespace, Name: key.Spec.SecretRef.Name}, &secret); err != nil {
		failed(w, err, "the Secret of the SSH key")
		return
	}
	if !metav1.IsControlledBy(&secret, &key) {
		writeError(w, http.StatusConflict, "the Secret "+secret.Name+" is not kept by ProaCD: change it where it is kept")
		return
	}
	data, err := in.data(secret.Data)
	if err != nil {
		s.rejected(w, err)
		return
	}
	secret.Data = data
	if err := s.Client.Update(r.Context(), &secret); err != nil {
		failed(w, err, "the Secret of the SSH key")
		return
	}
	s.audit(r, "Updated SSHKey", "sshKey", key.Name)
	s.writeSSHKey(w, r, http.StatusOK, &key)
}

func (s *Server) writeSSHKey(w http.ResponseWriter, r *http.Request, status int, key *gitopsv1alpha1.SSHKey) {
	v, err := s.sshKeyViewOf(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the key was saved, but could not be read back")
		return
	}
	writeJSON(w, status, v)
}

func (s *Server) deleteSSHKey(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "delete SSH keys of") {
		return
	}
	var key gitopsv1alpha1.SSHKey
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: s.Namespace, Name: r.PathValue("name")}, &key); err != nil {
		notFoundOrFail(w, err)
		return
	}
	users, err := s.sshKeyRepositories(r.Context(), key.Spec.SecretRef.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not check what uses the key")
		return
	}
	if len(users) > 0 {
		writeError(w, http.StatusConflict, "the key is still used by the repositories "+strings.Join(users, ", ")+": change those first")
		return
	}
	var secret corev1.Secret
	if err := s.Client.Get(r.Context(), types.NamespacedName{Namespace: s.Namespace, Name: key.Spec.SecretRef.Name}, &secret); err == nil && metav1.IsControlledBy(&secret, &key) {
		if err := s.Client.Delete(r.Context(), &secret); err != nil {
			failed(w, err, "the Secret of the SSH key")
			return
		}
	}
	if err := s.Client.Delete(r.Context(), &key); err != nil {
		failed(w, err, "the SSH key")
		return
	}
	s.audit(r, "Deleted SSHKey", "sshKey", key.Name)
	w.WriteHeader(http.StatusNoContent)
}

// useSSHKey gives the Secret of a saved key, for a repository that was told to use it.
func (s *Server) useSSHKey(ctx context.Context, name, namespace, address string) (*gitopsv1alpha1.SecretReference, error) {
	if !git.IsSSH(address) {
		return nil, &fieldError{"an SSH key only works with an SSH address"}
	}
	var key gitopsv1alpha1.SSHKey
	err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: name}, &key)
	// A Secret is read in the namespace of its repository, so only those of the hub can share one.
	if apierrors.IsNotFound(err) || (err == nil && namespace != s.Namespace) {
		return nil, &fieldError{"there is no SSH key named " + name}
	}
	if err != nil {
		return nil, err
	}
	return &key.Spec.SecretRef, nil
}
