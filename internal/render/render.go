// Package render turns a directory of sources (plain YAML, a Helm chart or a
// Kustomize overlay) into a list of Kubernetes objects.
package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

// Source kinds understood by the renderer.
const (
	TypeDirectory = "Directory"
	TypeHelm      = "Helm"
	TypeKustomize = "Kustomize"
)

// Options tune a render.
type Options struct {
	// Type forces the renderer. Empty means detect it from the directory.
	Type string
	// Namespace is the target namespace, used by Helm templates.
	Namespace string
	// Helm holds Helm specific options.
	Helm HelmOptions
	// Cluster describes the cluster the result is for. Empty fields keep Helm's defaults.
	Cluster ClusterInfo
}

// ClusterInfo is what a Helm chart can ask about the cluster it is installed in.
type ClusterInfo struct {
	// KubeVersion is the Kubernetes version, for example v1.33.1. It decides whether a chart's
	// kubeVersion constraint is met.
	KubeVersion string
	// APIVersions lists the group/version pairs the cluster serves ("apps/v1", "v1"), as
	// .Capabilities.APIVersions.Has reports them.
	APIVersions []string
}

// HelmOptions are the Helm specific options.
type HelmOptions struct {
	// ReleaseName overrides the release name. Defaults to the directory name.
	ReleaseName string
	// ValueFiles are paths relative to the chart directory, merged in order.
	ValueFiles []string
}

// Detect returns the renderer to use for dir.
func Detect(dir string) string {
	for _, name := range []string{"kustomization.yaml", "kustomization.yml", "Kustomization"} {
		if exists(filepath.Join(dir, name)) {
			return TypeKustomize
		}
	}
	if exists(filepath.Join(dir, "Chart.yaml")) {
		return TypeHelm
	}
	return TypeDirectory
}

// Render renders dir and returns its objects in a stable order.
func Render(ctx context.Context, dir string, opts Options) ([]*unstructured.Unstructured, error) {
	if info, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("source path: %w", err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("source path %s is not a directory", dir)
	}

	kind := opts.Type
	if kind == "" {
		kind = Detect(dir)
	}

	var (
		objs []*unstructured.Unstructured
		err  error
	)
	switch kind {
	case TypeDirectory:
		objs, err = renderDirectory(dir)
	case TypeKustomize:
		objs, err = renderKustomize(dir)
	case TypeHelm:
		objs, err = renderHelm(ctx, dir, opts)
	default:
		return nil, fmt.Errorf("unknown source type %q", kind)
	}
	if err != nil {
		return nil, err
	}

	sortObjects(objs)
	return objs, nil
}

func renderDirectory(dir string) ([]*unstructured.Unstructured, error) {
	var objs []*unstructured.Unstructured
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".yaml", ".yml", ".json":
		default:
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		parsed, err := decode(data)
		if err != nil {
			rel, _ := filepath.Rel(dir, path)
			return fmt.Errorf("%s: %w", rel, err)
		}
		objs = append(objs, parsed...)
		return nil
	})
	return objs, err
}

var kustomizeBuild sync.Mutex

func renderKustomize(dir string) ([]*unstructured.Unstructured, error) {
	// Kustomize keeps the schemas it knows in global variables, which two builds at once would corrupt.
	kustomizeBuild.Lock()
	defer kustomizeBuild.Unlock()
	k := krusty.MakeKustomizer(krusty.MakeDefaultOptions())
	resMap, err := k.Run(filesys.MakeFsOnDisk(), dir)
	if err != nil {
		return nil, fmt.Errorf("kustomize build: %w", err)
	}
	data, err := resMap.AsYaml()
	if err != nil {
		return nil, fmt.Errorf("kustomize output: %w", err)
	}
	return decode(data)
}

func renderHelm(ctx context.Context, dir string, opts Options) ([]*unstructured.Unstructured, error) {
	chrt, err := loader.Load(dir)
	if err != nil {
		return nil, fmt.Errorf("loading chart: %w", err)
	}
	return renderChart(ctx, chrt, dir, nil, opts)
}

// Chart renders a packaged Helm chart (a .tgz) with the values given, the same way a chart of a repository is.
func Chart(ctx context.Context, archive []byte, values map[string]any, opts Options) ([]*unstructured.Unstructured, error) {
	chrt, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("loading chart: %w", err)
	}
	objs, err := renderChart(ctx, chrt, "", values, opts)
	if err != nil {
		return nil, err
	}
	sortObjects(objs)
	return objs, nil
}

// renderChart is helm template. dir is where the value files named in opts are; extra values win over them.
func renderChart(ctx context.Context, chrt *chart.Chart, dir string, extra map[string]any, opts Options) ([]*unstructured.Unstructured, error) {
	if err := action.CheckDependencies(chrt, chrt.Metadata.Dependencies); err != nil {
		return nil, fmt.Errorf("chart dependencies are missing, commit the charts/ directory: %w", err)
	}

	values := map[string]any{}
	for _, f := range opts.Helm.ValueFiles {
		path := filepath.Join(dir, filepath.Clean("/"+f))
		v, err := chartutil.ReadValuesFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading values file %s: %w", f, err)
		}
		values = mergeMaps(values, v)
	}
	values = mergeMaps(values, extra)

	cfg := &action.Configuration{
		Releases:   storage.Init(driver.NewMemory()),
		KubeClient: &kubefake.PrintingKubeClient{Out: io.Discard},
		Log:        func(string, ...any) {},
	}
	install := action.NewInstall(cfg)
	install.DryRun = true
	install.ClientOnly = true
	install.Replace = true
	install.IncludeCRDs = true
	install.DisableHooks = true
	install.ReleaseName = opts.Helm.ReleaseName
	if install.ReleaseName == "" {
		install.ReleaseName = chrt.Name()
		if dir != "" {
			install.ReleaseName = filepath.Base(dir)
		}
	}
	if v := opts.Cluster.KubeVersion; v != "" {
		if kv, err := chartutil.ParseKubeVersion(v); err == nil {
			install.KubeVersion = kv
		}
	}
	if len(opts.Cluster.APIVersions) > 0 {
		install.APIVersions = chartutil.VersionSet(opts.Cluster.APIVersions)
	}
	install.Namespace = opts.Namespace
	if install.Namespace == "" {
		install.Namespace = "default"
	}

	rel, err := install.RunWithContext(ctx, chrt, values)
	if err != nil {
		return nil, fmt.Errorf("helm template: %w", err)
	}
	return decode([]byte(rel.Manifest))
}

// decode reads every YAML or JSON document in data. Empty documents are skipped
// and List kinds are expanded into their items.
func decode(data []byte) ([]*unstructured.Unstructured, error) {
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	var objs []*unstructured.Unstructured
	for {
		raw := map[string]any{}
		if err := dec.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				return objs, nil
			}
			return nil, err
		}
		if len(raw) == 0 {
			continue
		}
		obj := &unstructured.Unstructured{Object: raw}
		if obj.GetKind() == "" {
			return nil, errors.New("document without kind")
		}
		if obj.IsList() {
			if err := obj.EachListItem(func(item runtime.Object) error {
				u, ok := item.(*unstructured.Unstructured)
				if !ok {
					return errors.New("unexpected list item")
				}
				objs = append(objs, u)
				return nil
			}); err != nil {
				return nil, err
			}
			continue
		}
		objs = append(objs, obj)
	}
}

func sortObjects(objs []*unstructured.Unstructured) {
	slices.SortStableFunc(objs, func(a, b *unstructured.Unstructured) int {
		if c := strings.Compare(a.GetAPIVersion()+a.GetKind(), b.GetAPIVersion()+b.GetKind()); c != 0 {
			return c
		}
		if c := strings.Compare(a.GetNamespace(), b.GetNamespace()); c != 0 {
			return c
		}
		return strings.Compare(a.GetName(), b.GetName())
	})
}

func mergeMaps(dst, src map[string]any) map[string]any {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				dst[k] = mergeMaps(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
	return dst
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
