package imageupdate

import (
	"testing"
)

func TestNormalizeAndAllowed(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                 "docker.io/library/nginx",
		"acme/api":              "docker.io/acme/api",
		"index.docker.io/nginx": "docker.io/library/nginx",
		"ghcr.io/acme/api":      "ghcr.io/acme/api",
		"localhost:5000/api":    "localhost:5000/api",
	} {
		if got, err := Normalize(in); err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "nginx:1.2", "https://ghcr.io/a", "ghcr.io/a@sha256:1", "ghcr.io/../a"} {
		if _, err := Normalize(bad); err == nil {
			t.Errorf("Normalize(%q) was accepted", bad)
		}
	}
	allowed := []string{"ghcr.io/acme/*", "nginx"}
	for repo, want := range map[string]bool{
		"ghcr.io/acme/api": true, "docker.io/library/nginx": true,
		"ghcr.io/other/api": false, "ghcr.io.evil.example/acme/api": false,
	} {
		if Allowed(allowed, repo) != want {
			t.Errorf("Allowed(%q) = %v", repo, !want)
		}
	}
	if Allowed(nil, "docker.io/library/nginx") || Allowed([]string{"ghcr*"}, "ghcr.evil.example/a") {
		t.Error("allowed something it must not")
	}
}

func TestSelector(t *testing.T) {
	tags := []string{"latest", "1.2.0", "1.10.0", "1.9.0", "2.0.0", "1.11.0-rc.1", "main-9", "main-10"}
	sem, _ := NewSelector(Policy{Semver: ">=1.0.0 <2.0.0"})
	if got, _ := sem.Newest(tags); got != "1.10.0" {
		t.Errorf("semver newest = %q", got)
	}
	if sem.Newer("1.2.0", "1.9.0") || !sem.Newer("1.10.0", "latest") {
		t.Error("semver must not lower a version, and replaces latest")
	}
	// The id of a CI pipeline is not a version: it is never chosen, and one already written is replaced.
	ci, _ := NewSelector(Policy{Semver: ">=v1.0.0"})
	if got, _ := ci.Newest([]string{"v3.37.1", "34042994", "v3.4"}); got != "v3.37.1" {
		t.Errorf("newest beside a pipeline id = %q", got)
	}
	if !ci.Newer("v3.37.1", "34042994") {
		t.Error("a pipeline id written before must be replaced by a version")
	}
	pat, _ := NewSelector(Policy{Pattern: `^main-(\d+)$`})
	if got, _ := pat.Newest(tags); got != "main-10" {
		t.Errorf("pattern newest = %q", got)
	}
	for _, p := range []Policy{{}, {Semver: "x y"}, {Pattern: "main"}, {Semver: "*", Pattern: "(1)"}} {
		if _, err := NewSelector(p); err == nil {
			t.Errorf("policy %+v was accepted", p)
		}
	}
}

func TestSetValueChangesOnlyTheValue(t *testing.T) {
	tests := []struct{ name, in, key, value, want string }{
		{"quoted, with comments", "# top\nimage:\n  tag: \"1.0.0\"  # keep\n  repo: a\n", "image.tag", "1.1.0",
			"# top\nimage:\n  tag: \"1.1.0\"  # keep\n  repo: a\n"},
		{"a number stays a text", "tag: abc\n", "tag", "1.10", "tag: \"1.10\"\n"},
		{"a container by name", "spec:\n  containers:\n    - name: side\n      image: s:1\n    - name: api\n      image: a:1\n",
			"spec.containers[name=api].image", "a:2", "spec:\n  containers:\n    - name: side\n      image: s:1\n    - name: api\n      image: a:2\n"},
		{"the second document", "kind: A\n---\nkind: B\nv: x\n", "v", "y", "kind: A\n---\nkind: B\nv: y\n"},
		{"after accents on the line", "{nota: ação, tag: a1}\n", "tag", "b2", "{nota: ação, tag: b2}\n"},
	}
	for _, tc := range tests {
		got, err := SetValue([]byte(tc.in), tc.key, tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: got %q, %v", tc.name, got, err)
		}
	}
	if _, err := SetValue([]byte("a: 1\n"), "b", "2"); err == nil {
		t.Error("a missing key was accepted")
	}
	if _, err := SetValue([]byte("a: |\n  x\n"), "a", "y"); err == nil {
		t.Error("a block scalar was rewritten")
	}
}

func TestCredentials(t *testing.T) {
	config, err := DockerConfig("docker.io", Credential{Username: "u", Password: "p:w"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := CredentialFor(config, "docker.io")
	if err != nil || c.Username != "u" || c.Password != "p:w" {
		t.Errorf("credential = %+v, %v", c, err)
	}
	if _, err := CredentialFor(config, "ghcr.io"); err == nil {
		t.Error("a credential was used for another registry")
	}
	only := []byte(`{"auths":{"ghcr.io":{"auth":"` + encodeAuth("a", "b") + `"}}}`)
	if c, err := CredentialFor(only, "ghcr.io"); err != nil || c.Password != "b" {
		t.Errorf("auth field: %+v, %v", c, err)
	}
}
