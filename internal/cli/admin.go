package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/auth"
	"github.com/proacd/proacd/internal/controller"
)

// clusterOf reads the cluster a kubeconfig points at, as kubectl would choose it.
func clusterOf(kubeconfig, contextName string) (client.Reader, string, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = kubeconfig
	loaded := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: contextName})
	cfg, err := loaded.ClientConfig()
	if err != nil {
		return nil, "", fmt.Errorf("reading the kubeconfig: %w", err)
	}
	raw, err := loaded.RawConfig()
	if err != nil {
		return nil, "", fmt.Errorf("reading the kubeconfig: %w", err)
	}
	if contextName == "" {
		contextName = raw.CurrentContext
	}
	scheme := runtime.NewScheme()
	if err := errors.Join(clientgoscheme.AddToScheme(scheme), gitopsv1alpha1.AddToScheme(scheme)); err != nil {
		return nil, "", err
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, "", fmt.Errorf("reaching the cluster: %w", err)
	}
	return c, contextName, nil
}

func adminCmd(e *Env) *cobra.Command {
	admin := &cobra.Command{Use: "admin", Short: "Look after the hub from its cluster"}

	var kubeconfig, contextName, namespace string
	password := &cobra.Command{
		Use:   "password",
		Short: "Show the password of the user admin",
		Long: "Reads the password of the user admin from the cluster of the hub, with your kubeconfig.\n" +
			"No sign in is needed, only permission to read the Users and Secrets of the hub namespace.\n" +
			"The password alone goes to the standard output.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			open := e.Cluster
			if open == nil {
				open = clusterOf
			}
			reader, current, err := open(kubeconfig, contextName)
			if err != nil {
				return err
			}
			if current != "" {
				_, _ = fmt.Fprintf(e.Err, "Context %s, namespace %s\n", current, namespace)
			}
			pw, err := adminPassword(cmd.Context(), reader, namespace)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(e.Out, pw)
			return err
		},
	}
	password.Flags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig file (default: $KUBECONFIG or ~/.kube/config)")
	password.Flags().StringVar(&contextName, "context", "", "Context of the kubeconfig (default: the current one)")
	password.Flags().StringVarP(&namespace, "namespace", "n", "proacd-system", "Namespace of the hub")
	admin.AddCommand(password)
	return admin
}

func adminPassword(ctx context.Context, c client.Reader, namespace string) (string, error) {
	var user gitopsv1alpha1.User
	if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: controller.AdminUserName}, &user); err != nil {
		if apierrors.IsNotFound(err) {
			return "", fmt.Errorf("there is no user %s in namespace %s: check the context, or pass -n with the namespace of the hub",
				controller.AdminUserName, namespace)
		}
		return "", fmt.Errorf("reading the user %s: %w", controller.AdminUserName, err)
	}
	name, key := auth.PasswordSecret(&user)
	var secret corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &secret); err != nil {
		return "", fmt.Errorf("reading the Secret %s: %w", name, err)
	}
	if len(secret.Data[key]) == 0 {
		return "", fmt.Errorf("the Secret %s has no key %q", name, key)
	}
	return string(secret.Data[key]), nil
}
