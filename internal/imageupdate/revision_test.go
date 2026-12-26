package imageupdate

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRevisionReadsTheLabelOfTheImage(t *testing.T) {
	blob := func(text string) (string, string) { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text))), text }
	configDigest, config := blob(`{"architecture":"amd64","os":"linux","config":{"Labels":{"org.opencontainers.image.revision":"abc123"}}}`)
	manifestDigest, manifest := blob(fmt.Sprintf(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",`+
		`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[]}`, configDigest, len(config)))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		digest, body, kind := manifestDigest, manifest, "application/vnd.oci.image.manifest.v1+json"
		if strings.Contains(r.URL.Path, "/blobs/") {
			digest, body, kind = configDigest, config, "application/octet-stream"
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Docker-Content-Digest", digest)
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer server.Close()

	source := Source{Repository: strings.TrimPrefix(server.URL, "http://") + "/shop/api", PlainHTTP: true}
	got, err := Client{}.Revision(t.Context(), source, "v1.0.0")
	if err != nil || got != "abc123" {
		t.Fatalf("revision %q, err %v", got, err)
	}
}
