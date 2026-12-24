package git

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// cacheSize is how many checkouts are kept: enough for the configuration repository and the applications in use.
const cacheSize = 32

// Cache keeps the last checkouts, by repository and commit. A commit never changes, so a kept copy is as good as a
// new download; which commit a branch is at is still asked to the server every time.
type Cache struct {
	mu   sync.Mutex
	root string
	// keys is from the oldest to the newest.
	keys []string
}

// Shared is the cache of the hub.
var Shared = &Cache{}

// key names a checkout. The credentials are part of it: a copy is only given to who could have downloaded it.
func cacheKey(o Options, sha string) string {
	auth := ""
	if o.Auth != nil {
		auth = fmt.Sprintf("%#v", *o.Auth)
	}
	sum := sha256.Sum256([]byte(o.URL + "\x00" + sha + "\x00" + auth))
	return hex.EncodeToString(sum[:])
}

// copyTo writes the kept checkout into dest, when there is one.
func (c *Cache) copyTo(key, dest string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.Index(c.keys, key)
	if i < 0 {
		return false
	}
	if err := os.CopyFS(dest, os.DirFS(filepath.Join(c.root, key))); err != nil {
		// A broken copy is downloaded again.
		c.drop(i)
		_ = os.RemoveAll(dest)
		return false
	}
	c.keys = append(slices.Delete(c.keys, i, i+1), key)
	return true
}

// keep stores a copy of the checkout in src. It is only a saving: a failure changes nothing.
func (c *Cache) keep(key, src string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if slices.Contains(c.keys, key) {
		return
	}
	if c.root == "" {
		root, err := os.MkdirTemp("", "proacd-cache-")
		if err != nil {
			return
		}
		c.root = root
	}
	dir := filepath.Join(c.root, key)
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		_ = os.RemoveAll(dir)
		return
	}
	c.keys = append(c.keys, key)
	if len(c.keys) > cacheSize {
		c.drop(0)
	}
}

func (c *Cache) drop(i int) {
	_ = os.RemoveAll(filepath.Join(c.root, c.keys[i]))
	c.keys = slices.Delete(c.keys, i, i+1)
}
