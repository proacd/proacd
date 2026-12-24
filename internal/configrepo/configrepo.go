// Package configrepo is the repository ProaCD writes the values and versions of managed applications to.
package configrepo

import (
	"errors"
	"fmt"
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

	markerText = "# This repository is written by ProaCD.\nlayout: 1\n"
)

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

// ReleaseOf is the folder of the application whose release.yaml of one environment p is, inside the project.
func ReleaseOf(project, p string) (string, bool) {
	clean := strings.TrimPrefix(path.Clean("/"+p), "/")
	app := AppOf(clean)
	ok := strings.HasPrefix(app, ProjectDir(project)+"/") && path.Base(clean) == ReleaseFile && path.Dir(path.Dir(clean)) == app
	return app, ok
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

// App is a new managed application: what is common to its environments, the version it starts with and what is
// different in each one. The templates stay in the repository of the application.
type App struct {
	Name string
	// Values are common to every environment.
	Values map[string]any
	Tag    string
	// Templates is the commit of the templates every environment starts with.
	Templates string
	// Environments maps an environment to its own values, as YAML text.
	Environments map[string]string
}

// Release is the version an environment runs: this file is what a promotion copies.
func Release(tag, templates string) ([]byte, error) {
	return yaml.Marshal(map[string]any{"image": map[string]any{"tag": tag}, "templates": map[string]any{"revision": templates}})
}

// Write creates the folder of the application.
func Write(root, project string, app App) error {
	dir := filepath.Join(root, filepath.FromSlash(AppDir(project, app.Name)))
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("the folder %s already exists in the configuration repository", AppDir(project, app.Name))
	}
	common, err := yaml.Marshal(app.Values)
	if err != nil {
		return err
	}
	release, err := Release(app.Tag, app.Templates)
	if err != nil {
		return err
	}
	files := map[string][]byte{ValuesFile: common}
	for env, values := range app.Environments {
		if strings.TrimSpace(values) == "" {
			values = "{}\n"
		}
		files[path.Join(env, ValuesFile)] = []byte(strings.TrimRight(values, "\n") + "\n")
		files[path.Join(env, ReleaseFile)] = release
	}
	for name, data := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(file, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
