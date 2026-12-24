package render

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// A folder of templates is source text kept by a person, so it is bounded.
const (
	maxTemplateFiles = 300
	maxTemplateBytes = 4 << 20
)

// Templates renders a folder that holds only templates in the syntax of Helm, with no Chart.yaml, using values
// that come from somewhere else. A values.yaml at the top of the folder gives the defaults.
func Templates(ctx context.Context, dir, name string, values map[string]any, opts Options) ([]*unstructured.Unstructured, error) {
	chrt := &chart.Chart{Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: name, Version: "0.1.0"}, Values: map[string]any{}}
	size := int64(0)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !slices.Contains([]string{".yaml", ".yml", ".tpl"}, strings.ToLower(path.Ext(rel))) {
			return nil
		}
		// A link could point outside the checkout.
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is a link or a special file", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if size += info.Size(); size > maxTemplateBytes || len(chrt.Templates) >= maxTemplateFiles {
			return errors.New("the folder of templates is too big")
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if rel == "values.yaml" {
			defaults, err := chartutil.ReadValues(data)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			chrt.Values = defaults
			return nil
		}
		chrt.Templates = append(chrt.Templates, &chart.File{Name: "templates/" + rel, Data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(chrt.Templates) == 0 {
		return nil, errors.New("there is no template (.yaml) in that folder")
	}
	objs, err := renderChart(ctx, chrt, "", values, opts)
	if err != nil {
		return nil, err
	}
	sortObjects(objs)
	return objs, nil
}

// Values reads the value files of dir and merges them in order, the way Helm does with several -f.
func Values(dir string, files []string) (map[string]any, error) {
	out := map[string]any{}
	for _, f := range files {
		// The leading slash makes ".." harmless.
		v, err := chartutil.ReadValuesFile(filepath.Join(dir, filepath.Clean("/"+f)))
		if err != nil {
			return nil, fmt.Errorf("reading values file %s: %w", f, err)
		}
		out = mergeMaps(out, v)
	}
	return out, nil
}
