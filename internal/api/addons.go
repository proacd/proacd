package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/addons"
	"github.com/proacd/proacd/internal/controller"
)

// addonsTTL is how long what a cluster said about its add-ons is trusted: listing clusters must not ask every one each time.
const addonsTTL = 30 * time.Second

type addonsEntry struct {
	at     time.Time
	status controller.AddonStatus
}

// addonCache remembers the answers of the clusters about their add-ons.
type addonCache struct {
	mu      sync.Mutex
	entries map[string]addonsEntry
}

func (c *addonCache) get(key string) (controller.AddonStatus, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	return e.status, ok && time.Since(e.at) < addonsTTL
}

func (c *addonCache) put(key string, s controller.AddonStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]addonsEntry{}
	}
	c.entries[key] = addonsEntry{at: time.Now(), status: s}
}

func (c *addonCache) forget(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

// clusterView is a Cluster with what the hub finds out by asking it.
type clusterView struct {
	gitopsv1alpha1.Cluster
	Addons *clusterAddons `json:"addons,omitempty"`
}

type clusterAddons struct {
	ExternalSecrets controller.AddonStatus `json:"externalSecrets"`
}

// externalSecretsOf says whether a cluster has the External Secrets Operator. A cluster that cannot be reached
// is unknown, and so is every cluster when the hub cannot reach any.
func (s *Server) externalSecretsOf(ctx context.Context, c *gitopsv1alpha1.Cluster) controller.AddonStatus {
	if s.Clusters == nil || (c.Name != controller.InClusterName && !c.Status.Connected) {
		return controller.AddonStatus{State: controller.AddonUnknown}
	}
	key := c.Namespace + "/" + c.Name
	if st, ok := s.addons.get(key); ok {
		return st
	}
	target, err := s.Clusters.Resolve(ctx, c.Namespace, c.Name)
	if err != nil {
		return controller.AddonStatus{State: controller.AddonUnknown}
	}
	st := controller.DetectExternalSecrets(ctx, target)
	if st.State != controller.AddonUnknown {
		s.addons.put(key, st)
	}
	return st
}

// withAddons adds what each cluster says about its add-ons, asking the clusters at the same time.
func (s *Server) withAddons(ctx context.Context, clusters []gitopsv1alpha1.Cluster) []clusterView {
	out := make([]clusterView, len(clusters))
	var wg sync.WaitGroup
	for i := range clusters {
		out[i].Cluster = clusters[i]
		wg.Go(func() {
			out[i].Addons = &clusterAddons{ExternalSecrets: s.externalSecretsOf(ctx, &clusters[i])}
		})
	}
	wg.Wait()
	return out
}

// addonsProject is the project that holds the applications of the add-ons the hub installs. Only administrators
// of the hub can see it, because it has no roles.
const addonsProject = "proacd-addons"

// addonApplication is the name of the application that keeps an add-on in a cluster.
func addonApplication(addon, cluster string) string { return addon + "-" + cluster }

// ensureAddonsProject makes the project of the add-ons and waits for its namespace, which its controller creates.
func (s *Server) ensureAddonsProject(ctx context.Context) error {
	var p gitopsv1alpha1.Project
	key := types.NamespacedName{Namespace: s.Namespace, Name: addonsProject}
	switch err := s.Client.Get(ctx, key, &p); {
	case apierrors.IsNotFound(err):
		p = gitopsv1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Name: addonsProject, Namespace: s.Namespace}, Spec: gitopsv1alpha1.ProjectSpec{
			Description: "Software that ProaCD installs by itself in the clusters",
			// Nothing here comes from a repository, but the add-ons go to any cluster and need cluster scoped kinds.
			Destinations:     []gitopsv1alpha1.ProjectDestination{{Cluster: "*", Namespace: "*"}},
			ClusterResources: []string{"*"},
		}}
		if err := s.Client.Create(ctx, &p); err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
	case err != nil:
		return err
	}
	ns := gitopsv1alpha1.ProjectNamespace(addonsProject)
	for range 40 {
		var n corev1.Namespace
		if err := s.Client.Get(ctx, types.NamespacedName{Name: ns}, &n); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return &fieldError{"the namespace " + ns + " is not ready yet: try again in a moment"}
}

// enableExternalSecrets has the hub install the External Secrets Operator in a cluster, and keep it there.
func (s *Server) enableExternalSecrets(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "install add-ons in") {
		return
	}
	ctx := r.Context()
	name := r.PathValue("name")
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "not a cluster name")
		return
	}
	cluster := gitopsv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: s.Namespace}}
	if name != controller.InClusterName {
		if err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: name}, &cluster); err != nil {
			notFoundOrFail(w, err)
			return
		}
	}
	s.addons.forget(cluster.Namespace + "/" + cluster.Name)
	cluster.Status.Connected = name == controller.InClusterName || cluster.Status.Connected
	switch st := s.externalSecretsOf(ctx, &cluster); {
	case st.State == controller.AddonUnknown:
		writeError(w, http.StatusConflict, "the cluster does not answer: connect its agent first")
		return
	case st.State == controller.AddonInstalled && st.ManagedBy != controller.ManagedByProaCD:
		writeError(w, http.StatusConflict, "External Secrets is already installed in this cluster by other means, and ProaCD does not take it over")
		return
	}
	if err := s.ensureAddonsProject(ctx); err != nil {
		s.rejected(w, err)
		return
	}
	app := &gitopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: addonApplication(addons.ExternalSecrets, name), Namespace: gitopsv1alpha1.ProjectNamespace(addonsProject)},
		Spec: gitopsv1alpha1.ApplicationSpec{
			Project:     addonsProject,
			Source:      gitopsv1alpha1.ApplicationSource{Builtin: addons.ExternalSecrets},
			Destination: gitopsv1alpha1.ApplicationDestination{Cluster: name, Namespace: addons.Namespace(addons.ExternalSecrets)},
			SyncPolicy: &gitopsv1alpha1.SyncPolicy{
				Automated:       &gitopsv1alpha1.AutomatedSync{SelfHeal: true},
				CreateNamespace: true,
			},
		},
	}
	if err := s.Client.Create(ctx, app); err != nil {
		if apierrors.IsAlreadyExists(err) {
			writeJSON(w, http.StatusOK, map[string]string{fieldStatus: "installing", fieldApplication: app.Name})
			return
		}
		failed(w, err, "the application of the add-on")
		return
	}
	s.audit(r, "Enabled External Secrets", "cluster", name)
	writeJSON(w, http.StatusCreated, map[string]string{fieldStatus: "installing", fieldApplication: app.Name})
}

// disableExternalSecrets makes ProaCD stop keeping the operator. It stays in the cluster: removing it would remove
// its CRDs, and with them every ExternalSecret and the Secrets they make, so that is left to whoever is sure.
func (s *Server) disableExternalSecrets(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "remove add-ons from") {
		return
	}
	name := r.PathValue("name")
	app := &gitopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: addonApplication(addons.ExternalSecrets, name), Namespace: gitopsv1alpha1.ProjectNamespace(addonsProject)}}
	if err := s.Client.Delete(r.Context(), app); err != nil {
		notFoundOrFail(w, err)
		return
	}
	s.addons.forget(s.Namespace + "/" + name)
	s.audit(r, "Stopped keeping External Secrets", "cluster", name)
	w.WriteHeader(http.StatusNoContent)
}
