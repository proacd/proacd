package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/imageupdate"
)

// PromotedImage is the tag of an image that a promotion into stage i takes from the stage before it, and how to
// read that image in its registry.
func PromotedImage(ctx context.Context, c client.Client, p *gitopsv1alpha1.Pipeline, i int, image string) (imageupdate.Source, string, error) {
	var none imageupdate.Source
	if i <= 0 || i >= len(p.Spec.Stages) {
		return none, "", errors.New("nothing is promoted into the first stage")
	}
	wanted, err := imageupdate.Normalize(image)
	if err != nil {
		return none, "", err
	}
	var repo gitopsv1alpha1.Repository
	if err := c.Get(ctx, types.NamespacedName{Namespace: HubNamespace, Name: p.Spec.Repository}, &repo); err != nil {
		return none, "", fmt.Errorf("reading the repository %q: %w", p.Spec.Repository, err)
	}
	prev := p.Spec.Stages[i-1]
	var env gitopsv1alpha1.Environment
	if err := c.Get(ctx, types.NamespacedName{Namespace: p.Namespace, Name: prev.Environment}, &env); err != nil {
		return none, "", fmt.Errorf("reading the environment %q: %w", prev.Environment, err)
	}
	var apps gitopsv1alpha1.ApplicationList
	if err := c.List(ctx, &apps, client.InNamespace(p.Namespace)); err != nil {
		return none, "", err
	}
	var tags []string
	for _, app := range applicationsFor(pipelineApplications(apps.Items, &repo, p.Spec.Stages), env) {
		for _, running := range app.Status.Images {
			name, tag := splitImage(running)
			if got, err := imageupdate.Normalize(name); err == nil && got == wanted && tag != "" && !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
	}
	switch len(tags) {
	case 0:
		return none, "", fmt.Errorf("the stage %q does not run a tag of %s", prev.Name, image)
	case 1:
	default:
		return none, "", fmt.Errorf("the stage %q runs more than one tag of %s: %s", prev.Name, image, strings.Join(tags, ", "))
	}

	// The image is read the way the pipeline reads it, with its own credential or the one of a registry.
	update := gitopsv1alpha1.ImageUpdate{Repository: image}
	for _, watched := range p.Spec.Images {
		if got, err := imageupdate.Normalize(watched.Repository); err == nil && got == wanted {
			update = watched
		}
	}
	src, err := (&PipelineReconciler{Client: c}).imageSource(ctx, p, update)
	return src, tags[0], err
}

// splitImage separates a running image, such as ghcr.io/acme/api:1.0.0@sha256:…, into its repository and tag.
func splitImage(image string) (string, string) {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		return image[:i], image[i+1:]
	}
	return image, ""
}
