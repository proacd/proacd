/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"net/http"
	"os"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	proacdv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/api"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
	"github.com/proacd/proacd/internal/notify"
	"github.com/proacd/proacd/internal/tunnel"
	"github.com/proacd/proacd/web"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(proacdv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// nolint:gocyclo
func main() {
	var metricsAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var agentPublicURL, agentImage, agentChartVersion, externalURL string
	var agentAddr, agentCertFile, agentKeyFile string
	var apiAddr, oidcIssuer, oidcClientID, oidcGroupsClaim, adminGroups, usersNamespace string
	var localUsers bool
	var sessionTTL time.Duration
	var tlsOpts []func(*tls.Config)
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	opts := zap.Options{
		Development: true,
	}
	flag.StringVar(&agentAddr, "agent-bind-address", ":8090",
		"The address where cluster agents connect. Use 0 to disable the agent endpoint.")
	flag.StringVar(&agentPublicURL, "agent-public-url", "",
		"The address agents of other clusters reach the hub at, offered when a cluster is added.")
	flag.StringVar(&agentImage, "agent-image", "",
		"The image of the agent offered when a cluster is added. Empty uses the latest release.")
	flag.StringVar(&agentChartVersion, "agent-chart-version", "",
		"The version of the chart of the agent offered when a cluster is added. Empty uses the latest release.")
	flag.StringVar(&externalURL, "external-url", "",
		"The address people reach the hub at, used in the links of notifications.")
	flag.StringVar(&agentCertFile, "agent-cert-file", "",
		"The TLS certificate of the agent endpoint. Leave empty to serve plain HTTP behind a TLS-terminating proxy.")
	flag.StringVar(&agentKeyFile, "agent-key-file", "", "The TLS key of the agent endpoint.")
	flag.StringVar(&apiAddr, "api-bind-address", ":8082", "The address of the REST API. Use 0 to disable it.")
	flag.StringVar(&oidcIssuer, "oidc-issuer", "",
		"The OIDC issuer URL. The API is only served when an issuer and a client ID are set.")
	flag.StringVar(&oidcClientID, "oidc-client-id", "", "The OIDC client ID that ID tokens must be issued for.")
	flag.StringVar(&oidcGroupsClaim, "oidc-groups-claim", "groups", "The ID token claim that lists the groups of a user.")
	flag.StringVar(&adminGroups, "admin-groups", "",
		"Comma separated groups that hold every permission in every project.")
	flag.BoolVar(&localUsers, "local-users", true,
		"Let the User resources of the hub sign in with a user name and a password. "+
			"A new installation gets an administrator called admin, with a generated password in the Secret admin-password.")
	flag.StringVar(&usersNamespace, "users-namespace", "",
		"The namespace of the User resources and their Secrets. Defaults to the namespace the hub runs in.")
	flag.DurationVar(&sessionTTL, "session-ttl", 12*time.Hour, "How long a signed in User stays signed in.")
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	// What the projects share (the projects, repositories, clusters and users, and the host keys trusted for
	// SSH) is kept in the namespace of the hub; each project has a namespace of its own for the rest.
	controller.HubNamespace = hubNamespace(usersNamespace)

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Initial webhook TLS options
	webhookTLSOpts := tlsOpts
	webhookServerOptions := webhook.Options{
		TLSOpts: webhookTLSOpts,
	}

	if len(webhookCertPath) > 0 {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates",
			"webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

		webhookServerOptions.CertDir = webhookCertPath
		webhookServerOptions.CertName = webhookCertName
		webhookServerOptions.KeyName = webhookCertKey
	}

	webhookServer := webhook.NewServer(webhookServerOptions)

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	// More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// If the certificate is not specified, controller-runtime will automatically
	// generate self-signed certificates for the metrics server. While convenient for development and testing,
	// this setup is not recommended for production.
	//
	// TODO(user): If you enable certManager, uncomment the following lines:
	// - [METRICS-WITH-CERTS] at config/default/kustomization.yaml to generate and use certificates
	// managed by cert-manager for the metrics server.
	// - [PROMETHEUS-WITH-CERTS] at config/prometheus/kustomization.yaml for TLS certification.
	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsServerOptions,
		WebhookServer:          webhookServer,
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "eaaf1359.proacd.io",
		// LeaderElectionReleaseOnCancel defines if the leader should step down voluntarily
		// when the Manager ends. This requires the binary to immediately end when the
		// Manager is stopped, otherwise, this setting is unsafe. Setting this significantly
		// speeds up voluntary leader transitions as the new leader don't have to wait
		// LeaseDuration time first.
		//
		// In the default scaffold provided, the program ends immediately after
		// the manager stops, so would be fine to enable this option. However,
		// if you are doing or is intended to do any operation such as perform cleanups
		// after the manager stops then its usage might be unsafe.
		// LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	local, err := controller.NewInClusterResolver(mgr.GetConfig(), mgr.GetRESTMapper())
	if err != nil {
		setupLog.Error(err, "Failed to create the in-cluster resolver")
		os.Exit(1)
	}
	var (
		clusters controller.ClusterResolver = local
		agents   controller.AgentStatus
	)
	if agentAddr != "0" {
		hub := tunnel.NewHub(controller.NewTokenVerifier(mgr.GetAPIReader()))
		mux := http.NewServeMux()
		mux.Handle("/connect", hub)
		if err := mgr.Add(httpServer("agent", agentAddr, agentCertFile, agentKeyFile, mux)); err != nil {
			setupLog.Error(err, "Failed to add the agent endpoint")
			os.Exit(1)
		}
		clusters = &controller.HubResolver{Local: local, Hub: hub}
		agents = hub
	}
	if err := (&controller.ApplicationReconciler{
		Client:   mgr.GetClient(),
		Scheme:   mgr.GetScheme(),
		Clusters: clusters,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "application")
		os.Exit(1)
	}
	if err := (&controller.PipelineReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "pipeline")
		os.Exit(1)
	}
	if err := (&controller.ClusterReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
		Agents: agents,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "cluster")
		os.Exit(1)
	}
	if err := (&controller.RepositoryReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "repository")
		os.Exit(1)
	}
	ctx := ctrl.SetupSignalHandler()
	oidcOn := oidcIssuer != "" && oidcClientID != ""
	if apiAddr != "0" && (oidcOn || localUsers) {
		var verifiers auth.Chain
		admins := splitList(adminGroups)
		server := &api.Server{
			Client:     mgr.GetClient(),
			Clusters:   clusters,
			Authorizer: auth.Authorizer{AdminGroups: admins},
			Namespace:  hubNamespace(usersNamespace),

			AgentPublicURL: agentPublicURL,
			AgentImage:     agentImage,

			AgentChartVersion: agentChartVersion,

			OIDCIssuer:   oidcIssuer,
			OIDCClientID: oidcClientID,
			UI:           web.FS(),
		}
		if oidcOn {
			verifier, err := auth.NewOIDCVerifier(ctx, auth.OIDCConfig{
				Issuer: oidcIssuer, ClientID: oidcClientID, GroupsClaim: oidcGroupsClaim,
			})
			if err != nil {
				setupLog.Error(err, "Failed to set up OIDC")
				os.Exit(1)
			}
			verifiers = append(verifiers, verifier)
		}
		if localUsers {
			ns := hubNamespace(usersNamespace)
			// A client of its own: the manager's reads come from a cache that could be late about a password change.
			direct, err := client.New(mgr.GetConfig(), client.Options{Scheme: scheme})
			if err != nil {
				setupLog.Error(err, "Failed to create a client for users")
				os.Exit(1)
			}
			key, err := auth.LoadOrCreateKey(ctx, direct, ns)
			if err != nil {
				setupLog.Error(err, "Failed to load the session key", "namespace", ns)
				os.Exit(1)
			}
			local := &auth.Local{Client: direct, Namespace: ns, Key: key, TTL: sessionTTL}
			verifiers = append(verifiers, local)
			server.Local, server.Namespace = local, ns
			server.Authorizer.AdminGroups = append(server.Authorizer.AdminGroups, auth.AdminGroup)
			if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
				created, err := controller.EnsureAdminUser(ctx, mgr.GetClient(), ns)
				if err != nil {
					return err
				}
				if created {
					setupLog.Info("Created the User admin; read its password with: "+
						"kubectl -n "+ns+" get secret admin-password -o jsonpath='{.data.password}' | base64 -d", "namespace", ns)
				}
				return nil
			})); err != nil {
				setupLog.Error(err, "Failed to add the first administrator")
				os.Exit(1)
			}
		}
		server.Verifier = verifiers
		if server.UI == nil {
			setupLog.Info("The UI was not built into this binary; serving only the API")
		}
		if err := mgr.Add(httpServer("api", apiAddr, "", "", server.Handler())); err != nil {
			setupLog.Error(err, "Failed to add the API endpoint")
			os.Exit(1)
		}
	} else {
		setupLog.Info("The REST API is disabled: set --oidc-issuer and --oidc-client-id, or --local-users, to enable it")
	}
	if err := (&controller.UserReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "user")
		os.Exit(1)
	}
	// Tells the notification channels what changes in the hub.
	if err := mgr.Add(&notify.Watcher{
		Client: mgr.GetClient(), Reader: mgr.GetAPIReader(), Sender: notify.NewSender(),
		Namespace: controller.HubNamespace, URL: externalURL,
	}); err != nil {
		setupLog.Error(err, "Failed to add the notifications")
		os.Exit(1)
	}

	if err := (&controller.ProjectReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "project")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctx); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}

// httpServer serves a handler for as long as the manager runs.
func httpServer(name, addr, certFile, keyFile string, handler http.Handler) manager.Runnable {
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	return manager.RunnableFunc(func(ctx context.Context) error {
		go func() {
			<-ctx.Done()
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutdown)
		}()
		setupLog.Info("Serving endpoint", "name", name, "address", addr, "tls", certFile != "")
		var err error
		if certFile != "" {
			err = srv.ListenAndServeTLS(certFile, keyFile)
		} else {
			err = srv.ListenAndServe()
		}
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	})
}

// hubNamespace is where the hub keeps its Users: the namespace it runs in, unless told otherwise.
func hubNamespace(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if b, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); err == nil {
		if ns := strings.TrimSpace(string(b)); ns != "" {
			return ns
		}
	}
	return "proacd-system"
}

func splitList(s string) []string {
	var out []string
	for v := range strings.SplitSeq(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
