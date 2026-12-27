package controller

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/imageupdate"
)

const (
	// DeployTokenAnnotation holds the SHA-256 of the token a CI announces new versions with. While a pipeline has
	// one, its registry is not watched: the version is what the CI says.
	DeployTokenAnnotation = "gitops.proacd.io/deploy-token"
	// DeploysAnnotation holds the last versions a CI announced, newest first, as JSON.
	DeploysAnnotation = "gitops.proacd.io/deploys"
)

// ImageSource finds where and how to read an image of a pipeline, if its project allows it.
func ImageSource(ctx context.Context, c client.Client, p *gitopsv1alpha1.Pipeline, img gitopsv1alpha1.ImageUpdate) (imageupdate.Source, error) {
	return (&PipelineReconciler{Client: c}).imageSource(ctx, p, img)
}
