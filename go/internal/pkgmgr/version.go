package pkgmgr

import (
	"math/big"
	"regexp"
	"strings"
)

var validPkgNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._-]*$`)

// ValidPackageName checks Debian/AGY package name syntax (blocks path traversal).
func ValidPackageName(name string) bool {
	return validPkgNameRe.MatchString(name)
}

func debCharOrder(c byte, present bool) int {
	if !present {
		return 0
	}
	if c == '~' {
		return -1
	}
	if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
		return int(c)
	}
	return int(c) + 256
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func verrevcmp(s, t string) int {
	i, j := 0, 0
	la, lb := len(s), len(t)
	for i < la || j < lb {
		// Non-digit run
		for (i < la && !isASCIIDigit(s[i])) || (j < lb && !isASCIIDigit(t[j])) {
			var ca, cb byte
			var hasA, hasB bool
			if i < la && !isASCIIDigit(s[i]) {
				ca = s[i]
				hasA = true
			}
			if j < lb && !isASCIIDigit(t[j]) {
				cb = t[j]
				hasB = true
			}
			if !hasA && !hasB {
				break
			}
			oa := debCharOrder(ca, hasA)
			ob := debCharOrder(cb, hasB)
			if oa != ob {
				if oa < ob {
					return -1
				}
				return 1
			}
			if hasA {
				i++
			}
			if hasB {
				j++
			}
		}

		// Skip leading zeros in digit runs
		for i < la && s[i] == '0' {
			i++
		}
		for j < lb && t[j] == '0' {
			j++
		}

		// Digit run comparison
		startA := i
		for i < la && isASCIIDigit(s[i]) {
			i++
		}
		startB := j
		for j < lb && isASCIIDigit(t[j]) {
			j++
		}
		da := s[startA:i]
		db := t[startB:j]
		if len(da) != len(db) {
			if len(da) < len(db) {
				return -1
			}
			return 1
		}
		if da != db {
			if da < db {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseEpoch(raw string) *big.Int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return big.NewInt(0)
	}
	n := new(big.Int)
	if _, ok := n.SetString(trimmed, 10); !ok {
		return big.NewInt(0)
	}
	return n
}

// CompareVersion compares two Debian version strings using dpkg semantics.
// Returns -1 if a < b, 0 if a == b, 1 if a > b.
func CompareVersion(a, b string) int {
	eaStr, ebStr := "0", "0"
	x, y := a, b
	if idx := strings.IndexByte(x, ':'); idx >= 0 {
		eaStr = x[:idx]
		x = x[idx+1:]
	}
	if idx := strings.IndexByte(y, ':'); idx >= 0 {
		ebStr = y[:idx]
		y = y[idx+1:]
	}
	if cmp := parseEpoch(eaStr).Cmp(parseEpoch(ebStr)); cmp != 0 {
		if cmp < 0 {
			return -1
		}
		return 1
	}

	ua, ra := x, ""
	if idx := strings.LastIndexByte(x, '-'); idx >= 0 {
		ua = x[:idx]
		ra = x[idx+1:]
	}
	ub, rb := y, ""
	if idx := strings.LastIndexByte(y, '-'); idx >= 0 {
		ub = y[:idx]
		rb = y[idx+1:]
	}

	if r := verrevcmp(ua, ub); r != 0 {
		return r
	}
	return verrevcmp(ra, rb)
}

// VersionGE returns true if a >= b.
func VersionGE(a, b string) bool {
	return CompareVersion(a, b) != -1
}

// VersionGT returns true if a > b.
func VersionGT(a, b string) bool {
	return CompareVersion(a, b) == 1
}

// VersionSatisfies evaluates a Debian dependency version constraint (ver op want).
func VersionSatisfies(ver, op, want string) bool {
	c := CompareVersion(ver, want)
	switch op {
	case ">=":
		return c != -1
	case "<=":
		return c != 1
	case "=", "==":
		return c == 0
	case ">>", ">":
		return c == 1
	case "<<", "<":
		return c == -1
	default:
		return true
	}
}
