package api

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/promotion"
)

// maxTemplateFile is the largest template shown in a comparison.
const maxTemplateFile = 64 << 10

type fileChange struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type versionView struct {
	Image     string `json:"image,omitempty"`
	Templates string `json:"templates,omitempty"`
}

// stageChanges is what approving a stage would change.
type stageChanges struct {
	From     string       `json:"from"`
	To       string       `json:"to"`
	Proposal string       `json:"proposal"`
	Current  versionView  `json:"current"`
	Next     versionView  `json:"next"`
	Files    []fileChange `json:"files"`
	// Warning says why the templates could not be compared.
	Warning string `json:"warning,omitempty"`
}

func versionIn(release []byte) versionView {
	var v struct {
		Image     struct{ Tag any }         `json:"image"`
		Templates struct{ Revision string } `json:"templates"`
	}
	if err := yaml.Unmarshal(release, &v); err != nil {
		return versionView{}
	}
	out := versionView{Templates: v.Templates.Revision}
	if tag, ok := v.Image.Tag.(string); ok {
		out.Image = tag
	}
	return out
}

// pipelineChanges shows what would move into a stage from the one before it: the version of the application and,
// when it moves to another commit, the templates that differ.
func (s *Server) pipelineChanges(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var p gitopsv1alpha1.Pipeline
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: r.PathValue("namespace"), Name: r.PathValue("name")}, &p); err != nil {
		notFoundOrFail(w, err)
		return
	}
	project, err := s.getProject(ctx, p.Spec.Project)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the project")
		return
	}
	if project == nil || !s.holdsSomewhere(identity(r), project, auth.PermView) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	i := slices.IndexFunc(p.Spec.Stages, func(st gitopsv1alpha1.Stage) bool { return st.Name == r.PathValue("stage") })
	if i < 1 {
		writeError(w, http.StatusNotFound, "no stage is promoted into this one")
		return
	}
	stage, prev := p.Spec.Stages[i], p.Spec.Stages[i-1]
	repo, err := s.configRepository(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list repositories")
		return
	}
	// Only the release files of this project are read, whatever the pipeline says.
	app, ok := configrepo.ReleaseOf(project.Name, stage.Path)
	_, okPrev := configrepo.ReleaseOf(project.Name, prev.Path)
	if repo == nil || p.Spec.Repository != repo.Name || !ok || !okPrev {
		writeError(w, http.StatusConflict, "this pipeline does not promote an application managed by ProaCD")
		return
	}
	dir, cleanup, err := s.checkoutConfig(ctx, repo)
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not read the configuration repository: "+err.Error())
		return
	}
	defer cleanup()
	// A link is refused: it could point outside the folder.
	read := func(name string) ([]byte, error) {
		full := filepath.Join(dir, filepath.FromSlash(path.Clean("/"+name)))
		if info, err := os.Lstat(full); err != nil {
			return nil, err
		} else if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a file", name)
		}
		return os.ReadFile(full)
	}
	before, err := read(stage.Path)
	if err != nil && !os.IsNotExist(err) {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	after, err := read(prev.Path)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	// The same plan the controller makes, so the identifier is the one that is approved.
	plan, err := promotion.ComputeFile(filepath.Join(dir, path.Clean("/"+prev.Path)), filepath.Join(dir, path.Clean("/"+stage.Path)), path.Clean(stage.Path))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	out := stageChanges{From: prev.Name, To: stage.Name, Proposal: plan.ID, Current: versionIn(before), Next: versionIn(after), Files: []fileChange{}}
	if !plan.Empty() {
		out.Files = append(out.Files, fileChange{Path: configrepo.ReleaseFile, Before: string(before), After: string(after)})
	}
	if out.Current.Templates != out.Next.Templates && out.Current.Templates != "" && out.Next.Templates != "" {
		templates, err := s.templateChanges(ctx, project, app, out.Current.Templates, out.Next.Templates)
		if err != nil {
			out.Warning = err.Error()
		}
		out.Files = append(out.Files, templates...)
	}
	writeJSON(w, http.StatusOK, out)
}

// templateChanges compares the folder of the templates of an application at two commits of its repository.
func (s *Server) templateChanges(ctx context.Context, project *gitopsv1alpha1.Project, appDir, from, to string) ([]fileChange, error) {
	var apps gitopsv1alpha1.ApplicationList
	if err := s.Client.List(ctx, &apps); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(apps.Items, func(a gitopsv1alpha1.Application) bool {
		return a.Spec.Project == project.Name && a.Spec.Source.Values != nil && a.Spec.Source.Values.Path == appDir
	})
	if i < 0 {
		return nil, &fieldError{"the application of this pipeline was not found"}
	}
	source := managedSourceBody{Repository: apps.Items[i].Spec.Source.Repository, Path: apps.Items[i].Spec.Source.Path}
	read := func(revision string) (map[string]string, error) {
		work, dir, _, err := s.fetchTemplates(ctx, project, source, revision)
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.RemoveAll(work) }()
		files := map[string]string{}
		err = filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
			// Links are skipped: one could point outside the repository.
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			if info, err := d.Info(); err != nil || info.Size() > maxTemplateFile {
				return err
			}
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, name)
			files[filepath.ToSlash(rel)] = string(data)
			return err
		})
		return files, err
	}
	old, err := read(from)
	if err != nil {
		return nil, err
	}
	next, err := read(to)
	if err != nil {
		return nil, err
	}
	var changes []fileChange
	for name, content := range next {
		if old[name] != content {
			changes = append(changes, fileChange{Path: name, Before: old[name], After: content})
		}
	}
	for name, content := range old {
		if _, ok := next[name]; !ok {
			changes = append(changes, fileChange{Path: name, Before: content})
		}
	}
	slices.SortFunc(changes, func(a, b fileChange) int { return strings.Compare(a.Path, b.Path) })
	return changes, nil
}
