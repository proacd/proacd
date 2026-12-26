package api

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	agentmanifest "github.com/proacd/proacd/config/agent"
	"github.com/proacd/proacd/internal/controller"
)

// The example values of the agent manifest, which the hub replaces with those of one cluster.
const (
	exampleImage     = "image: ghcr.io/proacd/proacd-agent:latest"
	exampleHubURL    = "--hub-url=https://proacd.example.com/connect"
	exampleNamespace = "--namespace=default"
	exampleCluster   = "--cluster=dev"
)

// agentPath is where the hub serves agents.
const agentPath = "/connect"

// agentChart is where the releases publish the chart of the agent.
const agentChart = "oci://ghcr.io/proacd/charts/proacd-agent"

// hubAddress is strict on purpose: the address goes into a manifest that people run in their clusters.
var hubAddress = regexp.MustCompile(`^https?://[A-Za-z0-9.\-]+(:[0-9]{1,5})?(/[A-Za-z0-9._\-/]*)?$`)

type clusterBody struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
}

// createCluster registers a cluster. Its agent token is made by the controller.
func (s *Server) createCluster(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "add clusters to") {
		return
	}
	var in clusterBody
	if !decode(w, r, &in) {
		return
	}
	if errs := validation.IsDNS1123Label(in.Name); len(errs) > 0 {
		writeError(w, http.StatusBadRequest, "the cluster name must be lowercase letters, digits and dashes: "+errs[0])
		return
	}
	if in.Name == controller.InClusterName {
		writeError(w, http.StatusBadRequest, "that name is taken by the cluster of the hub")
		return
	}
	cluster := gitopsv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: s.Namespace},
		Spec:       gitopsv1alpha1.ClusterSpec{DisplayName: strings.TrimSpace(in.DisplayName)},
	}
	if err := s.Client.Create(r.Context(), &cluster); err != nil {
		failed(w, err, "a cluster of that name")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": in.Name})
}

type agentInstall struct {
	// Ready is false for the short while in which the token of a new cluster does not exist yet.
	Ready bool `json:"ready"`
	// HubURL is the address of the hub in the manifest, or the one it is set up to give to agents.
	HubURL string `json:"hubURL"`
	// Helm is the command that installs the agent with its chart. It holds the token of the cluster.
	Helm string `json:"helm,omitempty"`
	// Manifest installs the agent. It holds the token of the cluster.
	Manifest string `json:"manifest,omitempty"`
	// Token is in the manifest too; apart so that the interface can hide it.
	Token string `json:"token,omitempty"`
}

// agentManifest gives an administrator what installs the agent of one cluster, token included.
func (s *Server) agentManifest(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r, "read agent tokens of") {
		return
	}
	ctx := r.Context()
	var cluster gitopsv1alpha1.Cluster
	if err := s.Client.Get(ctx, types.NamespacedName{Namespace: s.Namespace, Name: r.PathValue("name")}, &cluster); err != nil {
		notFoundOrFail(w, err)
		return
	}
	address := strings.TrimRight(r.URL.Query().Get("hubURL"), "/")
	if address == "" {
		address = strings.TrimRight(s.AgentPublicURL, "/")
	}
	out := agentInstall{HubURL: address}
	if address == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if !hubAddress.MatchString(address) {
		writeError(w, http.StatusBadRequest, "the address of the hub must look like https://agents.example.com")
		return
	}
	if !strings.HasSuffix(address, agentPath) {
		address += agentPath
	}

	name, key := controller.AgentTokenSecret(&cluster)
	var secret corev1.Secret
	err := s.Client.Get(ctx, types.NamespacedName{Namespace: cluster.Namespace, Name: name}, &secret)
	if apierrors.IsNotFound(err) || (err == nil && len(secret.Data[key]) == 0) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the token of the agent")
		return
	}

	out.Ready, out.Token = true, string(secret.Data[key])
	out.Manifest = s.installManifest(&cluster, address, out.Token)
	out.Helm = s.helmCommand(&cluster, address, out.Token)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// installManifest is the manifest of the agent for one cluster, with the Secret of its token.
func (s *Server) installManifest(c *gitopsv1alpha1.Cluster, address, token string) string {
	image := exampleImage
	if s.AgentImage != "" {
		image = "image: " + s.AgentImage
	}
	manifest := strings.NewReplacer(
		exampleImage, image,
		exampleHubURL, "--hub-url="+address,
		exampleNamespace, "--namespace="+c.Namespace,
		exampleCluster, "--cluster="+c.Name,
	).Replace(agentmanifest.Manifest)
	// The Namespace comes first in the manifest, so the Secret can follow everything else.
	return strings.TrimRight(manifest, "\n") + `
---
apiVersion: v1
kind: Secret
metadata:
  name: proacd-agent-token
  namespace: proacd-agent
stringData:
  token: "` + token + `"
`
}

// helmCommand installs the agent of one cluster with its chart. The values go through the standard
// input, so that the token is not in the arguments of a process.
func (s *Server) helmCommand(c *gitopsv1alpha1.Cluster, address, token string) string {
	version := ""
	if s.AgentChartVersion != "" {
		version = " --version " + s.AgentChartVersion
	}
	values := fmt.Sprintf("hubURL: %q\ncluster: %q\nclusterNamespace: %q\ntoken: %q\n", address, c.Name, c.Namespace, token)
	// A hub set up with its own image of the agent, such as one in a private registry.
	if i := strings.LastIndex(s.AgentImage, ":"); i > strings.LastIndex(s.AgentImage, "/") {
		values += fmt.Sprintf("image:\n  repository: %q\n  tag: %q\n", s.AgentImage[:i], s.AgentImage[i+1:])
	}
	return "helm upgrade --install proacd-agent " + agentChart + version +
		" \\\n  --namespace proacd-agent --create-namespace -f - <<'EOF'\n" + values + "EOF"
}
