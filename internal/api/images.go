package api

import (
	"context"
	"path"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	gitopsv1alpha1 "github.com/proacd/proacd/api/v1alpha1"
	"github.com/proacd/proacd/internal/imageupdate"
)

// imageCredential is what is typed to read a private registry. It is only written: the hub keeps it in a Secret of
// the pipeline and never sends it back.
type imageCredential struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func imageSecretName(pipeline, image string) string { return pipeline + "-image-" + image }

// checkImages validates the watched images of a pipeline.
func checkImages(project *gitopsv1alpha1.Project, spec *gitopsv1alpha1.PipelineSpec) error {
	names := map[string]bool{}
	for i := range spec.Images {
		img := &spec.Images[i]
		img.Name, img.Repository = strings.TrimSpace(img.Name), strings.TrimSpace(img.Repository)
		if errs := validation.IsDNS1123Label(img.Name); len(errs) > 0 || len(img.Name) > 40 {
			return &fieldError{"the image name " + img.Name + " must be lowercase letters, digits and dashes, up to 40"}
		}
		if names[img.Name] {
			return &fieldError{"the image " + img.Name + " is repeated"}
		}
		names[img.Name] = true
		repository, err := imageupdate.Normalize(img.Repository)
		if err != nil {
			return &fieldError{err.Error()}
		}
		if !imageupdate.Allowed(project.Spec.AllowedImages, repository) {
			return &fieldError{"the project " + project.Name + " does not allow the image " + repository + ": an administrator of the hub adds it to the allowed images of the project"}
		}
		img.Policy.Semver, img.Policy.Pattern = strings.TrimSpace(img.Policy.Semver), strings.TrimSpace(img.Policy.Pattern)
		if _, err := imageupdate.NewSelector(imageupdate.Policy{Semver: img.Policy.Semver, Pattern: img.Policy.Pattern}); err != nil {
			return &fieldError{"image " + img.Name + ": " + err.Error()}
		}
		img.Write.Key = strings.TrimSpace(img.Write.Key)
		if err := imageupdate.CheckKey(img.Write.Key); err != nil {
			return &fieldError{"image " + img.Name + ": " + err.Error()}
		}
		switch img.Write.Value {
		case "", "Tag", "Image", "Digest":
		default:
			return &fieldError{"the value written must be Tag, Image or Digest"}
		}
		if spec.Layout == layoutFile {
			img.Write.File = ""
			continue
		}
		file, err := cleanRelativePath(img.Write.File, "the file of the image "+img.Name)
		if err != nil {
			return err
		}
		if file == "" || file == "." {
			return &fieldError{"enter the file of the image " + img.Name + ", inside the folder of the first stage"}
		}
		img.Write.File = path.Clean(file)
	}
	return nil
}

// sameRegistry says whether a credential saved for one image may be used for another: never for another server,
// nor over a connection that stopped being encrypted.
func sameRegistry(a, b gitopsv1alpha1.ImageUpdate) bool {
	ra, errA := imageupdate.Normalize(a.Repository)
	rb, errB := imageupdate.Normalize(b.Repository)
	return errA == nil && errB == nil && imageupdate.Host(ra) == imageupdate.Host(rb) && a.PlainHTTP == b.PlainHTTP
}

// setImageSecrets decides the Secret of each image. What the client sends in secretRef is not used, so a pipeline
// cannot be pointed at another Secret, and a saved password cannot be sent to another server.
func setImageSecrets(p *gitopsv1alpha1.Pipeline, old []gitopsv1alpha1.ImageUpdate, in *pipelineBody) error {
	for i := range p.Spec.Images {
		img := &p.Spec.Images[i]
		img.SecretRef = nil
		cred, typed := in.ImageCredentials[img.Name]
		switch {
		case typed && cred.Password != "":
			if strings.TrimSpace(cred.Username) == "" {
				return &fieldError{"enter the user of the registry of the image " + img.Name}
			}
			if len(cred.Username) > maxTokenLength || len(cred.Password) > maxTokenLength {
				return &fieldError{"the registry credential is too long"}
			}
			img.SecretRef = &gitopsv1alpha1.SecretReference{Name: imageSecretName(p.Name, img.Name)}
		case slices.Contains(in.RemoveImageCredentials, img.Name):
		default:
			for _, o := range old {
				if o.Name == img.Name && sameRegistry(o, *img) {
					img.SecretRef = o.SecretRef
				}
			}
		}
	}
	return nil
}

// imageSecret finds a Secret the hub keeps for an image, refusing to touch one it did not make.
func (s *Server) imageSecret(ctx context.Context, p *gitopsv1alpha1.Pipeline, name string) (*corev1.Secret, error) {
	var secret corev1.Secret
	switch err := s.Client.Get(ctx, types.NamespacedName{Namespace: p.Namespace, Name: name}, &secret); {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	case !metav1.IsControlledBy(&secret, p):
		return nil, &fieldError{"a Secret named " + name + " already exists and is not kept by ProaCD: use another name"}
	}
	return &secret, nil
}

// checkImageSecrets refuses, before the pipeline is saved, a credential that would replace a foreign Secret.
func (s *Server) checkImageSecrets(ctx context.Context, p *gitopsv1alpha1.Pipeline, in *pipelineBody) error {
	for _, img := range p.Spec.Images {
		if in.ImageCredentials[img.Name].Password != "" {
			if _, err := s.imageSecret(ctx, p, imageSecretName(p.Name, img.Name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// saveImageSecrets writes the credentials typed and drops the ones no image uses any more.
func (s *Server) saveImageSecrets(ctx context.Context, p *gitopsv1alpha1.Pipeline, old []gitopsv1alpha1.ImageUpdate, in *pipelineBody) error {
	used := map[string]bool{}
	for _, img := range p.Spec.Images {
		if img.SecretRef != nil {
			used[img.SecretRef.Name] = true
		}
		cred := in.ImageCredentials[img.Name]
		if cred.Password == "" {
			continue
		}
		repository, err := imageupdate.Normalize(img.Repository)
		if err != nil {
			return err
		}
		config, err := imageupdate.DockerConfig(imageupdate.Host(repository), imageupdate.Credential{Username: strings.TrimSpace(cred.Username), Password: cred.Password})
		if err != nil {
			return err
		}
		name := imageSecretName(p.Name, img.Name)
		existing, err := s.imageSecret(ctx, p, name)
		if err != nil {
			return err
		}
		data := map[string][]byte{corev1.DockerConfigJsonKey: config}
		if existing != nil {
			existing.Data = data
			if err := s.Client.Update(ctx, existing); err != nil {
				return err
			}
			continue
		}
		secret := corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: p.Namespace}, Type: corev1.SecretTypeDockerConfigJson, Data: data}
		if err := controllerutil.SetControllerReference(p, &secret, s.Client.Scheme()); err != nil {
			return err
		}
		if err := s.Client.Create(ctx, &secret); err != nil {
			return err
		}
	}
	for _, o := range old {
		if o.SecretRef == nil || used[o.SecretRef.Name] || o.SecretRef.Name != imageSecretName(p.Name, o.Name) {
			continue
		}
		if secret, err := s.imageSecret(ctx, p, o.SecretRef.Name); err == nil && secret != nil {
			_ = s.Client.Delete(ctx, secret)
		}
	}
	return nil
}
