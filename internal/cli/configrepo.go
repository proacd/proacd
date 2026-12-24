package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

// gitTokenVariable holds the token of the configuration repository: it must not be an argument, which other
// users of the machine can read.
const gitTokenVariable = "PROA_GIT_TOKEN"

// ConfigRepository is the repository ProaCD writes configuration to.
type ConfigRepository struct {
	Connected bool   `json:"connected"`
	Name      string `json:"name,omitempty"`
	URL       string `json:"url,omitempty"`
	Branch    string `json:"branch,omitempty"`
}

// GitCredentials sign in to a repository.
type GitCredentials struct {
	Username      string `json:"username,omitempty"`
	Token         string `json:"token,omitempty"`
	SSHPrivateKey string `json:"sshPrivateKey,omitempty"`
	Passphrase    string `json:"passphrase,omitempty"`
	KnownHosts    string `json:"knownHosts,omitempty"`
}

// ConnectRequest connects the configuration repository.
type ConnectRequest struct {
	URL         string          `json:"url"`
	Branch      string          `json:"branch,omitempty"`
	Credentials *GitCredentials `json:"credentials,omitempty"`
}

// ServiceEnvironment is one environment of a new application and its own values.
type ServiceEnvironment struct {
	Environment string `json:"environment"`
	Values      string `json:"values,omitempty"`
}

// ServiceSource is where the templates of an application are.
type ServiceSource struct {
	Repository string `json:"repository"`
	Path       string `json:"path,omitempty"`
	Branch     string `json:"branch,omitempty"`
}

// ServicePolicy says which image tags are followed.
type ServicePolicy struct {
	Semver  string `json:"semver,omitempty"`
	Pattern string `json:"pattern,omitempty"`
}

// ServiceRequest creates an application managed by ProaCD.
type ServiceRequest struct {
	Name         string               `json:"name"`
	Project      string               `json:"project"`
	Source       ServiceSource        `json:"source"`
	Image        string               `json:"image"`
	Tag          string               `json:"tag"`
	Values       string               `json:"values,omitempty"`
	Environments []ServiceEnvironment `json:"environments"`
	Automated    bool                 `json:"automated"`
	Follow       bool                 `json:"follow"`
	Policy       ServicePolicy        `json:"policy,omitzero"`
}

// ConfigRepository reads which repository ProaCD writes to.
func (c *Client) ConfigRepository(ctx context.Context) (ConfigRepository, error) {
	var out ConfigRepository
	return out, c.do(ctx, http.MethodGet, "/api/v1/config-repository", nil, &out)
}

// ConnectConfigRepository connects an empty repository.
func (c *Client) ConnectConfigRepository(ctx context.Context, in ConnectRequest) (ConfigRepository, error) {
	var out ConfigRepository
	return out, c.do(ctx, http.MethodPost, "/api/v1/config-repository", in, &out)
}

// CreateService creates a service and returns the names of its applications.
func (c *Client) CreateService(ctx context.Context, in ServiceRequest) ([]string, error) {
	var out struct {
		Applications []string `json:"applications"`
	}
	return out.Applications, c.do(ctx, http.MethodPost, "/api/v1/config-repository/applications", in, &out)
}

func configRepoCmd(e *Env) *cobra.Command {
	root := &cobra.Command{Use: "config-repo", Short: "The repository ProaCD writes the configuration of applications to"}
	root.AddCommand(&cobra.Command{
		Use: "show", Short: "Show the connected repository", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			repo, err := c.ConfigRepository(cmd.Context())
			if err != nil {
				return err
			}
			if !repo.Connected {
				_, _ = fmt.Fprintln(e.Out, "No configuration repository is connected")
				return nil
			}
			_, _ = fmt.Fprintf(e.Out, "%s\nbranch: %s\n", repo.URL, repo.Branch)
			return nil
		},
	})

	var (
		branch, username, keyFile, hostsFile string
		tokenStdin                           bool
	)
	connect := &cobra.Command{
		Use:   "connect URL",
		Short: "Connect an empty repository",
		Long: "Connects an empty Git repository, or one ProaCD wrote before. Sign in with a token, from the\n" +
			gitTokenVariable + " environment variable or --token-stdin, or with --ssh-key.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			creds := &GitCredentials{Username: username, Token: os.Getenv(gitTokenVariable)}
			if tokenStdin {
				line, err := bufio.NewReader(e.In).ReadString('\n')
				if creds.Token = strings.TrimSpace(line); creds.Token == "" {
					return errors.Join(errors.New("no token on the standard input"), err)
				}
			}
			if keyFile != "" {
				key, err := os.ReadFile(keyFile)
				if err != nil {
					return err
				}
				creds = &GitCredentials{SSHPrivateKey: string(key)}
				if hostsFile != "" {
					hosts, err := os.ReadFile(hostsFile)
					if err != nil {
						return err
					}
					creds.KnownHosts = string(hosts)
				}
			}
			if *creds == (GitCredentials{}) {
				creds = nil
			}
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			repo, err := c.ConnectConfigRepository(cmd.Context(), ConnectRequest{URL: args[0], Branch: branch, Credentials: creds})
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "Connected %s, branch %s\n", repo.URL, repo.Branch)
			return nil
		},
	}
	connect.Flags().StringVar(&branch, "branch", "", "Branch ProaCD writes to (default main)")
	connect.Flags().StringVar(&username, "username", "", "User name that goes with the token")
	connect.Flags().BoolVar(&tokenStdin, "token-stdin", false, "Read the token from the first line of the standard input")
	connect.Flags().StringVar(&keyFile, "ssh-key", "", "File with the SSH private key")
	connect.Flags().StringVar(&hostsFile, "known-hosts", "", "File with the host keys of the server")
	root.AddCommand(connect)
	return root
}

// readEnvironments adds the values of each environment, read from the files given as ENVIRONMENT=FILE.
func readEnvironments(names, files []string) ([]ServiceEnvironment, error) {
	out := make([]ServiceEnvironment, len(names))
	for i, n := range names {
		out[i].Environment = n
	}
	for _, v := range files {
		env, file, ok := strings.Cut(v, "=")
		i := slices.IndexFunc(out, func(e ServiceEnvironment) bool { return e.Environment == env })
		if !ok || i < 0 {
			return nil, fmt.Errorf("--environment-values %s: use ENVIRONMENT=FILE, with an environment given in --environment", v)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		out[i].Values = string(data)
	}
	return out, nil
}

func appCreateCmd(e *Env) *cobra.Command {
	in := ServiceRequest{}
	var environments, environmentValues []string
	var manual, pinned bool
	var valuesFile string
	cmd := &cobra.Command{
		Use:   "create NAME",
		Short: "Create an application managed by ProaCD",
		Long: "Creates an application from the templates of its own repository (the proacd/ folder, in the\n" +
			"syntax of Helm). Its values and versions are kept in the configuration repository, and a\n" +
			"pipeline promotes them from each environment to the next, in the order given.",
		Example: "  proa app create api --project shop --repository api --image ghcr.io/acme/api --tag 1.4.2 \\\n" +
			"    --environment dev --environment prod --environment-values prod=prod.yaml",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in.Name, in.Automated, in.Follow = args[0], !manual, !pinned
			var err error
			if in.Environments, err = readEnvironments(environments, environmentValues); err != nil {
				return err
			}
			if valuesFile != "" {
				data, err := os.ReadFile(valuesFile)
				if err != nil {
					return err
				}
				in.Values = string(data)
			}
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			names, err := c.CreateService(cmd.Context(), in)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "Created %s\n", strings.Join(names, ", "))
			return nil
		},
	}
	cmd.Flags().StringVar(&in.Project, "project", "", "Project of the application")
	cmd.Flags().StringVar(&in.Source.Repository, "repository", "", "Repository of the application, with the templates")
	cmd.Flags().StringVar(&in.Source.Path, "path", "", "Folder of the templates (default proacd)")
	cmd.Flags().StringVar(&in.Source.Branch, "branch", "", "Branch of the templates (default: the one of the repository)")
	cmd.Flags().StringVar(&in.Image, "image", "", "Image without a version")
	cmd.Flags().StringVar(&in.Tag, "tag", "", "Version of the image to start with")
	cmd.Flags().StringArrayVar(&environments, "environment", nil, "Environment; repeat in the order a version goes through them")
	cmd.Flags().StringVar(&valuesFile, "values", "", "File with the values common to every environment")
	cmd.Flags().StringArrayVar(&environmentValues, "environment-values", nil, "ENVIRONMENT=FILE with the values of one environment")
	cmd.Flags().BoolVar(&manual, "manual-sync", false, "Do not sync automatically")
	cmd.Flags().BoolVar(&pinned, "no-follow", false, "Do not take new images and commits to the first environment")
	cmd.Flags().StringVar(&in.Policy.Semver, "semver", "", "Range of image versions to follow (default >=0.0.0)")
	cmd.Flags().StringVar(&in.Policy.Pattern, "pattern", "", "Expression of the image tags to follow, instead of --semver")
	for _, name := range []string{"project", "repository", "image", "tag", "environment"} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}
