package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/configrepo"
)

type newEnvironmentBody struct {
	Environment string `json:"environment"`
	// After is the stage the environment comes after in the promotion; empty puts it first.
	After string `json:"after,omitempty"`
	// Values are those of this environment only, as YAML.
	Values string `json:"values,omitempty"`
}

// releasePipelineOf is the pipeline that promotes the application of a folder, or nothing.
func (s *Server) releasePipelineOf(ctx context.Context, m *managedSource) (*gitopsv1alpha1.Pipeline, error) {
	var list gitopsv1alpha1.PipelineList
	if err := s.Client.List(ctx, &list, client.InNamespace(m.app.Namespace)); err != nil {
		return nil, err
	}
	folder := m.app.Spec.Source.Values.Path + "/"
	for i, p := range list.Items {
		if p.Spec.Repository == m.repo.Name && slices.ContainsFunc(p.Spec.Stages, func(st gitopsv1alpha1.Stage) bool { return strings.HasPrefix(st.Path, folder) }) {
			return &list.Items[i], nil
		}
	}
	return nil, nil
}

// placeOf says where the new stage goes and which environment has the version it starts with: the one before it,
// or the one that was first.
func placeOf(p *gitopsv1alpha1.Pipeline, after, fallback string) (int, string, error) {
	if p == nil || len(p.Spec.Stages) == 0 {
		return 0, fallback, nil
	}
	at, from := 0, p.Spec.Stages[0]
	if after != "" {
		i := slices.IndexFunc(p.Spec.Stages, func(st gitopsv1alpha1.Stage) bool { return st.Name == after })
		if i < 0 {
			return 0, "", &fieldError{"the pipeline has no stage " + after}
		}
		at, from = i+1, p.Spec.Stages[i]
	}
	return at, path.Base(path.Dir(from.Path)), nil
}

// insertStage puts the environment in the promotion. Every stage but the first asks for approval, as when the
// application was created.
func insertStage(p *gitopsv1alpha1.Pipeline, at int, environment, release string) {
	stage := gitopsv1alpha1.Stage{Name: environment, Environment: environment, Path: release, RequireHealthy: true}
	if at > 0 {
		stage.Approval = &gitopsv1alpha1.Approval{Required: true}
	} else if len(p.Spec.Stages) > 0 && p.Spec.Stages[0].Approval == nil {
		p.Spec.Stages[0].Approval = &gitopsv1alpha1.Approval{Required: true}
	}
	p.Spec.Stages = slices.Insert(p.Spec.Stages, min(at, len(p.Spec.Stages)), stage)
}

// writeEnvironment creates the files of one more environment in a checkout of the configuration repository. Values
// left there by an earlier time are kept when none are given.
func writeEnvironment(root, dir, environment, values, release string) error {
	folder := filepath.Join(root, filepath.FromSlash(dir), environment)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(folder); err != nil || real != filepath.Join(base, filepath.FromSlash(dir), environment) {
		return errors.New("the folder of the environment is a link")
	}
	files := map[string]string{configrepo.ReleaseFile: release}
	_, err = os.Lstat(filepath.Join(folder, configrepo.ValuesFile))
	switch {
	case strings.TrimSpace(values) != "":
		files[configrepo.ValuesFile] = strings.TrimRight(values, "\n") + "\n"
	case errors.Is(err, os.ErrNotExist):
		files[configrepo.ValuesFile] = "{}\n"
	case err != nil:
		return err
	}
	for name, text := range files {
		file := filepath.Join(folder, name)
		if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file", name)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// addApplicationEnvironment takes a managed application to one more environment: its files, its Application and
// its place in the promotion.
func (s *Server) addApplicationEnvironment(w http.ResponseWriter, r *http.Request) {
	m := s.managed(w, r)
	if m == nil {
		return
	}
	var in newEnvironmentBody
	if !decode(w, r, &in) {
		return
	}
	if len(validation.IsDNS1123Subdomain(in.Environment)) > 0 {
		s.rejected(w, &fieldError{"choose the environment"})
		return
	}
	if _, err := parseValues(in.Values, "the values of "+in.Environment); err != nil {
		s.rejected(w, err)
		return
	}
	dir := m.app.Spec.Source.Values.Path
	app, err := s.applicationForEnvironment(r.Context(), m, in.Environment)
	if err != nil {
		s.rejected(w, err)
		return
	}
	pipeline, err := s.releasePipelineOf(r.Context(), m)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list pipelines")
		return
	}
	if pipeline != nil && slices.ContainsFunc(pipeline.Spec.Stages, func(st gitopsv1alpha1.Stage) bool {
		return st.Name == in.Environment || st.Environment == in.Environment
	}) {
		s.rejected(w, &fieldError{"the pipeline already has the environment " + in.Environment})
		return
	}
	at, from, err := placeOf(pipeline, in.After, path.Dir(m.app.Spec.Source.Values.Files[1]))
	if err != nil {
		s.rejected(w, err)
		return
	}

	var invalid error
	message := fmt.Sprintf("Add %s to %s in project %s", in.Environment, path.Base(dir), m.project.Name)
	err = s.commit(r, m.repo, message, false, func(root string) error {
		source, err := readValues(root, [3]string{dir + "/" + configrepo.ValuesFile, dir + "/" + from + "/" + configrepo.ValuesFile, dir + "/" + from + "/" + configrepo.ReleaseFile})
		if err != nil {
			return err
		}
		invalid = s.renderEnvironment(r.Context(), m, app, root, in, source.Release)
		return invalid
	})
	switch {
	case invalid != nil:
		writeError(w, http.StatusBadRequest, invalid.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "could not write to the configuration repository: "+err.Error())
		return
	}
	if err := s.Client.Create(r.Context(), app); err != nil {
		failed(w, err, "the application "+app.Name)
		return
	}
	if pipeline != nil {
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			var now gitopsv1alpha1.Pipeline
			if err := s.Client.Get(r.Context(), client.ObjectKeyFromObject(pipeline), &now); err != nil {
				return err
			}
			insertStage(&now, at, in.Environment, path.Join(dir, in.Environment, configrepo.ReleaseFile))
			return s.Client.Update(r.Context(), &now)
		})
		if err != nil {
			_ = s.Client.Delete(context.WithoutCancel(r.Context()), app)
			failed(w, err, "the pipeline "+pipeline.Name)
			return
		}
	}
	s.audit(r, "Added an environment to a managed application", "application", app.Name, "project", m.project.Name)
	writeJSON(w, http.StatusCreated, map[string]any{fieldApplication: app.Name})
}

// applicationForEnvironment is the Application of one more environment, like the one it is added from.
func (s *Server) applicationForEnvironment(ctx context.Context, m *managedSource, environment string) (*gitopsv1alpha1.Application, error) {
	spec := *m.app.Spec.DeepCopy()
	spec.Environment, spec.Destination, spec.Paused = environment, gitopsv1alpha1.ApplicationDestination{}, false
	spec.Source.Values.Files = valueFiles(environment)
	if err := s.checkApplication(ctx, m.project, &spec); err != nil {
		return nil, err
	}
	var list gitopsv1alpha1.ApplicationList
	if err := s.Client.List(ctx, &list, client.InNamespace(m.app.Namespace)); err != nil {
		return nil, err
	}
	name := path.Base(spec.Source.Values.Path) + "-" + environment
	for _, a := range list.Items {
		v := a.Spec.Source.Values
		sibling := v != nil && v.Repository == m.repo.Name && v.Path == spec.Source.Values.Path
		switch {
		case a.Name == name:
			return nil, &fieldError{"the application " + name + " already exists"}
		case sibling && a.Spec.Environment == environment:
			return nil, &fieldError{"the application is already in " + environment}
		case sibling && a.Spec.Destination == spec.Destination:
			return nil, &fieldError{"the environments " + a.Spec.Environment + " and " + environment + " deploy to the same cluster and namespace: they would overwrite each other"}
		}
	}
	return &gitopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: m.app.Namespace}, Spec: spec}, nil
}

// renderEnvironment writes the files and makes sure the templates of the version render with them.
func (s *Server) renderEnvironment(ctx context.Context, m *managedSource, app *gitopsv1alpha1.Application, root string, in newEnvironmentBody, release string) error {
	var version struct {
		Templates struct {
			Revision string `json:"revision"`
		} `json:"templates"`
	}
	if err := yaml.Unmarshal([]byte(release), &version); err != nil || version.Templates.Revision == "" {
		return &fieldError{"the version of the application does not say the commit of the templates"}
	}
	if err := writeEnvironment(root, app.Spec.Source.Values.Path, in.Environment, in.Values, release); err != nil {
		return err
	}
	src := m.app.Spec.Source
	work, templates, _, err := s.fetchTemplates(ctx, m.project, managedSourceBody{Repository: src.Repository, Path: src.Path}, version.Templates.Revision)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	if err := renderManaged(ctx, templates, root, app); err != nil {
		return fmt.Errorf("the templates do not render in %s: %w", in.Environment, err)
	}
	return nil
}
