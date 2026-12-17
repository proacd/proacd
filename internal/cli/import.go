package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/proacd/proacd/internal/importer"
)

func importCmd(e *Env) *cobra.Command {
	imp := &cobra.Command{Use: "import", Short: "Import resources from another tool"}

	var files, clusterMap []string
	var strict bool
	var hubNamespace string
	argo := &cobra.Command{
		Use:   "argocd",
		Short: "Convert ArgoCD resources into ProaCD resources",
		Long: "Reads ArgoCD Applications, AppProjects and the repository and cluster Secrets from YAML,\n" +
			"and writes the equivalent ProaCD resources to the standard output, ready for kubectl apply.\n" +
			"What cannot be carried over is listed on the standard error. Credentials are never read into the output.\n\n" +
			"Export from a cluster with:\n" +
			"  kubectl -n argocd get applications.argoproj.io,appprojects.argoproj.io -o yaml | proa import argocd -f -\n" +
			"Add the repository and cluster Secrets to the input to import repositories and cluster names:\n" +
			"  kubectl -n argocd get secrets -l 'argocd.argoproj.io/secret-type in (repository,cluster)' -o yaml",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(files) == 0 {
				return errors.New("pass the manifests with -f FILE (or -f - for the standard input)")
			}
			names, err := parseClusterMap(clusterMap)
			if err != nil {
				return err
			}
			var docs = make([]io.Reader, 0, len(files))
			for _, name := range files {
				if name == "-" {
					docs = append(docs, e.In, strings.NewReader("\n---\n"))
					continue
				}
				fh, err := os.Open(name)
				if err != nil {
					return err
				}
				defer func() { _ = fh.Close() }()
				docs = append(docs, fh, strings.NewReader("\n---\n"))
			}
			objs, err := importer.Parse(io.MultiReader(docs...))
			if err != nil {
				return err
			}
			res := importer.Convert(objs, importer.Options{Namespace: hubNamespace, ClusterNames: names})

			out, err := importer.YAML(res.Objects)
			if err != nil {
				return err
			}
			_, _ = e.Out.Write(out)
			for _, fd := range res.Findings {
				_, _ = fmt.Fprintln(e.Err, fd)
			}
			_, _ = fmt.Fprintf(e.Err, "\nImported %d resources, %d findings.\n", len(res.Objects), len(res.Findings))
			if strict && len(res.Findings) > 0 {
				return errors.New("there are findings and --strict was given")
			}
			if res.HasErrors() {
				return errors.New("some resources were skipped; see the errors above")
			}
			return nil
		},
	}
	argo.Flags().StringArrayVarP(&files, "filename", "f", nil, "File with ArgoCD manifests, or - for the standard input (repeatable)")
	argo.Flags().StringArrayVar(&clusterMap, "cluster", nil, "Name a destination server: --cluster https://10.0.0.5:6443=prod (repeatable)")
	argo.Flags().StringVar(&hubNamespace, "hub-namespace", "proacd-system", "Namespace of the hub, for the projects, repositories and clusters (applications go to the namespace of their project)")
	argo.Flags().BoolVar(&strict, "strict", false, "Fail when anything could not be carried over")
	imp.AddCommand(argo)
	return imp
}

// parseClusterMap reads --cluster server=name pairs.
func parseClusterMap(pairs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range pairs {
		i := strings.LastIndex(p, "=")
		if i <= 0 || i == len(p)-1 {
			return nil, fmt.Errorf("--cluster %q: expected SERVER=NAME", p)
		}
		out[p[:i]] = p[i+1:]
	}
	return out, nil
}
