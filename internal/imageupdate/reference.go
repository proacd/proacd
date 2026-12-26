// Package imageupdate finds new versions of container images and writes them into YAML files.
package imageupdate

import (
	"encoding/json"
	"fmt"
	"strings"
)

const dockerHub = "docker.io"

// Normalize gives an image repository its full name, as Docker does: nginx is docker.io/library/nginx. It refuses
// what is not a repository, such as a URL or a reference with a tag.
func Normalize(repository string) (string, error) {
	repository = strings.TrimSpace(repository)
	if repository == "" || strings.ContainsAny(repository, " \t\r\n@?#") || strings.Contains(repository, "://") {
		return "", fmt.Errorf("%q is not an image repository, such as ghcr.io/acme/api", repository)
	}
	host, path, found := strings.Cut(repository, "/")
	if !found || !strings.ContainsAny(host, ".:") && host != "localhost" {
		host, path = dockerHub, repository
	}
	if host == "index.docker.io" || host == "registry-1.docker.io" {
		host = dockerHub
	}
	if host == dockerHub && !strings.Contains(path, "/") {
		path = "library/" + path
	}
	if path == "" || strings.Contains(path, ":") || strings.Contains(path, "..") || strings.Contains(path, "//") {
		return "", fmt.Errorf("%q is not an image repository without a tag, such as ghcr.io/acme/api", repository)
	}
	return host + "/" + path, nil
}

// NormalizeHost gives a registry the name its images carry once normalized.
func NormalizeHost(host string) string {
	return authHost(strings.ToLower(strings.TrimSpace(host)))
}

// Host is the registry of a normalized repository.
func Host(normalized string) string {
	host, _, _ := strings.Cut(normalized, "/")
	return host
}

// Allowed says whether a normalized repository is covered by the patterns of a project. A pattern is a repository,
// or a prefix that ends in *. No pattern allows nothing.
func Allowed(patterns []string, normalized string) bool {
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "*" {
			return true
		}
		if prefix, ok := strings.CutSuffix(p, "*"); ok {
			// The registry must be written in full, or a prefix like "ghcr*" would reach ghcr.evil.example.
			if strings.Contains(prefix, "/") && strings.HasPrefix(normalized, prefix) {
				return true
			}
			continue
		}
		if full, err := Normalize(p); err == nil && full == normalized {
			return true
		}
	}
	return false
}

// Credential signs in to a registry.
type Credential struct {
	Username string
	Password string
}

type dockerConfig struct {
	Auths map[string]struct {
		Username string `json:"username,omitempty"`
		Password string `json:"password,omitempty"`
		Auth     string `json:"auth,omitempty"`
	} `json:"auths"`
}

// authHost is the registry an entry of a Docker configuration is for, which may be written as a URL.
func authHost(key string) string {
	if _, rest, ok := strings.Cut(key, "://"); ok {
		key = rest
	}
	host, _, _ := strings.Cut(key, "/")
	if host == "index.docker.io" || host == "registry-1.docker.io" {
		return dockerHub
	}
	return host
}

// CredentialFor reads the credential of one registry from a .dockerconfigjson document.
func CredentialFor(config []byte, host string) (Credential, error) {
	var c dockerConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return Credential{}, fmt.Errorf("the Secret does not hold a Docker configuration")
	}
	for key, a := range c.Auths {
		if authHost(key) != host {
			continue
		}
		cred := Credential{Username: a.Username, Password: a.Password}
		if cred.Password == "" && a.Auth != "" {
			user, pass, ok := decodeAuth(a.Auth)
			if !ok {
				return Credential{}, fmt.Errorf("the credential of %s cannot be read", host)
			}
			cred = Credential{Username: user, Password: pass}
		}
		return cred, nil
	}
	return Credential{}, fmt.Errorf("the Secret has no credential for %s", host)
}

// DockerConfig builds the .dockerconfigjson document of one registry.
func DockerConfig(host string, c Credential) ([]byte, error) {
	key := host
	if host == dockerHub {
		key = "https://index.docker.io/v1/"
	}
	return json.Marshal(map[string]any{"auths": map[string]any{key: map[string]string{
		"username": c.Username, "password": c.Password, "auth": encodeAuth(c.Username, c.Password),
	}}})
}
