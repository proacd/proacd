package api

import (
	"testing"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

func watched(name, repository string) gitopsv1alpha1.ImageUpdate {
	return gitopsv1alpha1.ImageUpdate{
		Name: name, Repository: repository,
		Policy: gitopsv1alpha1.ImagePolicy{Semver: "^1"},
		Write:  gitopsv1alpha1.ImageWrite{File: "image.yaml", Key: "image.tag"},
	}
}

func TestCheckImages(t *testing.T) {
	project := &gitopsv1alpha1.Project{Spec: gitopsv1alpha1.ProjectSpec{AllowedImages: []string{"ghcr.io/acme/*"}}}
	ok := &gitopsv1alpha1.PipelineSpec{Images: []gitopsv1alpha1.ImageUpdate{watched("api", "ghcr.io/acme/api")}}
	if err := checkImages(project, ok); err != nil {
		t.Fatal(err)
	}
	outside := watched("api", "ghcr.io/other/api")
	escaping := watched("api", "ghcr.io/acme/api")
	escaping.Write.File = "../x.yaml"
	for name, img := range map[string]gitopsv1alpha1.ImageUpdate{"not allowed": outside, "a path that leaves": escaping} {
		if err := checkImages(project, &gitopsv1alpha1.PipelineSpec{Images: []gitopsv1alpha1.ImageUpdate{img}}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestSavedRegistryPasswordStaysWithItsServer(t *testing.T) {
	saved := watched("api", "ghcr.io/acme/api")
	saved.SecretRef = &gitopsv1alpha1.SecretReference{Name: "p-image-api"}
	secretOf := func(img gitopsv1alpha1.ImageUpdate, in pipelineBody) string {
		p := &gitopsv1alpha1.Pipeline{Spec: gitopsv1alpha1.PipelineSpec{Images: []gitopsv1alpha1.ImageUpdate{img}}}
		p.Name = "p"
		if err := setImageSecrets(p, []gitopsv1alpha1.ImageUpdate{saved}, &in); err != nil {
			t.Fatal(err)
		}
		if ref := p.Spec.Images[0].SecretRef; ref != nil {
			return ref.Name
		}
		return ""
	}
	// What the client points at is ignored.
	sent := watched("api", "ghcr.io/acme/api2")
	sent.SecretRef = &gitopsv1alpha1.SecretReference{Name: "another"}
	if got := secretOf(sent, pipelineBody{}); got != "p-image-api" {
		t.Errorf("same server: %q", got)
	}
	clear := watched("api", "ghcr.io/acme/api")
	clear.PlainHTTP = true
	for name, img := range map[string]gitopsv1alpha1.ImageUpdate{"another server": watched("api", "evil.example/acme/api"), "without TLS": clear} {
		if got := secretOf(img, pipelineBody{}); got != "" {
			t.Errorf("%s kept the password", name)
		}
	}
	if got := secretOf(watched("api", "ghcr.io/acme/api"), pipelineBody{RemoveImageCredentials: []string{"api"}}); got != "" {
		t.Errorf("removed: %q", got)
	}
}
