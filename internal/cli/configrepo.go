package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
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

// ServiceEnvironment is what differs in one environment of a new service.
type ServiceEnvironment struct {
	Environment string `json:"environment"`
	Replicas    int    `json:"replicas"`
	Domain      string `json:"domain,omitempty"`
}

// ServiceRequest creates a web service from the chart of ProaCD.
type ServiceRequest struct {
	Name         string               `json:"name"`
	Project      string               `json:"project"`
	Image        string               `json:"image"`
	Tag          string               `json:"tag"`
	Port         int                  `json:"port"`
	Env          map[string]string    `json:"env,omitempty"`
	Environments []ServiceEnvironment `json:"environments"`
	Automated    bool                 `json:"automated"`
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

// parseEnvironment reads NAME[,replicas=N][,domain=HOST].
func parseEnvironment(value string) (ServiceEnvironment, error) {
	parts := strings.Split(value, ",")
	out := ServiceEnvironment{Environment: parts[0], Replicas: 1}
	for _, p := range parts[1:] {
		key, v, _ := strings.Cut(p, "=")
		switch key {
		case "replicas":
			n, err := strconv.Atoi(v)
			if err != nil {
				return out, fmt.Errorf("replicas of %s must be a number", out.Environment)
			}
			out.Replicas = n
		case "domain":
			out.Domain = v
		default:
			return out, fmt.Errorf("unknown setting %q: use replicas or domain", key)
		}
	}
	return out, nil
}

func appCreateCmd(e *Env) *cobra.Command {
	in := ServiceRequest{}
	var environments, variables []string
	var manual bool
	cmd := &cobra.Command{
		Use:   "create NAME",
		Short: "Create a web service in the configuration repository",
		Example: "  proa app create api --project shop --image ghcr.io/acme/api --tag 1.4.2 \\\n" +
			"    --environment dev --environment prod,replicas=4,domain=api.acme.com",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in.Name, in.Automated, in.Env = args[0], !manual, map[string]string{}
			for _, v := range environments {
				env, err := parseEnvironment(v)
				if err != nil {
					return err
				}
				in.Environments = append(in.Environments, env)
			}
			for _, v := range variables {
				name, value, ok := strings.Cut(v, "=")
				if !ok {
					return fmt.Errorf("--env %s: use NAME=value", v)
				}
				in.Env[name] = value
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
	cmd.Flags().StringVar(&in.Project, "project", "", "Project of the service")
	cmd.Flags().StringVar(&in.Image, "image", "", "Image without a version")
	cmd.Flags().StringVar(&in.Tag, "tag", "", "Version of the image")
	cmd.Flags().IntVar(&in.Port, "port", 8080, "Port the container listens on")
	cmd.Flags().StringArrayVar(&environments, "environment", nil, "NAME[,replicas=N][,domain=HOST]; repeat for each environment")
	cmd.Flags().StringArrayVar(&variables, "env", nil, "Environment variable NAME=value; repeat for each one. No secrets: it goes to Git")
	cmd.Flags().BoolVar(&manual, "manual-sync", false, "Do not sync automatically")
	for _, name := range []string{"project", "image", "tag", "environment"} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}
