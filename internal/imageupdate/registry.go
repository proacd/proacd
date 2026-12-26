package imageupdate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"

	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
)

// maxTags stops a registry that never ends its list.
const maxTags = 20_000

func encodeAuth(user, pass string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
}

func decodeAuth(s string) (user, pass string, ok bool) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", "", false
	}
	return strings.Cut(string(b), ":")
}

// Source says how to read one repository.
type Source struct {
	// Repository is a normalized repository.
	Repository string
	Credential Credential
	PlainHTTP  bool
}

// Registry reads OCI registries.
type Registry interface {
	Tags(ctx context.Context, s Source) ([]string, error)
	Digest(ctx context.Context, s Source, tag string) (string, error)
}

// Client is the Registry that talks to real registries.
type Client struct{}

func (Client) open(s Source) (*remote.Repository, error) {
	repo, err := remote.NewRepository(s.Repository)
	if err != nil {
		return nil, err
	}
	repo.PlainHTTP = s.PlainHTTP
	client := &auth.Client{Cache: auth.NewCache()}
	if s.Credential.Password != "" {
		// Only for the host of the repository.
		client.Credential = auth.StaticCredential(repo.Reference.Host(), auth.Credential{
			Username: s.Credential.Username, Password: s.Credential.Password,
		})
	}
	repo.Client = client
	return repo, nil
}

// Tags lists the tags of a repository.
func (c Client) Tags(ctx context.Context, s Source) ([]string, error) {
	repo, err := c.open(s)
	if err != nil {
		return nil, err
	}
	var all []string
	err = repo.Tags(ctx, "", func(tags []string) error {
		if all = append(all, tags...); len(all) > maxTags {
			return fmt.Errorf("the repository has more than %d tags", maxTags)
		}
		return nil
	})
	return all, err
}

// revisionLabel is where a build writes the commit an image was built from.
const revisionLabel = "org.opencontainers.image.revision"

// Revision is the commit an image says it was built from, or empty when it does not say.
func (c Client) Revision(ctx context.Context, s Source, tag string) (string, error) {
	repo, err := c.open(s)
	if err != nil {
		return "", err
	}
	desc, data, err := oras.FetchBytes(ctx, repo, tag, oras.DefaultFetchBytesOptions)
	if err != nil {
		return "", err
	}
	var doc struct {
		Manifests   []ocispec.Descriptor `json:"manifests"`
		Config      ocispec.Descriptor   `json:"config"`
		Annotations map[string]string    `json:"annotations"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", fmt.Errorf("reading the manifest %s: %w", desc.Digest, err)
	}
	if v := doc.Annotations[revisionLabel]; v != "" {
		return v, nil
	}
	// An image for several platforms: any of them was built from the same commit.
	for _, m := range doc.Manifests {
		if m.Platform == nil || m.Platform.OS != "unknown" {
			return c.Revision(ctx, s, m.Digest.String())
		}
	}
	if doc.Config.Digest == "" {
		return "", nil
	}
	_, data, err = oras.FetchBytes(ctx, repo.Blobs(), doc.Config.Digest.String(), oras.DefaultFetchBytesOptions)
	if err != nil {
		return "", err
	}
	var config ocispec.Image
	if err := json.Unmarshal(data, &config); err != nil {
		return "", fmt.Errorf("reading the configuration of the image: %w", err)
	}
	return config.Config.Labels[revisionLabel], nil
}

// Digest is the digest a tag points at.
func (c Client) Digest(ctx context.Context, s Source, tag string) (string, error) {
	repo, err := c.open(s)
	if err != nil {
		return "", err
	}
	d, err := repo.Resolve(ctx, tag)
	if err != nil {
		return "", err
	}
	return d.Digest.String(), nil
}
