// Package configrepo is the repository ProaCD writes the configuration of applications to: its layout, and
// the chart applications created in the interface start from.
package configrepo

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

const (
	// Annotation marks the Repository that ProaCD writes configuration to. Its value is "true".
	Annotation = "gitops.proacd.io/config-repository"
	// BranchAnnotation holds the branch ProaCD reads and writes in that repository.
	BranchAnnotation = "gitops.proacd.io/config-branch"
	// Marker is the file that says a repository holds ProaCD configuration.
	Marker = "proacd.yaml"

	// DefaultBranch is the branch used when none is chosen.
	DefaultBranch = "main"

	// ValuesFile and ReleaseFile are the files of an environment: its own values, and the version it runs.
	ValuesFile  = "values.yaml"
	ReleaseFile = "release.yaml"

	chartVersion = "1.0.0"
	markerText   = "# This repository is written by ProaCD.\nlayout: 1\n"
)

//go:embed chart/templates
var chart embed.FS

// ErrNotEmpty is returned for a repository that has files of its own.
var ErrNotEmpty = errors.New("the repository is not empty: ProaCD only writes to a new repository, or to one it wrote before")

// Is says whether the Repository is the one ProaCD writes configuration to.
func Is(repo *gitopsv1alpha1.Repository) bool { return repo.Annotations[Annotation] == "true" }

// Branch is the branch of the configuration repository.
func Branch(repo *gitopsv1alpha1.Repository) string {
	if b := repo.Annotations[BranchAnnotation]; b != "" {
		return b
	}
	return DefaultBranch
}

// ProjectDir is the folder of the repository a project is confined to.
func ProjectDir(project string) string { return path.Join("projects", project) }

// AppDir is the folder of an application, relative to the root of the repository.
func AppDir(project, app string) string { return path.Join(ProjectDir(project), "apps", app) }

// AppOf is the folder of the application a path of the repository belongs to, or empty when it is in none.
func AppOf(p string) string {
	parts := strings.Split(strings.TrimPrefix(path.Clean("/"+p), "/"), "/")
	if len(parts) < 4 || parts[0] != "projects" || parts[2] != "apps" {
		return ""
	}
	return path.Join(parts[:4]...)
}

// CheckPath refuses a path of the configuration repository outside the folder of the project. Other
// repositories are not restricted. Without this, one project could deploy, and so read, the configuration
// of another.
func CheckPath(repo *gitopsv1alpha1.Repository, project, p string) error {
	if !Is(repo) {
		return nil
	}
	// The leading slash resolves "..", the same way the path is resolved inside a checkout.
	clean := strings.TrimPrefix(path.Clean("/"+p), "/")
	if !strings.HasPrefix(clean, ProjectDir(project)+"/") {
		return fmt.Errorf("in the configuration repository, project %q may only use paths inside %s/", project, ProjectDir(project))
	}
	return nil
}

// Allow gives the project the use of the configuration repository, whatever its list of repositories says:
// every project has its own folder there. It changes only the copy it is given.
func Allow(project *gitopsv1alpha1.Project, repo *gitopsv1alpha1.Repository) {
	if Is(repo) && !slices.Contains(project.Spec.SourceRepositories, repo.Name) {
		project.Spec.SourceRepositories = append(slices.Clone(project.Spec.SourceRepositories), repo.Name)
	}
}

// Prepare turns a checkout into a configuration repository. A repository that already is one is left as it
// is, and one with other files is refused.
func Prepare(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, Marker)); err == nil {
		return nil
	}
	for _, e := range entries {
		// What Git hosts put in a new repository does not count.
		name := strings.ToUpper(e.Name())
		if e.Name() == ".git" || e.Name() == ".gitignore" || strings.HasPrefix(name, "README") || strings.HasPrefix(name, "LICENSE") {
			continue
		}
		return ErrNotEmpty
	}
	return os.WriteFile(filepath.Join(dir, Marker), []byte(markerText), 0o644)
}

// App is an application that starts from the chart of ProaCD.
type App struct {
	Name         string
	Image        string
	Tag          string
	Port         int
	Env          map[string]string
	Environments []Environment
}

// Environment is what differs in one environment.
type Environment struct {
	Name     string
	Replicas int
	Domain   string
}

// Write creates the folder of the application: a chart of its own, so the repository alone says what runs and
// a new version of ProaCD changes nothing, and the files of each environment.
func Write(root, project string, app App) error {
	dir := filepath.Join(root, filepath.FromSlash(AppDir(project, app.Name)))
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("the folder %s already exists in the configuration repository", AppDir(project, app.Name))
	}
	if err := fs.WalkDir(chart, "chart", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := chart.ReadFile(p)
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(p, "chart/"))), data)
	}); err != nil {
		return err
	}

	env := app.Env
	if env == nil {
		env = map[string]string{}
	}
	files := map[string]any{
		"Chart.yaml": map[string]any{"apiVersion": "v2", "name": app.Name, "version": chartVersion, "description": "A web service, created with ProaCD"},
		ValuesFile: map[string]any{
			"image": map[string]any{"repository": app.Image}, "port": app.Port, "replicas": 1, "domain": "", "healthPath": "",
			"env": env, "envFrom": []any{}, "resources": map[string]any{}, "imagePullSecrets": []any{},
			"ingress": map[string]any{"className": "", "tlsSecret": "", "annotations": map[string]any{}},
		},
	}
	for _, e := range app.Environments {
		files[path.Join(e.Name, ValuesFile)] = map[string]any{"replicas": e.Replicas, "domain": e.Domain}
		files[path.Join(e.Name, ReleaseFile)] = map[string]any{"image": map[string]any{"tag": app.Tag}}
	}
	for name, content := range files {
		data, err := yaml.Marshal(content)
		if err != nil {
			return err
		}
		if err := writeFile(filepath.Join(dir, filepath.FromSlash(name)), data); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}
