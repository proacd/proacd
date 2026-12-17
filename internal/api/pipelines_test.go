package api

import (
	"net/http"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

const (
	envs      = "/api/v1/namespaces/" + shopNS + "/environments"
	pipelines = "/api/v1/namespaces/" + shopNS + "/pipelines"
)

func envSpec(project, cluster, ns string) map[string]any {
	return map[string]any{"project": project, "cluster": cluster, "namespace": ns}
}

func TestEnvironmentsAreManagedByProjectAdministrators(t *testing.T) {
	h := newHub(t)
	pam, dana := h.as(t, "pam"), h.as(t, "dana")
	body := map[string]any{"name": "shop-stg", "spec": envSpec("shop", "dev", "shop")}

	if code, _ := h.do(t, "POST", envs, dana, body); code != http.StatusForbidden {
		t.Errorf("a developer cannot create: %d", code)
	}
	code, out := h.do(t, "POST", envs, pam, body)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", envs, pam, body); code != http.StatusConflict {
		t.Errorf("a second one with the same name: %d", code)
	}

	for name, spec := range map[string]map[string]any{
		"no cluster":                     envSpec("shop", "", "shop"),
		"a cluster not in the project":   envSpec("shop", "prod", "shop"),
		"a namespace not in the project": envSpec("shop", "dev", "other"),
		"a cluster that does not exist":  envSpec("shop", "ghost", ""),
		"a bad namespace":                envSpec("shop", "dev", "Shop!"),
	} {
		if code, out := h.do(t, "POST", envs, pam, map[string]any{"name": "bad", "spec": spec}); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if code, _ := h.do(t, "POST", envs, pam, map[string]any{"name": "x", "spec": envSpec("secret", "dev", "")}); code != http.StatusBadRequest {
		t.Errorf("a project the caller does not hold: %d", code)
	}

	// The project cannot change.
	code, out = h.do(t, "PUT", envs+"/shop-stg", pam, map[string]any{"spec": envSpec("shop", "dev", "shop")})
	if code != http.StatusOK {
		t.Fatalf("update: %d %v", code, out)
	}
	if code, _ := h.do(t, "PUT", envs+"/shop-stg", pam, map[string]any{"spec": envSpec("secret", "dev", "")}); code != http.StatusBadRequest {
		t.Errorf("moving to another project: %d", code)
	}
	if code, _ := h.do(t, "DELETE", envs+"/shop-stg", dana, nil); code != http.StatusForbidden {
		t.Errorf("a developer cannot delete: %d", code)
	}
	if code, _ := h.do(t, "DELETE", envs+"/shop-stg", pam, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
}

func stage(name, env string) map[string]any {
	return map[string]any{"name": name, "environment": env, "path": "envs/" + name}
}

func pipelineSpec(stages ...map[string]any) map[string]any {
	return map[string]any{"project": "shop", "repository": "shop-config", "branch": "main", "files": []string{"image.yaml"}, "stages": stages}
}

// wait gives a stage a promoteAfter time.
func wait(stage map[string]any, d string) map[string]any {
	stage["promoteAfter"] = d
	return stage
}

func TestPipelinesAreManagedByProjectAdministrators(t *testing.T) {
	h := newHub(t)
	pam, dana := h.as(t, "pam"), h.as(t, "dana")
	for _, n := range []string{"dev", "stg"} {
		if code, out := h.do(t, "POST", envs, pam, map[string]any{"name": "shop-" + n + "-env", "spec": envSpec("shop", "dev", "shop")}); code != http.StatusCreated {
			t.Fatal(code, out)
		}
	}
	good := pipelineSpec(stage("dev", "shop-dev-env"), wait(stage("stg", "shop-stg-env"), "72h"))

	if code, _ := h.do(t, "POST", pipelines, dana, map[string]any{"name": "shop", "spec": good}); code != http.StatusForbidden {
		t.Errorf("a developer cannot create: %d", code)
	}
	code, out := h.do(t, "POST", pipelines, pam, map[string]any{"name": "shop", "spec": good})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	mut := func(f func(s map[string]any)) map[string]any {
		s := pipelineSpec(stage("dev", "shop-dev-env"), stage("stg", "shop-stg-env"))
		f(s)
		return s
	}
	for name, spec := range map[string]map[string]any{
		"a repository the project does not allow": mut(func(s map[string]any) { s["repository"] = "other-config" }),
		"a repository that does not exist":        mut(func(s map[string]any) { s["repository"] = "ghost" }),
		"no files":                                mut(func(s map[string]any) { s["files"] = []string{" "} }),
		"a file outside":                          mut(func(s map[string]any) { s["files"] = []string{"../x"} }),
		"a bad pattern":                           mut(func(s map[string]any) { s["files"] = []string{"[a"} }),
		"a bad strategy":                          mut(func(s map[string]any) { s["strategy"] = "Merge" }),
		"no stages":                               mut(func(s map[string]any) { s["stages"] = []map[string]any{} }),
		"a repeated stage":                        pipelineSpec(stage("dev", "shop-dev-env"), stage("dev", "shop-stg-env")),
		"a repeated environment":                  pipelineSpec(stage("dev", "shop-dev-env"), stage("stg", "shop-dev-env")),
		"an environment that does not exist":      pipelineSpec(stage("dev", "ghost")),
		"a bad stage name":                        pipelineSpec(stage("Dev!", "shop-dev-env")),
		"no environment":                          pipelineSpec(stage("dev", "")),
		"no path":                                 pipelineSpec(map[string]any{"name": "dev", "environment": "shop-dev-env"}),
		"a path outside":                          pipelineSpec(map[string]any{"name": "dev", "environment": "shop-dev-env", "path": "../x"}),
		"an absolute path":                        pipelineSpec(map[string]any{"name": "dev", "environment": "shop-dev-env", "path": "/etc"}),
		"two stages on one path":                  pipelineSpec(stage("dev", "shop-dev-env"), map[string]any{"name": "stg", "environment": "shop-stg-env", "path": "envs//dev/"}),
		"a wait on the first stage":               pipelineSpec(wait(stage("dev", "shop-dev-env"), "72h")),
		"a negative wait":                         pipelineSpec(stage("dev", "shop-dev-env"), wait(stage("stg", "shop-stg-env"), "-1h")),
		"a bad layout":                            mut(func(s map[string]any) { s["layout"] = "Tree" }),
	} {
		if code, out := h.do(t, "POST", pipelines, pam, map[string]any{"name": "bad", "spec": spec}); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}

	// With the File layout there are no patterns: each stage names its file, and the files list is dropped.
	fileLayout := mut(func(s map[string]any) {
		s["layout"] = "File"
		s["files"] = []string{}
		s["stages"] = []map[string]any{
			{"name": "dev", "environment": "shop-dev-env", "path": "charts/app/values-dev.yaml"},
			{"name": "stg", "environment": "shop-stg-env", "path": "charts/app/values-stg.yaml"},
		}
	})
	if code, out := h.do(t, "POST", pipelines, pam, map[string]any{"name": "helm", "spec": fileLayout}); code != http.StatusCreated {
		t.Fatalf("File layout: %d %v", code, out)
	}
	var helm gitopsv1alpha1.Pipeline
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "helm"}, &helm)
	if helm.Spec.Layout != "File" || len(helm.Spec.Files) != 0 || helm.Spec.Stages[1].Path != "charts/app/values-stg.yaml" {
		t.Errorf("helm = %+v", helm.Spec)
	}
	h.do(t, "DELETE", pipelines+"/helm", pam, nil)

	// An environment of another project is refused.
	foreign := &gitopsv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: shopNS}, Spec: gitopsv1alpha1.EnvironmentSpec{Project: "secret", Cluster: "dev"}}
	if err := h.c.Create(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	if code, out := h.do(t, "POST", pipelines, pam, map[string]any{"name": "bad", "spec": pipelineSpec(stage("dev", "foreign"))}); code != http.StatusBadRequest || !strings.Contains(toJSON(out), "another project") {
		t.Errorf("foreign environment: %d %v", code, out)
	}

	// Approval groups are cleaned, and an approval that asks for nothing is dropped.
	spec := mut(func(s map[string]any) {
		s["strategy"] = "PullRequest"
		s["stages"] = []map[string]any{
			stage("dev", "shop-dev-env"),
			{"name": "stg", "environment": "shop-stg-env", "path": "envs/stg", "approval": map[string]any{"required": true, "groups": []string{" shop-admins ", "shop-admins", ""}}},
		}
	})
	if code, out := h.do(t, "PUT", pipelines+"/shop", pam, map[string]any{"spec": spec}); code != http.StatusOK {
		t.Fatalf("update: %d %v", code, out)
	}
	var p gitopsv1alpha1.Pipeline
	_ = h.c.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "shop"}, &p)
	if p.Spec.Strategy != "PullRequest" || len(p.Spec.Stages[1].Approval.Groups) != 1 || p.Spec.Stages[1].Approval.Groups[0] != "shop-admins" {
		t.Errorf("spec = %+v", p.Spec)
	}
	moved := mut(func(s map[string]any) { s["project"] = "secret" })
	if code, _ := h.do(t, "PUT", pipelines+"/shop", pam, map[string]any{"spec": moved}); code != http.StatusBadRequest {
		t.Errorf("moving to another project: %d", code)
	}

	// An environment a pipeline uses cannot be deleted; after the pipeline goes, it can.
	if code, out := h.do(t, "DELETE", envs+"/shop-dev-env", pam, nil); code != http.StatusConflict || !strings.Contains(toJSON(out), "shop") {
		t.Errorf("delete in use: %d %v", code, out)
	}
	if code, _ := h.do(t, "DELETE", pipelines+"/shop", dana, nil); code != http.StatusForbidden {
		t.Errorf("a developer cannot delete: %d", code)
	}
	if code, _ := h.do(t, "DELETE", pipelines+"/shop", pam, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	if code, _ := h.do(t, "DELETE", envs+"/shop-dev-env", pam, nil); code != http.StatusNoContent {
		t.Errorf("delete env after: %d", code)
	}
}

func TestPipelineKeepsTheTokenOfTheGitHostInASecret(t *testing.T) {
	h := newHub(t)
	pam, dana := h.as(t, "pam"), h.as(t, "dana")
	for _, n := range []string{"dev", "stg"} {
		if code, out := h.do(t, "POST", envs, pam, map[string]any{"name": "shop-" + n + "-env", "spec": envSpec("shop", "dev", "shop")}); code != http.StatusCreated {
			t.Fatal(code, out)
		}
	}
	spec := func() map[string]any {
		s := pipelineSpec(stage("dev", "shop-dev-env"), stage("stg", "shop-stg-env"))
		s["strategy"] = "PullRequest"
		return s
	}
	secretKey := types.NamespacedName{Namespace: shopNS, Name: "shop-pull-request"}
	token := func() string {
		var secret corev1.Secret
		if err := h.c.Get(t.Context(), secretKey, &secret); err != nil {
			return ""
		}
		return string(secret.Data["token"])
	}
	settings := func() *gitopsv1alpha1.PullRequestSettings {
		var p gitopsv1alpha1.Pipeline
		if err := h.c.Get(t.Context(), types.NamespacedName{Namespace: shopNS, Name: "shop"}, &p); err != nil {
			t.Fatal(err)
		}
		return p.Spec.PullRequest
	}

	t.Run("a token with spaces is refused", func(t *testing.T) {
		if code, _ := h.do(t, "POST", pipelines, pam, map[string]any{"name": "shop", "spec": spec(), "pullRequestToken": "glpat abc"}); code != http.StatusBadRequest {
			t.Errorf("status = %d", code)
		}
	})
	t.Run("a developer cannot set it", func(t *testing.T) {
		if code, _ := h.do(t, "POST", pipelines, dana, map[string]any{"name": "shop", "spec": spec(), "pullRequestToken": "glpat-abc"}); code != http.StatusForbidden {
			t.Errorf("status = %d", code)
		}
	})

	t.Run("it is kept in a Secret and never sent back", func(t *testing.T) {
		code, out := h.do(t, "POST", pipelines, pam, map[string]any{"name": "shop", "spec": spec(), "pullRequestToken": "  glpat-abc\n"})
		if code != http.StatusCreated {
			t.Fatalf("create: %d %v", code, out)
		}
		if strings.Contains(toJSON(out), "glpat") {
			t.Errorf("the answer carries the token: %v", out)
		}
		if got := token(); got != "glpat-abc" {
			t.Errorf("token = %q", got)
		}
		if ref := settings(); ref == nil || ref.SecretRef == nil || ref.SecretRef.Name != "shop-pull-request" {
			t.Errorf("settings = %+v", ref)
		}
	})

	t.Run("saving without a token keeps the one that is there", func(t *testing.T) {
		if code, out := h.do(t, "PUT", pipelines+"/shop", pam, map[string]any{"spec": spec()}); code != http.StatusOK {
			t.Fatalf("update: %d %v", code, out)
		}
		if token() != "glpat-abc" || settings() == nil {
			t.Errorf("token = %q, settings = %+v", token(), settings())
		}
	})

	t.Run("a spec that points at another Secret is not followed", func(t *testing.T) {
		s := spec()
		s["pullRequest"] = map[string]any{"secretRef": map[string]any{"name": "somebody-elses"}}
		if code, out := h.do(t, "PUT", pipelines+"/shop", pam, map[string]any{"spec": s}); code != http.StatusOK {
			t.Fatalf("update: %d %v", code, out)
		}
		if ref := settings(); ref == nil || ref.SecretRef.Name != "shop-pull-request" {
			t.Errorf("settings = %+v", ref)
		}
	})

	t.Run("a new token replaces it", func(t *testing.T) {
		if code, out := h.do(t, "PUT", pipelines+"/shop", pam, map[string]any{"spec": spec(), "pullRequestToken": "glpat-new"}); code != http.StatusOK {
			t.Fatalf("update: %d %v", code, out)
		}
		if got := token(); got != "glpat-new" {
			t.Errorf("token = %q", got)
		}
	})

	t.Run("it can be removed", func(t *testing.T) {
		if code, out := h.do(t, "PUT", pipelines+"/shop", pam, map[string]any{"spec": spec(), "removePullRequestToken": true}); code != http.StatusOK {
			t.Fatalf("update: %d %v", code, out)
		}
		if token() != "" || settings() != nil {
			t.Errorf("token = %q, settings = %+v", token(), settings())
		}
	})

	t.Run("a Secret ProaCD did not make is never overwritten", func(t *testing.T) {
		foreign := &corev1.Secret{ObjectMeta: secretMeta(secretKey), Data: map[string][]byte{"token": []byte("not-ours")}}
		if err := h.c.Create(t.Context(), foreign); err != nil {
			t.Fatal(err)
		}
		if code, _ := h.do(t, "PUT", pipelines+"/shop", pam, map[string]any{"spec": spec(), "pullRequestToken": "glpat-x"}); code != http.StatusBadRequest {
			t.Errorf("status = %d", code)
		}
		if token() != "not-ours" {
			t.Errorf("token = %q", token())
		}
		_ = h.c.Delete(t.Context(), foreign)
	})

	t.Run("it goes away with the pipeline", func(t *testing.T) {
		if code, _ := h.do(t, "PUT", pipelines+"/shop", pam, map[string]any{"spec": spec(), "pullRequestToken": "glpat-again"}); code != http.StatusOK {
			t.Fatal(code)
		}
		if code, _ := h.do(t, "DELETE", pipelines+"/shop", pam, nil); code != http.StatusNoContent {
			t.Fatal(code)
		}
		if token() != "" {
			t.Errorf("the Secret is still there")
		}
	})
}

func secretMeta(key types.NamespacedName) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}
}
