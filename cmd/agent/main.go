// Command agent runs in a workload cluster. It connects out to the ProaCD hub
// and applies the Kubernetes API requests the hub sends, using its own service account.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"github.com/proacd/proacd/internal/tunnel"
)

// version is set at build time with -ldflags.
var version = "dev"

func main() {
	var hubURL, namespace, cluster, tokenFile, token string
	flag.StringVar(&hubURL, "hub-url", os.Getenv("PROACD_HUB_URL"),
		"Address of the hub, for example https://proacd.example.com/connect")
	flag.StringVar(&namespace, "namespace", os.Getenv("PROACD_CLUSTER_NAMESPACE"),
		"Namespace of the Cluster resource in the hub")
	flag.StringVar(&cluster, "cluster", os.Getenv("PROACD_CLUSTER_NAME"),
		"Name of the Cluster resource in the hub")
	flag.StringVar(&tokenFile, "token-file", os.Getenv("PROACD_TOKEN_FILE"),
		"File that holds the agent token")
	opts := zap.Options{Development: false}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	log := ctrl.Log.WithName("agent")

	if tokenFile != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			log.Error(err, "Failed to read the token file")
			os.Exit(1)
		}
		token = strings.TrimSpace(string(b))
	}

	cfg, err := rest.InClusterConfig()
	if err != nil {
		cfg, err = ctrl.GetConfig() // allows running outside a cluster with a kubeconfig
	}
	if err != nil {
		log.Error(err, "Failed to load the Kubernetes configuration")
		os.Exit(1)
	}
	transport, err := rest.TransportFor(cfg)
	if err != nil {
		log.Error(err, "Failed to create the Kubernetes transport")
		os.Exit(1)
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		log.Error(err, "Failed to create the Kubernetes client")
		os.Exit(1)
	}

	a := &tunnel.Agent{
		HubURL: hubURL, Namespace: namespace, Cluster: cluster, Token: token,
		APIServer: cfg.Host, Transport: transport, Version: version, Log: log,
		KubernetesVersion: func(context.Context) (string, error) {
			raw, err := kube.Discovery().RESTClient().Get().AbsPath("/version").DoRaw(context.Background())
			if err != nil {
				return "", err
			}
			var v struct {
				GitVersion string `json:"gitVersion"`
			}
			if err := json.Unmarshal(raw, &v); err != nil {
				return "", err
			}
			return v.GitVersion, nil
		},
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go serveHealth(ctx)
	if err := a.Run(ctx); err != nil {
		log.Error(err, "The agent stopped")
		os.Exit(1)
	}
}

// serveHealth answers the liveness probe.
func serveHealth(ctx context.Context) {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := &http.Server{Addr: ":8081", Handler: mux}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	_ = srv.ListenAndServe()
}
