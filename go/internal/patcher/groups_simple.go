package patcher

import (
	"bytes"
	"fmt"
)

// --- cli_gate ---

var (
	cliTail      = []byte{0xe1, 0x03, 0x40, 0xb2, 0x01, 0x20, 0x00, 0x39}
	cliRawPrefix = []byte{0x01, 0x20, 0x40, 0x39}
	cliRepl      = []byte{0x21, 0x00, 0x80, 0x52}
)

func applyCLIGate(data []byte, opts PatchOptions) PatchOutcome {
	var raw, pat []int
	pos := 0
	for {
		tailPos := findSubsliceIn(data, cliTail, pos, len(data))
		if tailPos < 0 {
			break
		}
		if tailPos >= 8 && data[tailPos-1] == 0x37 {
			start := tailPos - 8
			prefix := data[start : start+4]
			if bytes.Equal(prefix, cliRawPrefix) {
				raw = append(raw, start)
			} else if bytes.Equal(prefix, cliRepl) {
				pat = append(pat, start)
			}
		}
		pos = tailPos + len(cliTail)
	}
	return finishSimplePatch(data, "cli_gate", 2, raw, pat, cliRepl, opts)
}

// --- enterprise_auth ---

type authVariant struct {
	anchor     []byte
	rawLDRB    []byte
	tbzRegLow5 byte
	repl       []byte
}

var authVariants = []authVariant{
	{
		anchor:     []byte{0x64, 0x14, 0x06, 0xa9},
		rawLDRB:    []byte{0x64, 0x20, 0x40, 0x39},
		tbzRegLow5: 0x04,
		repl:       []byte{0x24, 0x00, 0x80, 0x52, 0x64, 0x20, 0x00, 0x39},
	},
	{
		anchor:     []byte{0x03, 0x10, 0x06, 0xa9},
		rawLDRB:    []byte{0x03, 0x20, 0x40, 0x39},
		tbzRegLow5: 0x03,
		repl:       []byte{0x23, 0x00, 0x80, 0x52, 0x03, 0x20, 0x00, 0x39},
	},
}

func scanAuthVariantMatches(data, anchor []byte, prefixMatch func([]byte) bool) []int {
	var cands []int
	pos := 0
	for {
		anchorPos := findSubsliceIn(data, anchor, pos, len(data))
		if anchorPos < 0 {
			break
		}
		for _, back := range []int{16, 12} {
			if anchorPos >= back {
				start := anchorPos - back
				if prefixMatch(data[start : start+8]) {
					cands = append(cands, start)
				}
			}
		}
		pos = anchorPos + len(anchor)
	}
	cands = sortUniqueInts(cands)
	var out []int
	nextAllowed := 0
	for _, start := range cands {
		if start < nextAllowed {
			continue
		}
		matchEnd := start + 16
		if start+20 <= len(data) && bytes.Equal(data[start+16:start+20], anchor) {
			matchEnd = start + 20
		}
		out = append(out, start)
		nextAllowed = matchEnd
	}
	return out
}

func applyEnterpriseAuth(data []byte, opts PatchOptions) PatchOutcome {
	type rawHit struct {
		off  int
		repl []byte
	}
	var raw []rawHit
	var pat []int
	seenRaw := make(map[int]struct{})
	seenPat := make(map[int]struct{})
	for _, v := range authVariants {
		vv := v
		for _, off := range scanAuthVariantMatches(data, vv.anchor, func(p []byte) bool {
			return bytes.Equal(p[:4], vv.rawLDRB) && (p[4]&0x1F) == vv.tbzRegLow5 && p[7] == 0x36
		}) {
			if _, ok := seenRaw[off]; !ok {
				seenRaw[off] = struct{}{}
				raw = append(raw, rawHit{off: off, repl: vv.repl})
			}
		}
		for _, off := range scanAuthVariantMatches(data, vv.anchor, func(p []byte) bool {
			return bytes.Equal(p, vv.repl)
		}) {
			if _, ok := seenPat[off]; !ok {
				seenPat[off] = struct{}{}
				pat = append(pat, off)
			}
		}
	}
	rawOffs := make([]int, len(raw))
	for i, h := range raw {
		rawOffs[i] = h.off
	}
	total := len(raw) + len(pat)
	info := map[string]any{
		"name":            "enterprise_auth_gate",
		"expected":        1,
		"raw_count":       len(raw),
		"patched_count":   len(pat),
		"raw_offsets":     HexOffsets(rawOffs),
		"patched_offsets": HexOffsets(pat),
	}
	if total == 0 {
		if opts.AllowMissing {
			info["status"] = "skipped_missing"
			return PatchOutcome{OK: true, Info: info}
		}
		info["status"] = "missing_signature"
		return PatchOutcome{OK: false, Info: info}
	}
	if total != 1 {
		info["status"] = fmt.Sprintf("unexpected_count_%d", total)
		return PatchOutcome{OK: false, Info: info}
	}
	if opts.Verify {
		ok := len(raw) == 0 && len(pat) == 1
		info["status"] = ternary(ok, "verified", "unverified")
		return PatchOutcome{OK: ok, Info: info}
	}
	if len(raw) == 0 {
		info["status"] = "already_patched"
		return PatchOutcome{OK: true, Info: info}
	}
	if !opts.DryRun {
		for _, h := range raw {
			copy(data[h.off:h.off+len(h.repl)], h.repl)
		}
		info["status"] = "patched"
	} else {
		info["status"] = "dry_run"
	}
	return PatchOutcome{OK: true, Info: info}
}

// --- sigill_handler ---

var (
	sigillTarget = []byte{
		0xe0, 0x07, 0x40, 0xf9, 0xe1, 0x0b, 0x40, 0xf9, 0xe2, 0x0f, 0x40, 0xf9, 0xe3, 0x13, 0x40, 0xf9,
		0xc8, 0x10, 0x80, 0xd2, 0x01, 0x00, 0x00, 0xd4, 0xe0, 0x2b, 0x00, 0xb9, 0xc0, 0x03, 0x5f, 0xd6,
	}
	sigillRepl = []byte{
		0xe0, 0x87, 0x40, 0xa9, 0xe2, 0x8f, 0x41, 0xa9, 0x1f, 0x10, 0x00, 0xf1, 0xc8, 0x10, 0x80, 0xd2,
		0x40, 0x00, 0x00, 0x54, 0x01, 0x00, 0x00, 0xd4, 0xff, 0x2b, 0x00, 0xb9, 0xc0, 0x03, 0x5f, 0xd6,
	}
)

func applySigillHandler(data []byte, opts PatchOptions) PatchOutcome {
	raw := findOffsets(data, sigillTarget)
	pat := findOffsets(data, sigillRepl)
	return finishSimplePatch(data, "sigill", 1, raw, pat, sigillRepl, opts)
}

// --- resolv_redirect ---

var (
	resolvTarget = []byte("/etc/resolv.conf")
	resolvRepl   = []byte("etc//resolv.conf")
)

func isResolvRejectByte(b byte) bool {
	return b == '/' || b == '.' || b == '\\'
}

func applyResolvRedirect(data []byte, opts PatchOptions) PatchOutcome {
	var clean, rejected []int
	pos := 0
	for {
		hit := findSubsliceIn(data, resolvTarget, pos, len(data))
		if hit < 0 {
			break
		}
		prevAdj := hit > 0 && isResolvRejectByte(data[hit-1])
		nextIdx := hit + len(resolvTarget)
		nextAdj := nextIdx < len(data) && isResolvRejectByte(data[nextIdx])
		if prevAdj || nextAdj {
			rejected = append(rejected, hit)
		} else {
			clean = append(clean, hit)
		}
		pos = hit + len(resolvTarget)
	}
	repl := findOffsets(data, resolvRepl)
	total := len(clean) + len(repl)
	info := map[string]any{
		"name":                "resolv_redirect",
		"expected":            1,
		"clean_count":         len(clean),
		"rejected_count":      len(rejected),
		"replacement_count":   len(repl),
		"clean_offsets":       HexOffsets(clean),
		"replacement_offsets": HexOffsets(repl),
	}
	return finalizeCleanReplPatch(data, info, 1, total, clean, repl, resolvRepl, opts)
}

// --- crash_suppressor ---

var (
	cpuTail = []byte{
		0xe9, 0x03, 0x28, 0x2a, 0x3f, 0x01, 0x0a, 0xea, 0xe1, 0x02, 0x00, 0x54, 0xe8, 0x03, 0x38, 0x36,
		0xe8, 0x04, 0x50, 0x36,
	}
	cpuEpilogue = []byte{0xf3, 0x0b, 0x40, 0xf9, 0xfd, 0x7b, 0xc2, 0xa8, 0xc0, 0x03, 0x5f, 0xd6}
	replCPU     = []byte{
		0x19, 0x00, 0x00, 0x14, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03, 0xd5,
		0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03, 0xd5,
	}
	atomicTailRaw = []byte{
		0x29, 0x00, 0x80, 0x52, 0x08, 0x01, 0xe9, 0xf8, 0x48, 0x00, 0x00, 0xb4, 0xc0, 0x03, 0x5f, 0xd6,
		0x1f, 0x20, 0x03, 0xd5,
	}
	atomicTailPatched = []byte{
		0x09, 0x01, 0x40, 0xf9, 0x2a, 0x00, 0x80, 0x52, 0x49, 0x00, 0x00, 0xb4, 0xc0, 0x03, 0x5f, 0xd6,
		0x0a, 0x01, 0x00, 0xf9,
	}
	atomicTailRawV236 = []byte{
		0x29, 0x00, 0x80, 0x52, 0x08, 0x01, 0xe9, 0xf8, 0x48, 0x00, 0x00, 0xb4, 0xc0, 0x03, 0x5f, 0xd6,
	}
	atomicTailPatchedV236 = []byte{
		0x09, 0x01, 0x40, 0xf9, 0x08, 0x01, 0x00, 0xf9, 0x49, 0x00, 0x00, 0xb4, 0xc0, 0x03, 0x5f, 0xd6,
	}
)

type byteRange struct {
	start int
	end   int
}

func execRanges(data []byte) []byteRange {
	n := len(data)
	if n >= 64 && string(data[:4]) == elfMagicStr && data[4] == 2 && data[5] == 1 {
		ePhoff, ok1 := readU64LE(data, 32)
		ePhentsize, ok2 := readU16LE(data, 54)
		ePhnum, ok3 := readU16LE(data, 56)
		if ok1 && ok2 && ok3 && ePhentsize >= 56 && ePhoff+uint64(ePhnum)*uint64(ePhentsize) <= uint64(n) {
			var ranges []byteRange
			for i := 0; i < int(ePhnum); i++ {
				ph := int(ePhoff) + i*int(ePhentsize)
				pType, _ := readU32LE(data, ph)
				pFlags, _ := readU32LE(data, ph+4)
				pOffset, _ := readU64LE(data, ph+8)
				pFilesz, _ := readU64LE(data, ph+32)
				if pType == 1 && (pFlags&1) != 0 && pFilesz > 0 && pOffset < uint64(n) {
					end := pOffset + pFilesz
					if end > uint64(n) {
						end = uint64(n)
					}
					if int(pOffset) < int(end) {
						ranges = append(ranges, byteRange{start: int(pOffset), end: int(end)})
					}
				}
			}
			if len(ranges) > 0 {
				return ranges
			}
		}
	}
	return []byteRange{{start: 0, end: n}}
}

func findInRanges(data, pattern []byte, ranges []byteRange) []int {
	var out []int
	for _, r := range ranges {
		pos := r.start
		for pos < r.end {
			hit := findSubsliceIn(data, pattern, pos, r.end)
			if hit < 0 {
				break
			}
			if hit%4 == 0 {
				out = append(out, hit)
				pos = hit + 4
			} else {
				pos = (hit + 3) &^ 3
			}
		}
	}
	return out
}

func filterADRPAdd(data []byte, tailMatches []int) []int {
	var out []int
	for _, pos := range tailMatches {
		if pos < 8 {
			continue
		}
		start := pos - 8
		w0, _ := readU32LE(data, start)
		w1, _ := readU32LE(data, start+4)
		if (w0&0x9F00001F) == 0x90000008 && (w1&0xFF8003FF) == 0x91000108 {
			out = append(out, start)
		}
	}
	return out
}

func applyCrashSuppressor(data []byte, opts PatchOptions) PatchOutcome {
	ranges := execRanges(data)

	var rawCPU, replCPUOffs []int
	for _, pos := range findInRanges(data, cpuTail, ranges) {
		if pos < 12 {
			continue
		}
		start := pos - 12
		if start+0x70 > len(data) {
			continue
		}
		w0, _ := readU32LE(data, start)
		w1, _ := readU32LE(data, start+4)
		w2, _ := readU32LE(data, start+8)
		if (w0&0x9F00001F) == 0x90000013 && w1 == 0x5290600A && (w2&0xFFC003FF) == 0xF9400268 &&
			bytes.Equal(data[start+0x64:start+0x70], cpuEpilogue) {
			rawCPU = append(rawCPU, start)
		}
	}
	for _, pos := range findInRanges(data, replCPU, ranges) {
		if len(data) < 0x70 || (pos+0x70 <= len(data) && bytes.Equal(data[pos+0x64:pos+0x70], cpuEpilogue)) {
			replCPUOffs = append(replCPUOffs, pos)
		}
	}

	rawAtomic := filterADRPAdd(data, findInRanges(data, atomicTailRaw, ranges))
	replAtomic := filterADRPAdd(data, findInRanges(data, atomicTailPatched, ranges))
	atomicBytes := atomicTailPatched
	if len(rawAtomic) == 0 && len(replAtomic) == 0 {
		rawAtomic = filterADRPAdd(data, findInRanges(data, atomicTailRawV236, ranges))
		replAtomic = filterADRPAdd(data, findInRanges(data, atomicTailPatchedV236, ranges))
		atomicBytes = atomicTailPatchedV236
	}

	info := map[string]any{
		"name":           "failfast_cpu_and_atomic",
		"cpu_raw":        HexOffsets(rawCPU),
		"cpu_patched":    HexOffsets(replCPUOffs),
		"atomic_raw":     HexOffsets(rawAtomic),
		"atomic_patched": HexOffsets(replAtomic),
	}
	cpuTotal := len(rawCPU) + len(replCPUOffs)
	atomicTotal := len(rawAtomic) + len(replAtomic)
	if cpuTotal == 0 || atomicTotal == 0 {
		if opts.AllowMissing {
			info["status"] = "skipped_missing"
			return PatchOutcome{OK: true, Info: info}
		}
		info["status"] = "missing_signature"
		return PatchOutcome{OK: false, Info: info}
	}
	if cpuTotal != 1 || atomicTotal != 1 {
		info["status"] = fmt.Sprintf("unexpected_count_cpu_%d_atomic_%d", cpuTotal, atomicTotal)
		return PatchOutcome{OK: false, Info: info}
	}
	if opts.Verify {
		ok := len(rawCPU) == 0 && len(replCPUOffs) == 1 && len(rawAtomic) == 0 && len(replAtomic) == 1
		info["status"] = ternary(ok, "verified", "unverified")
		return PatchOutcome{OK: ok, Info: info}
	}
	if len(rawCPU) == 0 && len(rawAtomic) == 0 {
		info["status"] = "already_patched"
		return PatchOutcome{OK: true, Info: info}
	}
	if !opts.DryRun {
		for _, start := range rawCPU {
			copy(data[start:start+len(replCPU)], replCPU)
		}
		for _, start := range rawAtomic {
			copy(data[start+8:start+8+len(atomicBytes)], atomicBytes)
		}
		info["status"] = "patched"
	} else {
		info["status"] = "dry_run"
	}
	return PatchOutcome{OK: true, Info: info}
}

// --- pty_shell ---

var (
	ptyTarget = []byte("/bin/bash")
	ptyRepl   = []byte("/bin///sh")
)

func applyPTYShell(data []byte, opts PatchOptions) PatchOutcome {
	clean := findOffsets(data, ptyTarget)
	repl := findOffsets(data, ptyRepl)
	info := map[string]any{
		"name":                "pty_shell",
		"expected":            1,
		"clean_count":         len(clean),
		"replacement_count":   len(repl),
		"clean_offsets":       HexOffsets(clean),
		"replacement_offsets": HexOffsets(repl),
	}
	return finalizeCleanReplPatch(data, info, 1, len(clean)+len(repl), clean, repl, ptyRepl, opts)
}

// --- nosandbox ---

type nosandboxPattern struct {
	label string
	clean []byte
	repl  []byte
}

var nosandboxPatterns = []nosandboxPattern{
	{
		"exebox_newbox_v240",
		[]byte{0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x00, 0x00, 0x40, 0xf9, 0xe3, 0x03, 0x00, 0x94, 0xa0, 0x13, 0x00, 0xb5, 0xe0, 0x2f, 0x40, 0xf9},
		[]byte{0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x02, 0x00, 0x40, 0xf9, 0x41, 0x00, 0x00, 0x39, 0x23, 0x00, 0x00, 0x14, 0xe0, 0x2f, 0x40, 0xf9},
	},
	{
		"exebox_newbox_v238",
		[]byte{0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0xac, 0x03, 0x00, 0x94, 0xe0, 0x0e, 0x00, 0xb5, 0xe0, 0x2f, 0x40, 0xf9},
		[]byte{0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x02, 0x00, 0x40, 0xf9, 0x41, 0x00, 0x00, 0x39, 0x1c, 0x00, 0x00, 0x14},
	},
	{
		"exebox_newbox_v234",
		[]byte{0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x04, 0x04, 0x00, 0x94, 0xe0, 0x0e, 0x00, 0xb5, 0xe0, 0x2f, 0x40, 0xf9},
		[]byte{0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x02, 0x00, 0x40, 0xf9, 0x41, 0x00, 0x00, 0x39, 0x1c, 0x00, 0x00, 0x14},
	},
	{
		"exebox_newbox_v233",
		[]byte{0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x6c, 0x03, 0x00, 0x94, 0x80, 0x09, 0x00, 0xb5, 0xe0, 0x2f, 0x40, 0xf9},
		[]byte{0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x02, 0x00, 0x40, 0xf9, 0x41, 0x00, 0x00, 0x39, 0x11, 0x00, 0x00, 0x14},
	},
	{
		"is_sandbox_enabled_v234",
		[]byte{0x03, 0x48, 0x40, 0x39, 0x63, 0x00, 0x00, 0x36, 0x41, 0x00, 0x00, 0x37, 0xe2, 0x03, 0x1f, 0xaa, 0xe0, 0x03, 0x02, 0xaa, 0xc0, 0x03, 0x5f, 0xd6},
		[]byte{0x03, 0x48, 0x40, 0x39, 0x63, 0x00, 0x00, 0x36, 0x41, 0x00, 0x00, 0x37, 0xe2, 0x03, 0x1f, 0xaa, 0xe0, 0x03, 0x1f, 0xaa, 0xc0, 0x03, 0x5f, 0xd6},
	},
	{
		"is_sandbox_enabled_v233",
		[]byte{0x03, 0x48, 0x40, 0x39, 0x63, 0x00, 0x00, 0x36, 0x42, 0x00, 0x00, 0x37, 0xe1, 0x03, 0x1f, 0xaa, 0xe0, 0x03, 0x01, 0xaa, 0xfd, 0x83, 0x5f, 0xf8, 0xfe, 0x07, 0x44, 0xf8, 0xc0, 0x03, 0x5f, 0xd6},
		[]byte{0x03, 0x48, 0x40, 0x39, 0x63, 0x00, 0x00, 0x36, 0x42, 0x00, 0x00, 0x37, 0xe1, 0x03, 0x1f, 0xaa, 0xe0, 0x03, 0x1f, 0xaa, 0xfd, 0x83, 0x5f, 0xf8, 0xfe, 0x07, 0x44, 0xf8, 0xc0, 0x03, 0x5f, 0xd6},
	},
}

func applyNoSandbox(data []byte, opts PatchOptions) PatchOutcome {
	type cleanHit struct {
		pos  int
		repl []byte
	}
	var clean []cleanHit
	var repl []int
	seenClean := make(map[int]struct{})
	seenRepl := make(map[int]struct{})
	for _, p := range nosandboxPatterns {
		for _, pos := range findOffsets(data, p.clean) {
			if _, ok := seenClean[pos]; !ok {
				seenClean[pos] = struct{}{}
				clean = append(clean, cleanHit{pos: pos, repl: p.repl})
			}
		}
		for _, pos := range findOffsets(data, p.repl) {
			if _, ok := seenRepl[pos]; !ok {
				seenRepl[pos] = struct{}{}
				repl = append(repl, pos)
			}
		}
	}
	cleanOffs := make([]int, len(clean))
	for i, h := range clean {
		cleanOffs[i] = h.pos
	}
	total := len(clean) + len(repl)
	info := map[string]any{
		"name":                "nosandbox",
		"expected":            2,
		"clean_count":         len(clean),
		"replacement_count":   len(repl),
		"clean_offsets":       HexOffsets(cleanOffs),
		"replacement_offsets": HexOffsets(repl),
	}
	if total == 0 {
		if opts.AllowMissing {
			info["status"] = "skipped_missing"
			return PatchOutcome{OK: true, Info: info}
		}
		info["status"] = "missing_signature"
		return PatchOutcome{OK: false, Info: info}
	}
	if total != 2 {
		info["status"] = fmt.Sprintf("unexpected_count_%d", total)
		return PatchOutcome{OK: false, Info: info}
	}
	if opts.Verify {
		ok := len(clean) == 0 && len(repl) == 2
		info["status"] = ternary(ok, "verified", "unverified")
		return PatchOutcome{OK: ok, Info: info}
	}
	if len(clean) == 0 {
		info["status"] = "already_patched"
		return PatchOutcome{OK: true, Info: info}
	}
	if !opts.DryRun {
		for _, h := range clean {
			copy(data[h.pos:h.pos+len(h.repl)], h.repl)
		}
		info["status"] = "patched"
	} else {
		info["status"] = "dry_run"
	}
	return PatchOutcome{OK: true, Info: info}
}

// --- checkpoint_cap ---

var (
	checkpointCapClean = []byte{
		0x04, 0x00, 0x9d, 0xd2, 0x64, 0x00, 0xa0, 0xf2, 0x7f, 0x00, 0x04, 0x6b,
		0x04, 0x00, 0x9d, 0xd2, 0x64, 0x00, 0xa0, 0xf2, 0x63, 0x30, 0x84, 0x9a,
	}
	checkpointCapRepl = []byte{
		0x04, 0x00, 0x9d, 0xd2, 0x64, 0x00, 0xa0, 0xf2, 0x7f, 0x00, 0x04, 0x6b,
		0x04, 0x00, 0x9d, 0xd2, 0x64, 0x00, 0xa0, 0xf2, 0x1f, 0x20, 0x03, 0xd5,
	}
)

// applyCheckpointCap removes the 256K (0x3e800) MaxTokenLimit clamp inside
// utils.GetCheckpointConfig by replacing `csel x3, x3, x4, lo` with `nop`,
// letting large-context Pure BYOK profiles use their full maxTokens budget.
func applyCheckpointCap(data []byte, opts PatchOptions) PatchOutcome {
	raw := findOffsets(data, checkpointCapClean)
	pat := findOffsets(data, checkpointCapRepl)
	return finishSimplePatch(data, "checkpoint_cap", 1, raw, pat, checkpointCapRepl, opts)
}

// --- shared helpers ---

func finishSimplePatch(data []byte, name string, expected int, raw, pat []int, repl []byte, opts PatchOptions) PatchOutcome {
	total := len(raw) + len(pat)
	info := map[string]any{
		"name":            name,
		"expected":        expected,
		"raw_count":       len(raw),
		"patched_count":   len(pat),
		"raw_offsets":     HexOffsets(raw),
		"patched_offsets": HexOffsets(pat),
	}
	if total == 0 {
		if opts.AllowMissing {
			info["status"] = "skipped_missing"
			return PatchOutcome{OK: true, Info: info}
		}
		info["status"] = "missing_signature"
		return PatchOutcome{OK: false, Info: info}
	}
	if total != expected {
		info["status"] = fmt.Sprintf("unexpected_count_%d", total)
		return PatchOutcome{OK: false, Info: info}
	}
	if opts.Verify {
		ok := len(raw) == 0 && len(pat) == expected
		info["status"] = ternary(ok, "verified", "unverified")
		return PatchOutcome{OK: ok, Info: info}
	}
	if len(raw) == 0 {
		info["status"] = "already_patched"
		return PatchOutcome{OK: true, Info: info}
	}
	if !opts.DryRun {
		for _, off := range raw {
			copy(data[off:off+len(repl)], repl)
		}
		info["status"] = "patched"
	} else {
		info["status"] = "dry_run"
	}
	return PatchOutcome{OK: true, Info: info}
}

func finalizeCleanReplPatch(data []byte, info map[string]any, expected, total int, clean, repl []int, replBytes []byte, opts PatchOptions) PatchOutcome {
	if total == 0 {
		if opts.AllowMissing {
			info["status"] = "skipped_missing"
			return PatchOutcome{OK: true, Info: info}
		}
		info["status"] = "missing_signature"
		return PatchOutcome{OK: false, Info: info}
	}
	if total != expected {
		info["status"] = fmt.Sprintf("unexpected_count_%d", total)
		return PatchOutcome{OK: false, Info: info}
	}
	if opts.Verify {
		ok := len(clean) == 0 && len(repl) == expected
		info["status"] = ternary(ok, "verified", "unverified")
		return PatchOutcome{OK: ok, Info: info}
	}
	if len(clean) == 0 {
		info["status"] = "already_patched"
		return PatchOutcome{OK: true, Info: info}
	}
	if !opts.DryRun {
		for _, pos := range clean {
			copy(data[pos:pos+len(replBytes)], replBytes)
		}
		info["status"] = "patched"
	} else {
		info["status"] = "dry_run"
	}
	return PatchOutcome{OK: true, Info: info}
}

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
