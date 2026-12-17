// Package promotion works out which files must be copied from one environment
// directory to the next and applies that change. It only touches the file
// system, so it is easy to test.
package promotion

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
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

// ValidatePatterns rejects patterns that could leave the environment directory.
func ValidatePatterns(patterns []string) error {
	if len(patterns) == 0 {
		return errors.New("no file patterns")
	}
	for _, p := range patterns {
		if p == "" || path.IsAbs(p) || strings.HasPrefix(path.Clean(p), "..") || strings.Contains(p, "\\") {
			return fmt.Errorf("invalid file pattern %q", p)
		}
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("invalid file pattern %q: %w", p, err)
		}
	}
	return nil
}

// Compute compares the files selected by patterns in the source environment
// directory with the same files in the target environment directory.
// Files that exist only in the target are left alone.
func Compute(srcDir, dstDir string, patterns []string) (Plan, error) {
	if err := ValidatePatterns(patterns); err != nil {
		return Plan{}, err
	}
	info, err := os.Stat(srcDir)
	if err != nil {
		return Plan{}, fmt.Errorf("source environment: %w", err)
	}
	if !info.IsDir() {
		return Plan{}, fmt.Errorf("source environment %s is not a directory", srcDir)
	}

	var plan Plan
	err = filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !matchesAny(patterns, rel) {
			return nil
		}
		want, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		have, err := os.ReadFile(filepath.Join(dstDir, filepath.FromSlash(rel)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			plan.Changes = append(plan.Changes, Change{Path: rel, Content: want, Created: true})
		case err != nil:
			return err
		case !bytes.Equal(want, have):
			plan.Changes = append(plan.Changes, Change{Path: rel, Content: want})
		}
		return nil
	})
	if err != nil {
		return Plan{}, err
	}

	slices.SortFunc(plan.Changes, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	plan.ID = idOf(plan.Changes)
	return plan, nil
}

// Apply writes the plan into dstDir. When wantID is not empty and the plan
// computed now has another ID, nothing is written and ErrStale is returned.
func Apply(srcDir, dstDir string, patterns []string, wantID string) (Plan, error) {
	plan, err := Compute(srcDir, dstDir, patterns)
	if err != nil {
		return Plan{}, err
	}
	if wantID != "" && plan.ID != wantID {
		return plan, ErrStale
	}
	for _, c := range plan.Changes {
		target := filepath.Join(dstDir, filepath.FromSlash(c.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return Plan{}, err
		}
		if err := os.WriteFile(target, c.Content, 0o644); err != nil {
			return Plan{}, err
		}
	}
	return plan, nil
}

func matchesAny(patterns []string, rel string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, rel); ok {
			return true
		}
	}
	return false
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

// ComputeFile compares the file of the source stage with the file of the target stage, as the File layout does: the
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
