package controller

import (
	"context"
	"os"
	"path/filepath"
	"regexp"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/configrepo"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/render"
)

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// valuesSource is where a managed application keeps its values, ready to be read.
type valuesSource struct {
	source gitopsv1alpha1.ValuesSource
	repo   gitopsv1alpha1.Repository
	auth   *git.Auth
}

// valuesRepository checks that the values of a managed application are in the configuration repository, in the
// folder of its project.
func (r *ApplicationReconciler) valuesRepository(ctx context.Context, project *gitopsv1alpha1.Project, spec gitopsv1alpha1.ApplicationSpec) (*valuesSource, *reasonError) {
	v := &valuesSource{source: *spec.Source.Values}
	if err := r.Get(ctx, types.NamespacedName{Namespace: HubNamespace, Name: v.source.Repository}, &v.repo); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fail("RepositoryNotFound", "configuration repository %q not found", v.source.Repository)
		}
		return nil, fail("RepositoryError", "reading repository: %v", err)
	}
	if !configrepo.Is(&v.repo) {
		return nil, fail("ProjectDenied", "%q is not the configuration repository", v.repo.Name)
	}
	configrepo.Allow(project, &v.repo)
	if err := configrepo.CheckPath(&v.repo, spec.Project, v.source.Path); err != nil {
		return nil, fail("ProjectDenied", "%v", err)
	}
	auth, err := LoadGitAuth(ctx, r.Client, &v.repo)
	if err != nil {
		return nil, fail("RepositoryError", "%v", err)
	}
	v.auth = auth
	return v, nil
}

// fetchManaged reads the values from the configuration repository, then the templates from the repository of the
// application at the commit the values name, and renders them. The revision it returns is the one of the
// configuration, which is what says what should be running.
func (r *ApplicationReconciler) fetchManaged(ctx context.Context, name string, spec gitopsv1alpha1.ApplicationSpec, repo gitopsv1alpha1.Repository, auth *git.Auth, v *valuesSource, cluster render.ClusterInfo) (revision, templates string, objs []*unstructured.Unstructured, rerr *reasonError) {
	fetcher := r.Fetcher
	if fetcher == nil {
		fetcher = &git.Client{Cache: git.Shared}
	}
	tmp, err := os.MkdirTemp("", "proacd-managed-")
	if err != nil {
		return "", "", nil, fail("FetchFailed", "creating work directory: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	config := filepath.Join(tmp, "config")
	revision, err = fetcher.Fetch(fetchCtx, git.Options{URL: v.repo.Spec.URL, Auth: v.auth, InsecureSkipTLSVerify: v.repo.Spec.InsecureSkipTLSVerify}, v.source.TargetRevision, config)
	if err != nil {
		return "", "", nil, fail("FetchFailed", "reading the configuration repository: %v", err)
	}
	values, err := render.Values(filepath.Join(config, filepath.Clean("/"+v.source.Path)), v.source.Files)
	if err != nil {
		return "", "", nil, fail("RenderFailed", "%v", err)
	}
	section, _ := values["templates"].(map[string]any)
	templates, _ = section["revision"].(string)
	if !commitSHA.MatchString(templates) {
		return "", "", nil, fail("NoVersion", "the configuration says no commit of the templates to run (templates.revision)")
	}

	source := filepath.Join(tmp, "source")
	if _, err := fetcher.Fetch(fetchCtx, git.Options{URL: repo.Spec.URL, Auth: auth, InsecureSkipTLSVerify: repo.Spec.InsecureSkipTLSVerify}, templates, source); err != nil {
		return "", "", nil, fail("FetchFailed", "%v", err)
	}
	opts := render.Options{Namespace: spec.Destination.Namespace, Cluster: cluster}
	if h := spec.Source.Helm; h != nil {
		opts.Helm.ReleaseName = h.ReleaseName
	}
	if opts.Helm.ReleaseName == "" {
		opts.Helm.ReleaseName = name
	}
	objs, err = render.Templates(fetchCtx, filepath.Join(source, filepath.Clean("/"+spec.Source.Path)), opts.Helm.ReleaseName, values, opts)
	if err != nil {
		return "", "", nil, fail("RenderFailed", "%v", err)
	}
	return revision, templates, objs, nil
}
