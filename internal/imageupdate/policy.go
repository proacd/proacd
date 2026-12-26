package imageupdate

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"

	"github.com/Masterminds/semver/v3"
)

// Policy accepts tags and orders them. Exactly one of its fields is set.
type Policy struct {
	Semver  string
	Pattern string
}

// version tells a tag that names a version from a number that only looks like one: a CI pipeline
// id such as 34042994 would otherwise be the version 34042994.0.0, newer than any release.
var version = regexp.MustCompile(`^v?\d+\.\d+`)

func parseVersion(tag string) (*semver.Version, bool) {
	if !version.MatchString(tag) {
		return nil, false
	}
	v, err := semver.NewVersion(tag)
	return v, err == nil
}

// Selector is a checked Policy.
type Selector struct {
	constraint *semver.Constraints
	pattern    *regexp.Regexp
}

// NewSelector checks a policy.
func NewSelector(p Policy) (*Selector, error) {
	switch {
	case (p.Semver == "") == (p.Pattern == ""):
		return nil, errors.New("set either semver or pattern")
	case p.Semver != "":
		c, err := semver.NewConstraint(p.Semver)
		if err != nil {
			return nil, fmt.Errorf("the semver range %q is not valid: %w", p.Semver, err)
		}
		return &Selector{constraint: c}, nil
	}
	re, err := regexp.Compile(p.Pattern)
	if err != nil {
		return nil, fmt.Errorf("the pattern %q is not valid: %w", p.Pattern, err)
	}
	if re.NumSubexp() != 1 {
		return nil, fmt.Errorf("the pattern %q needs exactly one group, which captures a number", p.Pattern)
	}
	return &Selector{pattern: re}, nil
}

// rank is what a tag is compared by. ok is false for a tag the policy does not accept.
func (s *Selector) rank(tag string) (v *semver.Version, n *big.Int, ok bool) {
	if tag == "latest" {
		return nil, nil, false
	}
	if s.constraint != nil {
		v, ok := parseVersion(tag)
		return v, nil, ok && s.constraint.Check(v)
	}
	m := s.pattern.FindStringSubmatch(tag)
	if m == nil {
		return nil, nil, false
	}
	n, ok = new(big.Int).SetString(m[1], 10)
	return nil, n, ok
}

// Newest is the best tag the policy accepts.
func (s *Selector) Newest(tags []string) (string, bool) {
	best := ""
	for _, tag := range tags {
		if _, _, ok := s.rank(tag); ok && (best == "" || s.Newer(tag, best)) {
			best = tag
		}
	}
	return best, best != ""
}

// Newer says whether candidate, an accepted tag, may replace current. A current tag that cannot be compared, such
// as latest or one of another scheme, is always replaced. A version is never lowered.
func (s *Selector) Newer(candidate, current string) bool {
	if candidate == current {
		return false
	}
	cv, cn, ok := s.rank(candidate)
	if !ok {
		return false
	}
	if s.constraint != nil {
		old, ok := parseVersion(current)
		if !ok {
			return true
		}
		if cv.Equal(old) {
			// 1.5 and 1.5.0 are one version: keep the longest, which is the more exact tag.
			return len(candidate) > len(current)
		}
		return cv.GreaterThan(old)
	}
	_, on, ok := s.rank(current)
	return !ok || cn.Cmp(on) > 0
}
