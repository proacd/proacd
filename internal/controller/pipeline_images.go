package controller

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/git"
	"github.com/proacd/proacd/internal/imageupdate"
)

const (
	defaultImageInterval = 2 * time.Minute
	minImageInterval     = time.Minute
	registryTimeout      = 30 * time.Second

	imageValueTag    = "Tag"
	imageValueImage  = "Image"
	imageValueDigest = "Digest"
)

// imageChange is one value to write for a new version.
type imageChange struct {
	name, tag, key, value, reference string
	// file is relative to the root of the repository.
	file string
}

// updateImages looks for new versions of the watched images and writes them into the first stage, from where they
// go through the pipeline like any other change. The outcome of each image is kept in the status of the pipeline.
func (r *PipelineReconciler) updateImages(run *pipelineRun) {
	p := run.p
	// A CI announces the versions: the registry is not watched.
	if p.Annotations[DeployTokenAnnotation] != "" {
		p.Status.Images = nil
		return
	}
	old := map[string]gitopsv1alpha1.ImageStatus{}
	for _, s := range p.Status.Images {
		old[s.Name] = s
	}
	interval := defaultImageInterval
	if d := p.Spec.ImageCheckInterval; d != nil && d.Duration > 0 {
		interval = max(d.Duration, minImageInterval)
	}
	// An edited pipeline is looked at right away.
	ready := meta.FindStatusCondition(p.Status.Conditions, ConditionReady)
	edited := ready == nil || ready.ObservedGeneration != p.Generation

	var statuses []gitopsv1alpha1.ImageStatus
	var changes []imageChange
	for _, img := range p.Spec.Images {
		st, seen := old[img.Name]
		st.Name = img.Name
		if seen && !edited && st.CheckedAt != nil && run.now.Sub(st.CheckedAt.Time) < interval {
			statuses = append(statuses, st)
			continue
		}
		st.CheckedAt, st.Message = &metav1.Time{Time: run.now}, ""
		change, err := r.checkImage(run, img, &st)
		if err != nil {
			st.Message = err.Error()
			logf.FromContext(run.ctx).Info("Could not check image", "pipeline", p.Name, "image", img.Name, "error", err.Error())
		}
		if change != nil {
			changes = append(changes, *change)
		}
		statuses = append(statuses, st)
	}
	if len(changes) > 0 {
		r.writeImages(run, changes, statuses)
	}
	// Nil when nothing is watched, which clears what was kept before.
	p.Status.Images = statuses
}

// imageSource finds where and how to read an image, if the project allows it.
func (r *PipelineReconciler) imageSource(ctx context.Context, p *gitopsv1alpha1.Pipeline, img gitopsv1alpha1.ImageUpdate) (imageupdate.Source, error) {
	var src imageupdate.Source
	repository, err := imageupdate.Normalize(img.Repository)
	if err != nil {
		return src, err
	}
	var project gitopsv1alpha1.Project
	if err := r.Get(ctx, types.NamespacedName{Namespace: HubNamespace, Name: p.Spec.Project}, &project); err != nil {
		return src, fmt.Errorf("reading project %q: %w", p.Spec.Project, err)
	}
	if !imageupdate.Allowed(project.Spec.AllowedImages, repository) {
		return src, fmt.Errorf("the project %q does not allow the image %s: add it to allowedImages", project.Name, repository)
	}
	src = imageupdate.Source{Repository: repository, PlainHTTP: img.PlainHTTP}
	if ref := img.SecretRef; ref == nil {
		// The credential of a registered registry, never sent without TLS.
		if !img.PlainHTTP {
			src.Credential, err = r.registryCredential(ctx, p.Spec.Project, imageupdate.Host(repository))
			if err != nil {
				return src, err
			}
		}
	} else {
		var secret corev1.Secret
		if err := r.Get(ctx, types.NamespacedName{Namespace: p.Namespace, Name: ref.Name}, &secret); err != nil {
			if apierrors.IsNotFound(err) {
				return src, fmt.Errorf("the Secret %q with the registry credential was not found", ref.Name)
			}
			return src, fmt.Errorf("reading the Secret %q: %w", ref.Name, err)
		}
		src.Credential, err = imageupdate.CredentialFor(secret.Data[corev1.DockerConfigJsonKey], imageupdate.Host(repository))
		if err != nil {
			return src, fmt.Errorf("the Secret %q: %w", ref.Name, err)
		}
	}
	return src, nil
}

// imageFile is the file of the first stage that holds the version of an image, relative to the repository.
func imageFile(p *gitopsv1alpha1.Pipeline) (string, error) {
	if len(p.Spec.Stages) == 0 || p.Spec.Stages[0].Path == "" {
		return "", errors.New("the first stage needs a path")
	}
	// The leading slash makes ".." harmless.
	return strings.TrimPrefix(filepath.Clean("/"+p.Spec.Stages[0].Path), "/"), nil
}

// readInside reads a regular file of a checkout, refusing links that would lead out of it.
func readInside(root, rel string) (string, []byte, fs.FileMode, error) {
	full := filepath.Join(root, rel)
	info, err := os.Lstat(full)
	if err != nil {
		return "", nil, 0, fmt.Errorf("reading %s: %w", rel, errors.Unwrap(err))
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", nil, 0, err
	}
	realFile, err := filepath.EvalSymlinks(full)
	if err != nil || !info.Mode().IsRegular() || !strings.HasPrefix(realFile, realRoot+string(filepath.Separator)) {
		return "", nil, 0, fmt.Errorf("%s is not a regular file of the repository", rel)
	}
	data, err := os.ReadFile(realFile)
	return realFile, data, info.Mode().Perm(), err
}

// tagOf is the tag of an image reference such as registry:5000/api:1.2@sha256:...
func tagOf(reference string) string {
	reference, _, _ = strings.Cut(reference, "@")
	name := reference[strings.LastIndex(reference, "/")+1:]
	_, tag, _ := strings.Cut(name, ":")
	return tag
}

// checkImage asks the registry for the newest accepted tag and returns what has to be written, if anything.
func (r *PipelineReconciler) checkImage(run *pipelineRun, img gitopsv1alpha1.ImageUpdate, st *gitopsv1alpha1.ImageStatus) (*imageChange, error) {
	selector, err := imageupdate.NewSelector(imageupdate.Policy{Semver: img.Policy.Semver, Pattern: img.Policy.Pattern})
	if err != nil {
		return nil, err
	}
	file, err := imageFile(run.p)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(run.ctx, registryTimeout)
	defer cancel()
	src, err := r.imageSource(ctx, run.p, img)
	if err != nil {
		return nil, err
	}
	registry := r.Registry
	if registry == nil {
		registry = imageupdate.Client{}
	}
	tags, err := registry.Tags(ctx, src)
	if err != nil {
		return nil, fmt.Errorf("listing the tags of %s: %w", src.Repository, err)
	}
	latest, ok := selector.Newest(tags)
	if !ok {
		return nil, fmt.Errorf("no tag of %s matches the policy", src.Repository)
	}
	st.Latest = latest

	dir, _, err := run.co.get()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", run.branch, err)
	}
	_, data, _, err := readInside(dir, file)
	if err != nil {
		return nil, err
	}
	current, err := imageupdate.Value(data, img.Write.Key)
	if err != nil {
		return nil, fmt.Errorf("%s in %s: %w", img.Write.Key, file, err)
	}

	// The repository is written as the user wrote it, so nginx does not become docker.io/library/nginx.
	name := strings.TrimSpace(img.Repository)
	value, currentTag, digest := latest, current, ""
	switch img.Write.Value {
	case imageValueImage:
		value, currentTag = name+":"+latest, tagOf(current)
	case imageValueDigest:
		if digest, err = registry.Digest(ctx, src, latest); err != nil {
			return nil, fmt.Errorf("reading the digest of %s:%s: %w", src.Repository, latest, err)
		}
		// A digest says nothing about versions, so only what was written before is compared.
		value, currentTag = digest, ""
	}

	switch {
	case current == value:
		st.Written = latest
		return nil, nil
	case st.Written == latest:
		st.Message = fmt.Sprintf("%s was written before and Git was changed since: waiting for a newer tag", latest)
		return nil, nil
	case img.Write.Value != imageValueDigest && !selector.Newer(latest, currentTag):
		st.Message = fmt.Sprintf("Git has %s, which is not older than %s", currentTag, latest)
		return nil, nil
	}
	if digest == "" {
		// Only informative, for the commit message.
		digest, _ = registry.Digest(ctx, src, latest)
	}
	reference := src.Repository + ":" + latest
	if digest != "" {
		reference += "@" + digest
	}
	return &imageChange{name: img.Name, tag: latest, key: img.Write.Key, value: value, reference: reference, file: file}, nil
}

// writeImages commits the new versions in one commit and records the outcome in the statuses.
func (r *PipelineReconciler) writeImages(run *pipelineRun, changes []imageChange, statuses []gitopsv1alpha1.ImageStatus) {
	report := func(message string, written bool) {
		for i := range statuses {
			for _, c := range changes {
				if statuses[i].Name == c.name {
					statuses[i].Message = message
					if written {
						statuses[i].Written = c.tag
					}
				}
			}
		}
	}
	switch {
	case run.p.Spec.Paused:
		report("The pipeline is paused: the new version is not written", false)
		return
	case run.p.Spec.Strategy == strategyPullRequest:
		report("Image updates are not supported yet with the PullRequest strategy", false)
		return
	}

	stage := run.p.Spec.Stages[0].Name
	what, images := make([]string, len(changes)), make([]string, len(changes))
	for i, c := range changes {
		what[i], images[i] = c.name+" to "+c.tag, "Image: "+c.reference
	}
	message := fmt.Sprintf("Update %s in %s\n\nPipeline: %s\n%s", strings.Join(what, ", "), stage, run.p.Name, strings.Join(images, "\n"))

	commit, err := run.gp.CommitAndPush(run.ctx, run.gitOpts, git.CommitOptions{BaseBranch: run.branch, PushBranch: run.branch, Message: message},
		func(workdir string) error {
			for _, c := range changes {
				full, data, mode, err := readInside(workdir, c.file)
				if err != nil {
					return err
				}
				out, err := imageupdate.SetValue(data, c.key, c.value)
				if err != nil {
					return fmt.Errorf("%s in %s: %w", c.key, c.file, err)
				}
				if err := os.WriteFile(full, out, mode); err != nil {
					return err
				}
			}
			return nil
		})
	if err != nil {
		report("Writing to Git: "+err.Error(), false)
		return
	}
	report("", true)
	logf.FromContext(run.ctx).Info("Updated images", "pipeline", run.p.Name, "images", strings.Join(what, ", "), "commit", short(commit))
}

// registryCredential is the credential of the Registry that serves a host and allows the project, or none.
func (r *PipelineReconciler) registryCredential(ctx context.Context, project, host string) (imageupdate.Credential, error) {
	var none imageupdate.Credential
	var list gitopsv1alpha1.RegistryList
	if err := r.List(ctx, &list, client.InNamespace(HubNamespace)); err != nil {
		return none, fmt.Errorf("listing the registries: %w", err)
	}
	slices.SortFunc(list.Items, func(a, b gitopsv1alpha1.Registry) int { return strings.Compare(a.Name, b.Name) })
	for _, reg := range list.Items {
		if imageupdate.NormalizeHost(reg.Spec.Host) != host || !slices.Contains(reg.Spec.Projects, project) {
			continue
		}
		var secret corev1.Secret
		if err := r.Get(ctx, types.NamespacedName{Namespace: reg.Namespace, Name: reg.Spec.SecretRef.Name}, &secret); err != nil {
			return none, fmt.Errorf("reading the credential of the registry %q: %w", reg.Name, err)
		}
		cred, err := imageupdate.CredentialFor(secret.Data[corev1.DockerConfigJsonKey], host)
		if err != nil {
			return none, fmt.Errorf("the registry %q: %w", reg.Name, err)
		}
		return cred, nil
	}
	return none, nil
}
