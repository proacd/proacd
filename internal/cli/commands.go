package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
)

// Env is what the commands need from the outside, so tests can replace it.
type Env struct {
	Store  *Store
	Client func(ctx context.Context) (*Client, error)
	In     io.Reader
	Out    io.Writer
	Err    io.Writer
	// Open shows a page in the browser during login. Nil uses the system browser.
	Open func(url string) error
	// ReadPassword asks for a password without showing it. Nil reads it from the terminal.
	ReadPassword func(prompt string) (string, error)
	// Cluster reads the cluster of a kubeconfig context, and says which one. Nil uses the kubeconfig of the user.
	Cluster func(kubeconfig, context string) (client.Reader, string, error)
}

// DefaultEnv uses the saved session of the current user.
func DefaultEnv() (*Env, error) {
	store, err := DefaultStore()
	if err != nil {
		return nil, err
	}
	e := &Env{Store: store, In: os.Stdin, Out: os.Stdout, Err: os.Stderr}
	e.Client = func(ctx context.Context) (*Client, error) {
		sess, err := store.Load()
		if err != nil {
			return nil, err
		}
		return &Client{
			Server: sess.Server,
			Token: func(ctx context.Context) (string, error) {
				s, err := Token(ctx, store)
				if err != nil {
					return "", err
				}
				return s.IDToken, nil
			},
		}, nil
	}
	return e, nil
}

const (
	// phaseScheduled is the phase of a stage whose change waits for its promoteAfter time.
	phaseScheduled = "Scheduled"
	formatJSON     = "json"
	cmdList        = "list"
)

type flags struct {
	project string
	output  string
}

// NewRootCommand builds the proa command.
func NewRootCommand(e *Env, version string) *cobra.Command {
	f := &flags{}
	root := &cobra.Command{
		Use:           "proa",
		Short:         "Command line for ProaCD",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version,
	}
	root.SetOut(e.Out)
	root.SetErr(e.Err)
	root.PersistentFlags().StringVarP(&f.project, "project", "p", "", "Only the resources of this project (also tells apart two with the same name)")
	root.PersistentFlags().StringVarP(&f.output, "output", "o", "table", "Output format: table or json")

	root.AddCommand(loginCmd(e), logoutCmd(e), whoamiCmd(e, f), appCmd(e, f), pipelineCmd(e, f), clusterCmd(e, f), importCmd(e), configRepoCmd(e), adminCmd(e))
	return root
}

func loginCmd(e *Env) *cobra.Command {
	var server, username string
	var scopes []string
	var sso, passwordStdin bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in with a password or with your identity provider",
		Long: `Signs in to a ProaCD hub.

With --username (or when the hub has no identity provider) you sign in with the user name and password of a
User of the hub. The password is asked for without echo; for scripts, use --password-stdin or the PROA_PASSWORD
environment variable. Otherwise, or with --sso, your browser opens the sign-in page of the identity provider.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if server == "" {
				if s, err := e.Store.Load(); err == nil {
					server = s.Server
				}
			}
			if server == "" {
				return errors.New("--server is required the first time")
			}
			cfg, err := fetchConfig(cmd.Context(), http.DefaultClient, strings.TrimRight(server, "/"))
			if err != nil {
				return err
			}
			usePassword := username != "" || passwordStdin || (!sso && !cfg.hasOIDC())
			if sso && !cfg.hasOIDC() {
				return errors.New("the server has no OIDC provider configured")
			}
			if usePassword && !cfg.PasswordLogin {
				return errors.New("the server does not accept passwords: use --sso")
			}
			if !usePassword && !cfg.hasOIDC() {
				return errors.New("the server accepts neither passwords nor an identity provider")
			}
			if usePassword {
				return passwordLogin(cmd.Context(), e, server, username, passwordStdin)
			}
			sess, err := Login(cmd.Context(), e.Store, LoginOptions{Server: server, Open: e.Open, Out: e.Err, Scopes: scopes})
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "Signed in to %s\n", sess.Server)
			return nil
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "Address of the ProaCD hub, for example https://proacd.example.com")
	cmd.Flags().StringVarP(&username, "username", "u", "", "Sign in with this user name and a password")
	cmd.Flags().BoolVar(&passwordStdin, "password-stdin", false, "Read the password from the first line of the standard input")
	cmd.Flags().BoolVar(&sso, "sso", false, "Sign in with the identity provider, even if you could use a password")
	cmd.Flags().StringSliceVar(&scopes, "scopes", nil, "OIDC scopes to request (default openid,profile,email,groups,offline_access)")
	return cmd
}

// passwordLogin collects the user name and the password, and signs in.
func passwordLogin(ctx context.Context, e *Env, server, username string, fromStdin bool) error {
	in := bufio.NewReader(e.In)
	if username == "" {
		_, _ = fmt.Fprint(e.Err, "User name: ")
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return errors.New("no user name given: use --username")
		}
		username = strings.TrimSpace(line)
	}
	if username == "" {
		return errors.New("no user name given: use --username")
	}
	var password string
	switch {
	case fromStdin:
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return errors.New("no password on the standard input")
		}
		password = strings.TrimRight(line, "\r\n")
	case os.Getenv("PROA_PASSWORD") != "":
		password = os.Getenv("PROA_PASSWORD")
	default:
		read := e.ReadPassword
		if read == nil {
			read = readPasswordFromTerminal
		}
		var err error
		if password, err = read("Password: "); err != nil {
			return err
		}
	}
	if password == "" {
		return errors.New("the password is empty")
	}
	sess, err := PasswordLogin(ctx, e.Store, PasswordOptions{Server: server, Username: username, Password: password})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(e.Out, "Signed in to %s as %s\n", sess.Server, username)
	return nil
}

func readPasswordFromTerminal(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("there is no terminal to ask for the password: use --password-stdin or PROA_PASSWORD")
	}
	_, _ = fmt.Fprint(os.Stderr, prompt)
	b, err := term.ReadPassword(fd)
	_, _ = fmt.Fprintln(os.Stderr)
	return string(b), err
}

func logoutCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Forget the saved session",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := e.Store.Delete(); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(e.Out, "Signed out")
			return nil
		},
	}
}

func whoamiCmd(e *Env, f *flags) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show who you are and what you may do",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			me, err := c.Me(cmd.Context())
			if err != nil {
				return err
			}
			if f.output == formatJSON {
				return printJSON(e.Out, me)
			}
			name := me.Identity.Email
			if name == "" {
				name = me.Identity.Subject
			}
			_, _ = fmt.Fprintf(e.Out, "User:   %s\nGroups: %s\nAdmin:  %v\n", name, strings.Join(me.Identity.Groups, ", "), me.Admin)
			tw := table(e.Out)
			_, _ = fmt.Fprintln(tw, "\nPROJECT\tPERMISSIONS")
			for _, p := range me.Projects {
				_, _ = fmt.Fprintf(tw, "%s/%s\t%s\n", p.Namespace, p.Name, strings.Join(p.Permissions, ", "))
			}
			return tw.Flush()
		},
	}
}

func appCmd(e *Env, f *flags) *cobra.Command {
	app := &cobra.Command{Use: "app", Short: "Work with applications"}

	app.AddCommand(appListCmd(e, f), appGetCmd(e, f), appSyncCmd(e, f), appHistoryCmd(e, f), appRollbackCmd(e, f), appResourceCmd(e, f),
		appPauseCmd(e, f, "pause", "Stop the automatic sync of an application until it is resumed", true, "Paused"),
		appPauseCmd(e, f, "resume", "Let an application sync automatically again", false, "Resumed"),
		appCreateCmd(e))
	return app
}

func appListCmd(e *Env, f *flags) *cobra.Command {
	list := &cobra.Command{
		Use:   cmdList,
		Short: "List applications",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			items, err := c.Applications(cmd.Context())
			if err != nil {
				return err
			}
			items = filter(items, func(a gitopsv1alpha1.Application) bool { return f.project == "" || a.Spec.Project == f.project })
			if f.output == formatJSON {
				return printJSON(e.Out, items)
			}
			tw := table(e.Out)
			_, _ = fmt.Fprintln(tw, "NAMESPACE\tNAME\tPROJECT\tCLUSTER\tSYNC\tHEALTH\tREVISION")
			for _, a := range items {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", a.Namespace, a.Name, a.Spec.Project,
					a.Spec.Destination.Cluster, syncLabel(&a), dash(a.Status.HealthStatus), short(a.Status.Revision))
			}
			return tw.Flush()
		},
	}
	return list
}

func appGetCmd(e *Env, f *flags) *cobra.Command {
	get := &cobra.Command{
		Use:   "get NAME",
		Short: "Show an application and why it is out of sync",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findApplication(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			a, err := c.Application(cmd.Context(), found.Namespace, found.Name)
			if err != nil {
				return err
			}
			if f.output == formatJSON {
				return printJSON(e.Out, a)
			}
			printApplication(e.Out, a)
			return nil
		},
	}
	return get
}

func appSyncCmd(e *Env, f *flags) *cobra.Command {
	syncCmd := &cobra.Command{
		Use:   "sync NAME",
		Short: "Ask for a sync now",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findApplication(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			if err := c.Sync(cmd.Context(), found.Namespace, found.Name); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "Sync requested for %s/%s\n", found.Namespace, found.Name)
			return nil
		},
	}
	return syncCmd
}

func appHistoryCmd(e *Env, f *flags) *cobra.Command {
	history := &cobra.Command{
		Use:   "history NAME",
		Short: "Show the last syncs of an application, which a rollback can go back to",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findApplication(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			a, err := c.Application(cmd.Context(), found.Namespace, found.Name)
			if err != nil {
				return err
			}
			if f.output == formatJSON {
				return printJSON(e.Out, a.Status.History)
			}
			printHistory(e.Out, a)
			return nil
		},
	}
	return history
}

func appPauseCmd(e *Env, f *flags, use, short string, paused bool, done string) *cobra.Command {
	return &cobra.Command{
		Use: use + " NAME", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findApplication(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			if err := c.PauseApplication(cmd.Context(), found.Namespace, found.Name, paused); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "%s %s/%s\n", done, found.Namespace, found.Name)
			return nil
		},
	}
}

func appRollbackCmd(e *Env, f *flags) *cobra.Command {
	var (
		pause bool
		yes   bool
	)
	rollback := &cobra.Command{
		Use:   "rollback NAME ID",
		Short: "Sync an application to an earlier sync of its history",
		Long: "Syncs the revision of an earlier sync (see 'proa app history'). Git is not changed, so the application\n" +
			"shows OutOfSync until Git is fixed. Automatic sync would put the newer revision back at once:\n" +
			"pass --pause-auto-sync to pause it first ('proa app resume' brings it back).",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[1], 10, 64)
			if err != nil || id < 1 {
				return fmt.Errorf("%q is not the id of a sync: see 'proa app history %s'", args[1], args[0])
			}
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findApplication(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			a, err := c.Application(cmd.Context(), found.Namespace, found.Name)
			if err != nil {
				return err
			}
			var to *gitopsv1alpha1.SyncRecord
			for i := range a.Status.History {
				if a.Status.History[i].ID == id {
					to = &a.Status.History[i]
				}
			}
			if to == nil {
				return fmt.Errorf("%s has no sync %d: see 'proa app history %s'", a.Name, id, a.Name)
			}
			_, _ = fmt.Fprintf(e.Out, "Roll back %s/%s from %s to %s (sync %d, %s)\n", a.Namespace, a.Name, shortRevision(a.Status.Revision), shortRevision(to.Revision), to.ID, to.SyncedAt.UTC().Format(time.RFC3339))
			if pause {
				_, _ = fmt.Fprintln(e.Out, "The application will be paused.")
			}
			if !yes && !confirm(e, "Roll back?") {
				return errors.New("not rolled back")
			}
			if err := c.Rollback(cmd.Context(), a.Namespace, a.Name, id, pause); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "Rollback requested for %s/%s\n", a.Namespace, a.Name)
			return nil
		},
	}
	rollback.Flags().BoolVar(&pause, "pause-auto-sync", false, "Pause the application first, which a rollback needs when automatic sync is on")
	rollback.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation")
	return rollback
}

func appResourceCmd(e *Env, f *flags) *cobra.Command {
	var resNamespace string
	resource := &cobra.Command{
		Use:     "resource NAME KIND/NAME",
		Aliases: []string{"manifest"},
		Short:   "Print the YAML of an object of an application, as it is in the cluster",
		Long: "Prints the live object, for example 'proa app resource web Deployment/web'. KIND is not case sensitive and can\n" +
			"be a short name the cluster knows by the kind only (Deployment, Pod, Service). Pods and ReplicaSets that a\n" +
			"workload created can be read too. The values of a Secret are hidden.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, name, ok := strings.Cut(args[1], "/")
			if !ok || kind == "" || name == "" {
				return fmt.Errorf("%q is not KIND/NAME, for example Deployment/web", args[1])
			}
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findApplication(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			nodes, err := c.Tree(cmd.Context(), found.Namespace, found.Name)
			if err != nil {
				return err
			}
			n, err := pickNode(nodes, kind, name, resNamespace)
			if err != nil {
				return err
			}
			y, err := c.Resource(cmd.Context(), found.Namespace, found.Name, *n)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprint(e.Out, y)
			return nil
		},
	}
	resource.Flags().StringVar(&resNamespace, "resource-namespace", "", "Namespace of the object, when the same KIND/NAME is in more than one")
	return resource
}

// pickNode finds KIND/NAME in the tree of an application.
func pickNode(nodes []*TreeNode, kind, name, namespace string) (*TreeNode, error) {
	var found []*TreeNode
	var walk func([]*TreeNode)
	walk = func(list []*TreeNode) {
		for _, n := range list {
			if strings.EqualFold(n.Kind, kind) && n.Name == name && (namespace == "" || n.Namespace == namespace) {
				found = append(found, n)
			}
			walk(n.Children)
		}
	}
	walk(nodes)
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("the application does not run %s/%s", kind, name)
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("%d objects are called %s/%s: choose the namespace with --resource-namespace", len(found), kind, name)
}

// shortRevision is a commit as people say it: seven characters.
func shortRevision(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return dash(rev)
}

func printHistory(w io.Writer, a *gitopsv1alpha1.Application) {
	if len(a.Status.History) == 0 {
		_, _ = fmt.Fprintln(w, "No syncs yet.")
		return
	}
	tw := table(w)
	_, _ = fmt.Fprintln(tw, "ID\tREVISION\tWHEN\tTRIGGER\tBY\t")
	// Newest first, with the sync the application is at marked: the newest one of that revision.
	current := a.Status.Revision
	for _, v := range slices.Backward(a.Status.History) {
		h := v
		mark := ""
		if h.Revision == current {
			mark = "current"
			current = ""
		}
		_, _ = fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", h.ID, shortRevision(h.Revision), h.SyncedAt.UTC().Format(time.RFC3339), h.Trigger, dash(h.By), mark)
	}
	_ = tw.Flush()
}

func printApplication(w io.Writer, a *gitopsv1alpha1.Application) {
	_, _ = fmt.Fprintf(w, "Name:         %s/%s\nProject:      %s\nSource:       %s %s @ %s\nDestination:  %s / %s\n",
		a.Namespace, a.Name, a.Spec.Project, a.Spec.Source.Repository, a.Spec.Source.Path,
		dash(a.Spec.Source.TargetRevision), a.Spec.Destination.Cluster, a.Spec.Destination.Namespace)
	_, _ = fmt.Fprintf(w, "Sync:         %s\nHealth:       %s\nRevision:     %s\n", syncLabel(a), dash(a.Status.HealthStatus), dash(a.Status.Revision))
	if a.Status.LastSyncedAt != nil {
		_, _ = fmt.Fprintf(w, "Last synced:  %s\n", a.Status.LastSyncedAt.Format(time.RFC3339))
	}
	if a.Status.OutOfSyncReason != "" {
		_, _ = fmt.Fprintf(w, "\nOut of sync because:\n  %s\n", strings.ReplaceAll(a.Status.OutOfSyncReason, "\n", "\n  "))
	}
	for _, c := range a.Status.Conditions {
		if c.Status != "True" {
			_, _ = fmt.Fprintf(w, "\n%s: %s (%s)\n", c.Type, c.Message, c.Reason)
		}
	}
	if len(a.Status.Resources) > 0 {
		tw := table(w)
		_, _ = fmt.Fprintln(tw, "\nKIND\tNAMESPACE\tNAME")
		for _, r := range a.Status.Resources {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", r.Kind, dash(r.Namespace), r.Name)
		}
		_ = tw.Flush()
	}
}

// syncLabel is the sync status of an application, saying when its automatic sync is paused.
func syncLabel(a *gitopsv1alpha1.Application) string {
	if a.Spec.Paused {
		return dash(a.Status.SyncStatus) + " (paused)"
	}
	return dash(a.Status.SyncStatus)
}

// printImages lists what is known about the images a pipeline watches.
func printImages(out io.Writer, p *gitopsv1alpha1.Pipeline) error {
	if len(p.Spec.Images) == 0 {
		return nil
	}
	known := map[string]gitopsv1alpha1.ImageStatus{}
	for _, s := range p.Status.Images {
		known[s.Name] = s
	}
	tw := table(out)
	_, _ = fmt.Fprintln(tw, "\nIMAGE\tREPOSITORY\tLATEST\tIN GIT\tMESSAGE")
	for _, img := range p.Spec.Images {
		s := known[img.Name]
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", img.Name, img.Repository, dash(s.Latest), dash(s.Written), dash(s.Message))
	}
	return tw.Flush()
}

// pauseCommand freezes or releases the promotions of a pipeline.
func pauseCommand(e *Env, f *flags, use, short string, paused bool, done string) *cobra.Command {
	return &cobra.Command{
		Use: use + " NAME", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findPipeline(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			if err := c.Pause(cmd.Context(), found.Namespace, found.Name, paused); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "%s %s\n", done, found.Name)
			return nil
		},
	}
}

func pipelineCmd(e *Env, f *flags) *cobra.Command {
	pl := &cobra.Command{Use: "pipeline", Aliases: []string{"pipe"}, Short: "Work with promotion pipelines"}

	list := &cobra.Command{
		Use:   cmdList,
		Short: "List pipelines",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			items, err := c.Pipelines(cmd.Context())
			if err != nil {
				return err
			}
			items = filter(items, func(p gitopsv1alpha1.Pipeline) bool { return f.project == "" || p.Spec.Project == f.project })
			if f.output == formatJSON {
				return printJSON(e.Out, items)
			}
			tw := table(e.Out)
			_, _ = fmt.Fprintln(tw, "NAME\tPROJECT\tSTAGES")
			for _, p := range items {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", p.Name, p.Spec.Project, stagesLine(&p))
			}
			return tw.Flush()
		},
	}

	get := &cobra.Command{
		Use:   "get NAME",
		Short: "Show the stages of a pipeline",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findPipeline(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			p, err := c.Pipeline(cmd.Context(), found.Namespace, found.Name)
			if err != nil {
				return err
			}
			if f.output == formatJSON {
				return printJSON(e.Out, p)
			}
			tw := table(e.Out)
			_, _ = fmt.Fprintln(tw, "STAGE\tENVIRONMENT\tPHASE\tREVISION\tPROPOSAL\tMESSAGE")
			for _, st := range p.Spec.Stages {
				s := stageStatus(p, st.Name)
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", st.Name, st.Environment,
					dash(s.Phase), short(s.Revision), dash(s.Proposal), stageNote(s))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			return printImages(e.Out, p)
		},
	}

	var proposal string
	var yes bool
	var tag, commit string
	approve := &cobra.Command{
		Use:   "approve NAME STAGE",
		Short: "Approve the pending change of a stage",
		Long: "Approve the change that is waiting to be promoted into STAGE.\n" +
			"The approval is for one exact change: pass its --proposal id, or confirm the one shown.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findPipeline(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			name, stage := found.Name, args[1]
			if proposal == "" {
				p, err := c.Pipeline(cmd.Context(), found.Namespace, name)
				if err != nil {
					return err
				}
				s := stageStatus(p, stage)
				if s.Proposal == "" {
					return fmt.Errorf("stage %q has nothing waiting for approval", stage)
				}
				_, _ = fmt.Fprintf(e.Out, "Pending change %s for stage %q:\n  %s\n", s.Proposal, stage, s.Message)
				if !yes && !confirm(e, "Approve it?") {
					return errors.New("not approved")
				}
				proposal = s.Proposal
			}
			if err := c.Approve(cmd.Context(), found.Namespace, name, stage, proposal, tag, commit); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "Approved %s for stage %s of %s\n", proposal, stage, name)
			return nil
		},
	}
	approve.Flags().StringVar(&proposal, "proposal", "", "Id of the change to approve (default: the pending one, after asking)")
	approve.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation")
	approve.Flags().StringVar(&commit, "commit", "", "Commit to tag, for a stage that creates a tag from an image that does not say it")
	approve.Flags().StringVar(&tag, "tag", "", "Name of the Git tag to create (default: the name of the image tag)")

	promote := &cobra.Command{
		Use:   "promote NAME STAGE",
		Short: "Promote the change a stage is waiting to receive, without waiting for its time",
		Long: "A stage can wait (promoteAfter) before it receives a change. This promotes the change now.\n" +
			"It is for one exact change: pass its --proposal id, or confirm the one shown.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			found, err := findPipeline(cmd.Context(), c, f, args[0])
			if err != nil {
				return err
			}
			stage, id := args[1], proposal
			if id == "" {
				s := stageStatus(found, stage)
				if s.Phase != phaseScheduled || s.Proposal == "" {
					return fmt.Errorf("stage %q has no change waiting for its time", stage)
				}
				_, _ = fmt.Fprintf(e.Out, "Change %s for stage %q is due at %s\n", s.Proposal, stage, s.PromoteAt.UTC().Format(time.RFC3339))
				if !yes && !confirm(e, "Promote it now?") {
					return errors.New("not promoted")
				}
				id = s.Proposal
			}
			if err := c.PromoteNow(cmd.Context(), found.Namespace, found.Name, stage, id); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(e.Out, "Promoting %s into stage %s of %s\n", id, stage, found.Name)
			return nil
		},
	}
	promote.Flags().StringVar(&proposal, "proposal", "", "Id of the change to promote (default: the one waiting, after asking)")
	promote.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation")

	pl.AddCommand(list, get, approve, promote,
		pauseCommand(e, f, "pause", "Stop all promotions of a pipeline until it is resumed", true, "Paused"),
		pauseCommand(e, f, "resume", "Let a paused pipeline promote again", false, "Resumed"))
	return pl
}

func clusterCmd(e *Env, f *flags) *cobra.Command {
	cl := &cobra.Command{Use: "cluster", Short: "Work with clusters"}
	cl.AddCommand(&cobra.Command{
		Use:   cmdList,
		Short: "List clusters and whether their agents are connected",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := e.Client(cmd.Context())
			if err != nil {
				return err
			}
			items, err := c.Clusters(cmd.Context())
			if err != nil {
				return err
			}
			if f.output == formatJSON {
				return printJSON(e.Out, items)
			}
			tw := table(e.Out)
			_, _ = fmt.Fprintln(tw, "NAMESPACE\tNAME\tCONNECTED\tKUBERNETES\tAGENT")
			for _, cl := range items {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%v\t%s\t%s\n", cl.Namespace, cl.Name, cl.Status.Connected,
					dash(cl.Status.KubernetesVersion), dash(cl.Status.AgentVersion))
			}
			return tw.Flush()
		},
	})
	return cl
}

func stageStatus(p *gitopsv1alpha1.Pipeline, name string) gitopsv1alpha1.StageStatus {
	for _, s := range p.Status.Stages {
		if s.Name == name {
			return s
		}
	}
	return gitopsv1alpha1.StageStatus{Name: name}
}

func stagesLine(p *gitopsv1alpha1.Pipeline) string {
	parts := make([]string, 0, len(p.Spec.Stages))
	for _, st := range p.Spec.Stages {
		parts = append(parts, fmt.Sprintf("%s(%s)", st.Name, dash(stageStatus(p, st.Name).Phase)))
	}
	return strings.Join(parts, " > ")
}

func confirm(e *Env, question string) bool {
	_, _ = fmt.Fprintf(e.Out, "%s [y/N] ", question)
	line, _ := bufio.NewReader(e.In).ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

func filter[T any](in []T, keep func(T) bool) []T {
	out := make([]T, 0, len(in))
	for _, v := range in {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

func table(w io.Writer) *tabwriter.Writer { return tabwriter.NewWriter(w, 0, 8, 2, ' ', 0) }

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func short(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return dash(s)
}

// findApplication finds the application the person means. Applications live in the namespace of their
// project, so two projects can have one with the same name: --project tells them apart.
func findApplication(ctx context.Context, c *Client, f *flags, name string) (*gitopsv1alpha1.Application, error) {
	items, err := c.Applications(ctx)
	if err != nil {
		return nil, err
	}
	matches := filter(items, func(a gitopsv1alpha1.Application) bool {
		return a.Name == name && (f.project == "" || a.Spec.Project == f.project)
	})
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("the application %q was not found, or you cannot see it", name)
	case 1:
		return &matches[0], nil
	}
	return nil, fmt.Errorf("%d applications are called %q, in the projects %s: choose one with --project", len(matches), name, projectsOf(matches, func(a gitopsv1alpha1.Application) string { return a.Spec.Project }))
}

// findPipeline is findApplication for pipelines.
func findPipeline(ctx context.Context, c *Client, f *flags, name string) (*gitopsv1alpha1.Pipeline, error) {
	items, err := c.Pipelines(ctx)
	if err != nil {
		return nil, err
	}
	matches := filter(items, func(p gitopsv1alpha1.Pipeline) bool {
		return p.Name == name && (f.project == "" || p.Spec.Project == f.project)
	})
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("the pipeline %q was not found, or you cannot see it", name)
	case 1:
		return &matches[0], nil
	}
	return nil, fmt.Errorf("%d pipelines are called %q, in the projects %s: choose one with --project", len(matches), name, projectsOf(matches, func(p gitopsv1alpha1.Pipeline) string { return p.Spec.Project }))
}

func projectsOf[T any](items []T, project func(T) string) string {
	names := make([]string, 0, len(items))
	for _, it := range items {
		names = append(names, project(it))
	}
	return strings.Join(names, ", ")
}

// stageNote is what the table says about a stage: its message, and when it is promoted if it waits for its time.
func stageNote(s gitopsv1alpha1.StageStatus) string {
	if s.Phase == phaseScheduled && s.PromoteAt != nil {
		return fmt.Sprintf("Promotes at %s", s.PromoteAt.UTC().Format(time.RFC3339))
	}
	return s.Message
}
