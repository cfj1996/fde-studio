package pack

import (
	"fmt"
	"strconv"
	"strings"
)

// Semver represents a parsed Semantic Version 2.0.0 tuple.
type Semver struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
	Build      string
}

// String formats the Semver back into canonical MAJOR.MINOR.PATCH[-prerelease][+build].
func (s Semver) String() string {
	base := fmt.Sprintf("%d.%d.%d", s.Major, s.Minor, s.Patch)
	if s.Prerelease != "" {
		base += "-" + s.Prerelease
	}
	if s.Build != "" {
		base += "+" + s.Build
	}
	return base
}

// Compare compares s against other following SemVer 2.0.0 precedence rules.
// Returns -1 if s < other, 0 if equal (ignoring build metadata), and +1 if s > other.
func (s Semver) Compare(other Semver) int {
	if s.Major != other.Major {
		return cmpInt(s.Major, other.Major)
	}
	if s.Minor != other.Minor {
		return cmpInt(s.Minor, other.Minor)
	}
	if s.Patch != other.Patch {
		return cmpInt(s.Patch, other.Patch)
	}
	if s.Prerelease == other.Prerelease {
		return 0
	}
	// A normal release has higher precedence than a pre-release version.
	if s.Prerelease == "" {
		return 1
	}
	if other.Prerelease == "" {
		return -1
	}
	return comparePrerelease(s.Prerelease, other.Prerelease)
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func comparePrerelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := len(pa)
	if len(pb) < n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		if pa[i] == pb[i] {
			continue
		}
		ai, aErr := strconv.Atoi(pa[i])
		bi, bErr := strconv.Atoi(pb[i])
		switch {
		case aErr == nil && bErr == nil:
			return cmpInt(ai, bi)
		case aErr == nil:
			return -1 // numeric identifiers always have lower precedence than non-numeric
		case bErr == nil:
			return 1
		default:
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return cmpInt(len(pa), len(pb))
}

// ParseSemver parses a strict Semantic Version string (MAJOR.MINOR.PATCH[-prerelease][+build]).
func ParseSemver(raw string) (Semver, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return Semver{}, fmt.Errorf("pack: empty semver")
	}

	var build string
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		build = v[idx+1:]
		if build == "" {
			return Semver{}, fmt.Errorf("pack: invalid semver %q: empty build metadata", raw)
		}
		v = v[:idx]
	}

	var pre string
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		pre = v[idx+1:]
		if pre == "" {
			return Semver{}, fmt.Errorf("pack: invalid semver %q: empty prerelease", raw)
		}
		v = v[:idx]
	}

	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return Semver{}, fmt.Errorf("pack: invalid semver %q: expected MAJOR.MINOR.PATCH", raw)
	}

	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" {
			return Semver{}, fmt.Errorf("pack: invalid semver %q: empty numeric segment", raw)
		}
		if len(part) > 1 && part[0] == '0' {
			return Semver{}, fmt.Errorf("pack: invalid semver %q: leading zero in %q", raw, part)
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return Semver{}, fmt.Errorf("pack: invalid semver %q: non-numeric segment %q", raw, part)
		}
		nums[i] = n
	}

	if pre != "" {
		for _, ident := range strings.Split(pre, ".") {
			if ident == "" {
				return Semver{}, fmt.Errorf("pack: invalid semver %q: empty prerelease identifier", raw)
			}
		}
	}

	return Semver{
		Major:      nums[0],
		Minor:      nums[1],
		Patch:      nums[2],
		Prerelease: pre,
		Build:      build,
	}, nil
}

// IsFormalSemver reports whether v is a valid non-draft formal semver suitable for Hub installation.
func IsFormalSemver(v string) bool {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" || trimmed == DraftVersionSentinel {
		return false
	}
	sv, err := ParseSemver(trimmed)
	if err != nil {
		return false
	}
	return sv.Prerelease == ""
}

// MatchSemverRange evaluates whether version satisfies constraint.
// Supported constraints: exact ("1.2.3" / "=1.2.3"), caret ("^1.2.0"), tilde ("~1.2.0"),
// comparators (">=", "<=", ">", "<"), wildcard ("*"), and space/comma-separated AND clauses.
func MatchSemverRange(version, constraint string) (bool, error) {
	v, err := ParseSemver(version)
	if err != nil {
		return false, err
	}

	c := strings.TrimSpace(constraint)
	if c == "" {
		return false, fmt.Errorf("pack: empty semver constraint")
	}
	if c == "*" {
		return v.Prerelease == "", nil
	}

	// Support comma or whitespace separated AND clauses (e.g. ">=1.2.0 <2.0.0").
	normalized := strings.ReplaceAll(c, ",", " ")
	clauses := strings.Fields(normalized)
	if len(clauses) == 0 {
		return false, fmt.Errorf("pack: empty semver constraint")
	}

	for _, clause := range clauses {
		ok, err := matchSingleClause(v, clause)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func matchSingleClause(v Semver, clause string) (bool, error) {
	switch {
	case clause == "*":
		return v.Prerelease == "", nil

	case strings.HasPrefix(clause, "^"):
		base, err := ParseSemver(strings.TrimPrefix(clause, "^"))
		if err != nil {
			return false, fmt.Errorf("pack: invalid caret constraint %q: %w", clause, err)
		}
		if !prereleaseAllowed(v, base) {
			return false, nil
		}
		var upper Semver
		switch {
		case base.Major > 0:
			upper = Semver{Major: base.Major + 1}
		case base.Minor > 0:
			upper = Semver{Major: 0, Minor: base.Minor + 1}
		default:
			upper = Semver{Major: 0, Minor: 0, Patch: base.Patch + 1}
		}
		return v.Compare(base) >= 0 && v.Compare(upper) < 0, nil

	case strings.HasPrefix(clause, "~"):
		base, err := ParseSemver(strings.TrimPrefix(clause, "~"))
		if err != nil {
			return false, fmt.Errorf("pack: invalid tilde constraint %q: %w", clause, err)
		}
		if !prereleaseAllowed(v, base) {
			return false, nil
		}
		upper := Semver{Major: base.Major, Minor: base.Minor + 1}
		return v.Compare(base) >= 0 && v.Compare(upper) < 0, nil

	case strings.HasPrefix(clause, ">="):
		base, err := ParseSemver(strings.TrimPrefix(clause, ">="))
		if err != nil {
			return false, fmt.Errorf("pack: invalid constraint %q: %w", clause, err)
		}
		if !prereleaseAllowed(v, base) {
			return false, nil
		}
		return v.Compare(base) >= 0, nil

	case strings.HasPrefix(clause, "<="):
		base, err := ParseSemver(strings.TrimPrefix(clause, "<="))
		if err != nil {
			return false, fmt.Errorf("pack: invalid constraint %q: %w", clause, err)
		}
		if !prereleaseAllowed(v, base) {
			return false, nil
		}
		return v.Compare(base) <= 0, nil

	case strings.HasPrefix(clause, ">"):
		base, err := ParseSemver(strings.TrimPrefix(clause, ">"))
		if err != nil {
			return false, fmt.Errorf("pack: invalid constraint %q: %w", clause, err)
		}
		if !prereleaseAllowed(v, base) {
			return false, nil
		}
		return v.Compare(base) > 0, nil

	case strings.HasPrefix(clause, "<"):
		base, err := ParseSemver(strings.TrimPrefix(clause, "<"))
		if err != nil {
			return false, fmt.Errorf("pack: invalid constraint %q: %w", clause, err)
		}
		if !prereleaseAllowed(v, base) {
			return false, nil
		}
		return v.Compare(base) < 0, nil

	default:
		trimmed := strings.TrimPrefix(clause, "=")
		base, err := ParseSemver(trimmed)
		if err != nil {
			return false, fmt.Errorf("pack: invalid exact constraint %q: %w", clause, err)
		}
		return v.Compare(base) == 0, nil
	}
}

func prereleaseAllowed(v, base Semver) bool {
	if v.Prerelease == "" {
		return true
	}
	return base.Prerelease != "" && v.Major == base.Major && v.Minor == base.Minor && v.Patch == base.Patch
}

// SelectLatestMatchingVersion returns the highest semver string from versions matching constraint.
func SelectLatestMatchingVersion(versions []string, constraint string) (string, error) {
	if len(versions) == 0 {
		return "", fmt.Errorf("pack: no versions available matching %q", constraint)
	}
	// Validate constraint syntax upfront even if candidate versions are malformed.
	if _, err := MatchSemverRange("1.0.0", constraint); err != nil {
		return "", err
	}

	var (
		bestStr string
		bestSem Semver
		found   bool
	)
	for _, ver := range versions {
		sv, err := ParseSemver(ver)
		if err != nil {
			continue
		}
		ok, err := MatchSemverRange(ver, constraint)
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		if !found || sv.Compare(bestSem) > 0 {
			bestStr = ver
			bestSem = sv
			found = true
		}
	}
	if !found {
		return "", fmt.Errorf("pack: no version satisfies constraint %q", constraint)
	}
	return bestStr, nil
}
