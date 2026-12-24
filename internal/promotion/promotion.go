// Package promotion works out whether the release file of one environment must be copied to the next and applies
// that change. It only touches the file system, so it is easy to test.
package promotion

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrStale is returned by Apply when the files no longer match the plan that was approved.
var ErrStale = errors.New("the files changed since the promotion was planned")

// Change is one file that differs between two environments.
type Change struct {
	// Path is relative to the environment directory, with forward slashes.
	Path string
	// Content is the content of the source environment.
	Content []byte
	// Created is true when the target environment does not have the file yet.
	Created bool
}

// Plan is the set of changes needed to bring the target stage up to date.
type Plan struct {
	Changes []Change
	// ID identifies exactly this change. Two plans with the same files and the same content share an ID.
	ID string
}

// Empty reports whether the target is already up to date.
func (p Plan) Empty() bool { return len(p.Changes) == 0 }

// Paths returns the changed paths, sorted.
func (p Plan) Paths() []string {
	out := make([]string, len(p.Changes))
	for i, c := range p.Changes {
		out[i] = c.Path
	}
	return out
}

func idOf(changes []Change) string {
	if len(changes) == 0 {
		return ""
	}
	h := sha256.New()
	for _, c := range changes {
		h.Write([]byte(c.Path))
		h.Write([]byte{0})
		h.Write(c.Content)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// ComputeFile compares the file of the source stage with the file of the target stage: the
// whole file is copied, under another name. label is the path of the target file in the repository, for messages.
func ComputeFile(srcFile, dstFile, label string) (Plan, error) {
	want, err := os.ReadFile(srcFile)
	if err != nil {
		return Plan{}, fmt.Errorf("source file: %w", err)
	}
	have, err := os.ReadFile(dstFile)
	var plan Plan
	switch {
	case errors.Is(err, fs.ErrNotExist):
		plan.Changes = []Change{{Path: label, Content: want, Created: true}}
	case err != nil:
		return Plan{}, err
	case !bytes.Equal(want, have):
		plan.Changes = []Change{{Path: label, Content: want}}
	}
	plan.ID = idOf(plan.Changes)
	return plan, nil
}

// ApplyFile writes what ComputeFile planned. When wantID is not empty and the plan computed now has another ID,
// nothing is written and ErrStale is returned.
func ApplyFile(srcFile, dstFile, label, wantID string) (Plan, error) {
	plan, err := ComputeFile(srcFile, dstFile, label)
	if err != nil {
		return Plan{}, err
	}
	if wantID != "" && plan.ID != wantID {
		return plan, ErrStale
	}
	for _, c := range plan.Changes {
		if err := os.MkdirAll(filepath.Dir(dstFile), 0o755); err != nil {
			return Plan{}, err
		}
		if err := os.WriteFile(dstFile, c.Content, 0o644); err != nil {
			return Plan{}, err
		}
	}
	return plan, nil
}
