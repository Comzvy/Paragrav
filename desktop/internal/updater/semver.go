package updater

import (
	"strconv"
	"strings"
)

// Semver represents a parsed Semantic Version 2.0.0 release tag.
type Semver struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease []string
}

// NormalizeVersion trims whitespace and removes a leading 'v' or 'V' prefix.
func NormalizeVersion(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && (s[0] == 'v' || s[0] == 'V') && s[1] >= '0' && s[1] <= '9' {
		return s[1:]
	}
	return s
}

// ParseSemver parses strings like "v1.0.0", "1.2.3-beta.1", or "2.0.0+build.5"
// strictly enforcing SemVer 2.0.0 identifier characters ([0-9A-Za-z-]+) so
// path traversal sequences (e.g. "../", "/", "\") are always rejected.
func ParseSemver(raw string) (Semver, bool) {
	s := NormalizeVersion(raw)
	if s == "" {
		return Semver{}, false
	}
	// Validate and strip build metadata (+...) which does not affect precedence per SemVer 2.0.0.
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		buildPart := s[plus+1:]
		if !isValidSemverDotSeparatedIdentifiers(buildPart) {
			return Semver{}, false
		}
		s = s[:plus]
	}
	var pre []string
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		prePart := s[dash+1:]
		if !isValidSemverDotSeparatedIdentifiers(prePart) {
			return Semver{}, false
		}
		pre = strings.Split(prePart, ".")
		s = s[:dash]
	}

	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return Semver{}, false
	}
	major, err := parseNonNegInt(parts[0])
	if err != nil {
		return Semver{}, false
	}
	minor, err := parseNonNegInt(parts[1])
	if err != nil {
		return Semver{}, false
	}
	patch := 0
	if len(parts) == 3 {
		patch, err = parseNonNegInt(parts[2])
		if err != nil {
			return Semver{}, false
		}
	}
	return Semver{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		Prerelease: pre,
	}, true
}

func isValidSemverDotSeparatedIdentifiers(s string) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		for i := 0; i < len(id); i++ {
			c := id[i]
			if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-') {
				return false
			}
		}
	}
	return true
}

func parseNonNegInt(s string) (int, error) {
	if s == "" {
		return 0, strconv.ErrSyntax
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, strconv.ErrSyntax
		}
	}
	return strconv.Atoi(s)
}

// CompareSemver compares two semantic versions per SemVer 2.0.0 rules.
// Returns -1 if a < b, 0 if a == b, +1 if a > b, and ok=false if either version is invalid.
func CompareSemver(a, b string) (int, bool) {
	va, okA := ParseSemver(a)
	vb, okB := ParseSemver(b)
	if !okA || !okB {
		return 0, false
	}
	if va.Major != vb.Major {
		return cmpInt(va.Major, vb.Major), true
	}
	if va.Minor != vb.Minor {
		return cmpInt(va.Minor, vb.Minor), true
	}
	if va.Patch != vb.Patch {
		return cmpInt(va.Patch, vb.Patch), true
	}
	// Release without prerelease has higher precedence than a prerelease.
	if len(va.Prerelease) == 0 && len(vb.Prerelease) == 0 {
		return 0, true
	}
	if len(va.Prerelease) == 0 {
		return 1, true
	}
	if len(vb.Prerelease) == 0 {
		return -1, true
	}
	minLen := len(va.Prerelease)
	if len(vb.Prerelease) < minLen {
		minLen = len(vb.Prerelease)
	}
	for i := 0; i < minLen; i++ {
		ia := va.Prerelease[i]
		ib := vb.Prerelease[i]
		if ia == ib {
			continue
		}
		na, errA := parseNonNegInt(ia)
		nb, errB := parseNonNegInt(ib)
		switch {
		case errA == nil && errB == nil:
			return cmpInt(na, nb), true
		case errA == nil && errB != nil:
			// Numeric identifiers always have lower precedence than non-numeric.
			return -1, true
		case errA != nil && errB == nil:
			return 1, true
		default:
			if ia < ib {
				return -1, true
			}
			return 1, true
		}
	}
	return cmpInt(len(va.Prerelease), len(vb.Prerelease)), true
}

// IsNewerVersion returns true strictly when candidate is a valid semver higher than current.
func IsNewerVersion(candidate, current string) bool {
	cmp, ok := CompareSemver(candidate, current)
	return ok && cmp > 0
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
