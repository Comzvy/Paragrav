package webpatch

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

type patternPart struct {
	literal   string
	backrefID int // > 0 when this part represents \N
}

type backrefCheck struct {
	origGroup int
	re2Group  int
}

// BackrefRegexp extends Go's RE2 regexp with support for numbered capture
// backreferences (\1..\99) and optional trailing positive lookahead (?=...).
type BackrefRegexp struct {
	raw           string
	dotAll        bool
	parts         []patternPart
	numOrigGroups int
	origToRE2     []int // 1-indexed: origGroup -> relaxed RE2 capture index
	checks        []backrefCheck
	relaxedRe     *regexp.Regexp
	lookaheadRe   *regexp.Regexp
}

// MustCompileBackref compiles a regex pattern with optional backreferences and
// trailing positive lookahead, panicking on invalid syntax.
func MustCompileBackref(pattern string, dotAll bool) *BackrefRegexp {
	re, err := CompileBackref(pattern, dotAll)
	if err != nil {
		panic(fmt.Sprintf("webpatch.MustCompileBackref(%q): %v", pattern, err))
	}
	return re
}

// CompileBackref compiles a regex pattern supporting \1..\99 backreferences and
// a trailing top-level (?=...) positive lookahead on top of Go stdlib regexp (RE2).
func CompileBackref(pattern string, dotAll bool) (*BackrefRegexp, error) {
	body, lookahead := splitTrailingLookahead(pattern)

	flagPrefix := ""
	if dotAll {
		flagPrefix = "(?s)"
	}

	var lookaheadRe *regexp.Regexp
	if lookahead != "" {
		var err error
		lookaheadRe, err = regexp.Compile(flagPrefix + `\A(?:` + lookahead + `)`)
		if err != nil {
			return nil, fmt.Errorf("compile trailing lookahead: %w", err)
		}
	}

	type stackEntry struct {
		origID   int
		startPos int
	}

	var (
		parts         []patternPart
		chunk         strings.Builder
		relaxed       strings.Builder
		stack         []stackEntry
		groupExprs    = make(map[int]string)
		origToRE2     = []int{0}
		checks        []backrefCheck
		origGroups    = 0
		re2Groups     = 0
		inCharClass   = false
		charClassHead = false
	)

	flushChunk := func() {
		if chunk.Len() > 0 {
			parts = append(parts, patternPart{literal: chunk.String()})
			chunk.Reset()
		}
	}

	for i := 0; i < len(body); i++ {
		ch := body[i]
		if inCharClass {
			chunk.WriteByte(ch)
			relaxed.WriteByte(ch)
			if ch == '\\' && i+1 < len(body) {
				i++
				chunk.WriteByte(body[i])
				relaxed.WriteByte(body[i])
				charClassHead = false
				continue
			}
			if ch == '^' && charClassHead {
				continue
			}
			if ch == ']' && !charClassHead {
				inCharClass = false
			}
			charClassHead = false
			continue
		}

		if ch == '[' {
			inCharClass = true
			charClassHead = true
			chunk.WriteByte(ch)
			relaxed.WriteByte(ch)
			continue
		}

		if ch == '\\' && i+1 < len(body) {
			next := body[i+1]
			if next >= '1' && next <= '9' {
				refNum := int(next - '0')
				step := 1
				if i+2 < len(body) && body[i+2] >= '0' && body[i+2] <= '9' {
					twoDigit := refNum*10 + int(body[i+2]-'0')
					if twoDigit <= origGroups {
						refNum = twoDigit
						step = 2
					}
				}
				if refNum > origGroups {
					return nil, fmt.Errorf("backreference \\%d references undefined group (only %d opened)", refNum, origGroups)
				}
				flushChunk()
				parts = append(parts, patternPart{backrefID: refNum})

				subExpr := groupExprs[refNum]
				if subExpr == "" {
					subExpr = `[A-Za-z0-9_$]+`
				}
				re2Groups++
				relaxed.WriteByte('(')
				relaxed.WriteString(subExpr)
				relaxed.WriteByte(')')
				checks = append(checks, backrefCheck{origGroup: refNum, re2Group: re2Groups})
				i += step
				continue
			}
			chunk.WriteByte(ch)
			chunk.WriteByte(next)
			relaxed.WriteByte(ch)
			relaxed.WriteByte(next)
			i++
			continue
		}

		if ch == '(' {
			if i+1 < len(body) && body[i+1] == '?' {
				// Named capturing group (?P<name>...) counts as a real capturing group in RE2.
				if strings.HasPrefix(body[i:], "(?P<") {
					origGroups++
					re2Groups++
					origToRE2 = append(origToRE2, re2Groups)
					bodyStart := i
					if gt := strings.IndexByte(body[i+4:], '>'); gt >= 0 {
						bodyStart = i + 4 + gt
					}
					stack = append(stack, stackEntry{origID: origGroups, startPos: bodyStart})
				} else {
					stack = append(stack, stackEntry{origID: 0, startPos: i})
				}
			} else {
				origGroups++
				re2Groups++
				origToRE2 = append(origToRE2, re2Groups)
				stack = append(stack, stackEntry{origID: origGroups, startPos: i})
			}
			chunk.WriteByte(ch)
			relaxed.WriteByte(ch)
			continue
		}

		if ch == ')' {
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if top.origID > 0 {
					groupExprs[top.origID] = stripCapturingGroups(body[top.startPos+1 : i])
				}
			}
			chunk.WriteByte(ch)
			relaxed.WriteByte(ch)
			continue
		}

		chunk.WriteByte(ch)
		relaxed.WriteByte(ch)
	}
	flushChunk()

	relaxedRe, err := regexp.Compile(flagPrefix + relaxed.String())
	if err != nil {
		return nil, fmt.Errorf("compile relaxed regex: %w", err)
	}

	return &BackrefRegexp{
		raw:           pattern,
		dotAll:        dotAll,
		parts:         parts,
		numOrigGroups: origGroups,
		origToRE2:     origToRE2,
		checks:        checks,
		relaxedRe:     relaxedRe,
		lookaheadRe:   lookaheadRe,
	}, nil
}

// splitTrailingLookahead peels a top-level (?=...) suffix off pattern if present.
func splitTrailingLookahead(pattern string) (string, string) {
	depth := 0
	inCharClass := false
	charClassHead := false
	laStart := -1
	laDepth := -1

	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		if inCharClass {
			if ch == '\\' && i+1 < len(pattern) {
				i++
				charClassHead = false
				continue
			}
			if ch == '^' && charClassHead {
				continue
			}
			if ch == ']' && !charClassHead {
				inCharClass = false
			}
			charClassHead = false
			continue
		}
		if ch == '\\' && i+1 < len(pattern) {
			i++
			continue
		}
		if ch == '[' {
			inCharClass = true
			charClassHead = true
			continue
		}
		if ch == '(' {
			if depth == 0 && i+2 < len(pattern) && pattern[i+1] == '?' && pattern[i+2] == '=' {
				laStart = i
				laDepth = depth
			}
			depth++
			continue
		}
		if ch == ')' {
			depth--
			if laStart >= 0 && depth == laDepth {
				if i == len(pattern)-1 {
					return pattern[:laStart], pattern[laStart+3 : i]
				}
				laStart = -1
				laDepth = -1
			}
		}
	}
	return pattern, ""
}

// stripCapturingGroups converts capturing '(' into non-capturing '(?:' so a group
// sub-expression can be reused inside a synthetic backreference capture slot.
func stripCapturingGroups(expr string) string {
	var b strings.Builder
	b.Grow(len(expr))
	inCharClass := false
	charClassHead := false
	for i := 0; i < len(expr); i++ {
		ch := expr[i]
		if inCharClass {
			b.WriteByte(ch)
			if ch == '\\' && i+1 < len(expr) {
				i++
				b.WriteByte(expr[i])
				charClassHead = false
				continue
			}
			if ch == '^' && charClassHead {
				continue
			}
			if ch == ']' && !charClassHead {
				inCharClass = false
			}
			charClassHead = false
			continue
		}
		if ch == '\\' && i+1 < len(expr) {
			b.WriteByte(ch)
			b.WriteByte(expr[i+1])
			i++
			continue
		}
		if ch == '[' {
			inCharClass = true
			charClassHead = true
			b.WriteByte(ch)
			continue
		}
		if ch == '(' {
			if i+1 < len(expr) && expr[i+1] == '?' {
				if strings.HasPrefix(expr[i:], "(?P<") {
					if gt := strings.IndexByte(expr[i+4:], '>'); gt >= 0 {
						b.WriteString("(?:")
						i = i + 4 + gt
						continue
					}
				}
				b.WriteByte(ch)
			} else {
				b.WriteString("(?:")
			}
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

// FindStringSubmatchIndex behaves like (*regexp.Regexp).FindStringSubmatchIndex,
// enforcing all backreference equalities and any trailing positive lookahead.
func (br *BackrefRegexp) FindStringSubmatchIndex(s string) []int {
	if len(br.checks) == 0 && br.lookaheadRe == nil {
		return br.relaxedRe.FindStringSubmatchIndex(s)
	}

	flagPrefix := ""
	if br.dotAll {
		flagPrefix = "(?s)"
	}

	for offset := 0; offset <= len(s); {
		relLoc := br.relaxedRe.FindStringSubmatchIndex(s[offset:])
		if relLoc == nil {
			return nil
		}
		loc := make([]int, len(relLoc))
		for i, v := range relLoc {
			if v >= 0 {
				loc[i] = v + offset
			} else {
				loc[i] = -1
			}
		}

		if br.checksMatch(s, loc) && br.lookaheadMatches(s, loc[1]) {
			return br.projectOrigIndices(loc)
		}

		// If a lazy/greedy quantifier inside the match caused a backref mismatch at the
		// true start position, re-match anchored at loc[0] with concrete captured literals.
		if len(br.checks) > 0 {
			if exactLoc := br.tryAnchoredExact(s, loc[0], loc, flagPrefix); exactLoc != nil {
				return exactLoc
			}
		}

		if loc[0] >= len(s) {
			break
		}
		_, runeSize := utf8.DecodeRuneInString(s[loc[0]:])
		if runeSize <= 0 {
			runeSize = 1
		}
		offset = loc[0] + runeSize
	}
	return nil
}

// FindStringSubmatch returns the matched string and original capture groups, or nil.
func (br *BackrefRegexp) FindStringSubmatch(s string) []string {
	idx := br.FindStringSubmatchIndex(s)
	if idx == nil {
		return nil
	}
	out := make([]string, len(idx)/2)
	for i := 0; i < len(out); i++ {
		st, en := idx[2*i], idx[2*i+1]
		if st >= 0 && en >= st && en <= len(s) {
			out[i] = s[st:en]
		}
	}
	return out
}

func (br *BackrefRegexp) checksMatch(s string, loc []int) bool {
	for _, chk := range br.checks {
		if chk.origGroup < 0 || chk.origGroup >= len(br.origToRE2) {
			return false
		}
		origIdx := br.origToRE2[chk.origGroup]
		if 2*origIdx+1 >= len(loc) || 2*chk.re2Group+1 >= len(loc) {
			return false
		}
		os, oe := loc[2*origIdx], loc[2*origIdx+1]
		rs, re := loc[2*chk.re2Group], loc[2*chk.re2Group+1]
		if os < 0 || rs < 0 || oe > len(s) || re > len(s) {
			return false
		}
		if s[os:oe] != s[rs:re] {
			return false
		}
	}
	return true
}

func (br *BackrefRegexp) lookaheadMatches(s string, endPos int) bool {
	if br.lookaheadRe == nil {
		return true
	}
	if endPos < 0 || endPos > len(s) {
		return false
	}
	return br.lookaheadRe.FindStringIndex(s[endPos:]) != nil
}

func (br *BackrefRegexp) projectOrigIndices(loc []int) []int {
	out := make([]int, 2*(br.numOrigGroups+1))
	out[0] = loc[0]
	out[1] = loc[1]
	for g := 1; g <= br.numOrigGroups; g++ {
		idx := br.origToRE2[g]
		if 2*idx+1 < len(loc) {
			out[2*g] = loc[2*idx]
			out[2*g+1] = loc[2*idx+1]
		} else {
			out[2*g] = -1
			out[2*g+1] = -1
		}
	}
	return out
}

func (br *BackrefRegexp) tryAnchoredExact(s string, start int, seedLoc []int, flagPrefix string) []int {
	caps := make(map[int]string, br.numOrigGroups)
	for g := 1; g <= br.numOrigGroups; g++ {
		idx := br.origToRE2[g]
		if 2*idx+1 >= len(seedLoc) {
			continue
		}
		st, en := seedLoc[2*idx], seedLoc[2*idx+1]
		if st >= 0 && en >= st && en <= len(s) {
			caps[g] = s[st:en]
		}
	}

	for round := 0; round < 4; round++ {
		var pb strings.Builder
		pb.WriteString(flagPrefix)
		pb.WriteString(`\A(?:`)
		missing := false
		for _, part := range br.parts {
			if part.backrefID > 0 {
				val, ok := caps[part.backrefID]
				if !ok {
					missing = true
					break
				}
				pb.WriteString(regexp.QuoteMeta(val))
			} else {
				pb.WriteString(part.literal)
			}
		}
		pb.WriteByte(')')
		if missing {
			return nil
		}
		exactRe, err := regexp.Compile(pb.String())
		if err != nil {
			return nil
		}
		rel := exactRe.FindStringSubmatchIndex(s[start:])
		if rel == nil {
			return nil
		}
		eloc := make([]int, len(rel))
		for i, v := range rel {
			if v >= 0 {
				eloc[i] = v + start
			} else {
				eloc[i] = -1
			}
		}

		// Verify fixed point: every backreferenced group captured the exact literal substituted.
		stable := true
		for _, part := range br.parts {
			if part.backrefID > 0 {
				g := part.backrefID
				if 2*g+1 >= len(eloc) {
					return nil
				}
				st, en := eloc[2*g], eloc[2*g+1]
				if st < 0 || en > len(s) || s[st:en] != caps[g] {
					if st >= 0 && en <= len(s) {
						caps[g] = s[st:en]
					}
					stable = false
				}
			}
		}
		if stable {
			if br.lookaheadMatches(s, eloc[1]) {
				return eloc
			}
			return nil
		}
	}
	return nil
}
