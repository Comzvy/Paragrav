package patcher

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

const (
	faccessat2Imm uint32 = 439
	faccessatImm  uint32 = 48
	fchmodat2Imm  uint32 = 452
	fchmodatImm   uint32 = 53

	pidfdMovzX0434  uint32 = 0xD2803640
	pidfdMovzX2Enos uint32 = 0xD28004C2
	pidfdBLMask     uint32 = 0xFC000000
	pidfdBLVal      uint32 = 0x94000000
	pidfdCBZMask    uint32 = 0xFF00001F
	pidfdCBZVal     uint32 = 0xB4000002

	pluginExecFunc      = "os.executable"
	pluginProxyFunc     = "google3/third_party/jetski/language_server/plugincli/plugincli.ignoreCommandProxy"
	pluginProxyClean    = uint32(0xF9400B90)
	pluginProxyRet      = uint32(0xD65F03C0)
	adrpMask            = uint32(0x9F000000)
	adrpVal             = uint32(0x90000000)
	addImmMask          = uint32(0xFFC00000)
	addImmVal           = uint32(0x91000000)
)

var (
	pluginExecTarget = []byte("/proc/self/exe")
	pluginExecRepl   = []byte("runtime/agy-ex")
)

func applyMovzSyscallRetarget(data []byte, ctx *ElfContext, opts PatchOptions, name, funcName string, oldImm, newImm uint32) PatchOutcome {
	if len(ctx.Regions) == 0 {
		return PatchOutcome{
			OK: false,
			Info: map[string]any{
				"name":   name,
				"error":  "no_elf_found",
				"status": ternary(opts.Verify, "unverified", "no_elf_found"),
			},
		}
	}
	oldEnc, err1 := EncodeMOVZX0(oldImm)
	newEnc, err2 := EncodeMOVZX0(newImm)
	if err1 != nil || err2 != nil {
		return PatchOutcome{OK: false, Info: map[string]any{"name": name, "status": "invalid_immediate"}}
	}

	var patchOffsets, alreadyOffsets []int
	ok := true
	errMsg := ""
	goELFCount := 0

	for i := range ctx.Regions {
		r := &ctx.Regions[i]
		if !r.HasText {
			if r.Base == 0 {
				ok = false
				errMsg = "missing_text_section"
			}
			continue
		}
		if r.PclnTab == nil {
			if r.Base == 0 {
				ok = false
				errMsg = "missing_pclntab"
			}
			continue
		}
		goELFCount++
		entryOff, size, found := r.findFunction(data, funcName)
		if !found {
			if r.Base == 0 && !opts.AllowMissing {
				ok = false
				errMsg = "missing_signature"
			}
			continue
		}
		if size == 0 {
			ok = false
			errMsg = "invalid_function_size"
			continue
		}
		textStart, hasTS := r.resolveTextStart(data)
		if !hasTS {
			ok = false
			errMsg = "missing_text_section"
			continue
		}
		start := textStart + entryOff
		end := start + size
		if start < 0 || end < start || end > r.RegionEnd || end > len(data) {
			ok = false
			errMsg = "invalid_function_bounds"
			continue
		}
		body := data[start:end]
		cOld := countNonOverlapping(body, oldEnc[:])
		cNew := countNonOverlapping(body, newEnc[:])
		switch {
		case cOld == 1 && cNew == 0:
			rel := findSubsliceIn(body, oldEnc[:], 0, len(body))
			patchOffsets = append(patchOffsets, start+rel)
		case cOld == 0 && cNew >= 1:
			rel := findSubsliceIn(body, newEnc[:], 0, len(body))
			alreadyOffsets = append(alreadyOffsets, start+rel)
		default:
			ok = false
			errMsg = fmt.Sprintf("ambiguous_site_old%d_new%d", cOld, cNew)
		}
	}

	if goELFCount == 0 {
		ok = false
		if errMsg == "" {
			errMsg = "missing_text_or_pclntab"
		}
	}

	info := map[string]any{
		"name":          name,
		"patched_sites": HexOffsets(patchOffsets),
		"already_sites": HexOffsets(alreadyOffsets),
	}
	if errMsg != "" {
		info["error"] = errMsg
	}
	if !ok {
		st := errMsg
		if st == "" {
			st = "failed"
		}
		if opts.Verify {
			st = "unverified"
		}
		info["status"] = st
		return PatchOutcome{OK: false, Info: info}
	}
	total := len(patchOffsets) + len(alreadyOffsets)
	if total == 0 {
		if opts.Verify {
			info["status"] = "unverified"
			return PatchOutcome{OK: false, Info: info}
		}
		if opts.AllowMissing {
			info["status"] = "skipped_missing"
			return PatchOutcome{OK: true, Info: info}
		}
		info["status"] = "missing_signature"
		return PatchOutcome{OK: false, Info: info}
	}
	if opts.Verify {
		vOK := len(patchOffsets) == 0 && len(alreadyOffsets) > 0
		info["status"] = ternary(vOK, "verified", "unverified")
		return PatchOutcome{OK: vOK, Info: info}
	}
	if opts.DryRun {
		info["status"] = ternary(len(patchOffsets) > 0, "dry_run", "already_patched")
		return PatchOutcome{OK: true, Info: info}
	}
	if len(patchOffsets) > 0 {
		for _, off := range patchOffsets {
			copy(data[off:off+4], newEnc[:])
		}
		info["status"] = "patched"
	} else {
		info["status"] = "already_patched"
	}
	return PatchOutcome{OK: true, Info: info}
}

func applyPidfd(data []byte, ctx *ElfContext, opts PatchOptions) PatchOutcome {
	if len(ctx.Regions) == 0 {
		return PatchOutcome{
			OK:   false,
			Info: map[string]any{"name": "pidfd", "error": "no_elf_found"},
		}
	}
	var patchedSites, alreadySites []int
	ok := true

	for i := range ctx.Regions {
		r := &ctx.Regions[i]
		limit := r.RegionEnd
		if limit > len(data) {
			limit = len(data)
		}
		if !r.HasText || r.PclnTab == nil {
			continue
		}
		entryOff, size, found := r.findFunction(data, "internal/syscall/unix.PidFDOpen")
		if !found {
			continue
		}
		if size == 0 {
			ok = false
			continue
		}
		textStart, hasTS := r.resolveTextStart(data)
		if !hasTS {
			ok = false
			continue
		}
		start := textStart + entryOff
		end := start + size
		if start < 0 || end < start || end > limit {
			ok = false
			continue
		}
		body := data[start:end]
		nwords := len(body) / 4
		cleanCount := 0
		alreadyCount := 0
		for w := 0; w+2 < nwords; w++ {
			w0, _ := readU32LE(body, w*4)
			w1, _ := readU32LE(body, (w+1)*4)
			w2, _ := readU32LE(body, (w+2)*4)
			if w0 == pidfdMovzX0434 && (w2&pidfdCBZMask) == pidfdCBZVal {
				site := start + (w+1)*4
				if (w1 & pidfdBLMask) == pidfdBLVal {
					patchedSites = append(patchedSites, site)
					cleanCount++
				} else if w1 == pidfdMovzX2Enos {
					alreadySites = append(alreadySites, site)
					alreadyCount++
				}
			}
		}
		if cleanCount+alreadyCount > 1 {
			ok = false
		}
	}

	total := len(patchedSites) + len(alreadySites)
	info := map[string]any{
		"name":          "pidfd",
		"patched_sites": HexOffsets(patchedSites),
		"already_sites": HexOffsets(alreadySites),
	}
	if !ok || total > 1 {
		if total > 1 {
			info["status"] = fmt.Sprintf("unexpected_count_%d", total)
		} else {
			info["status"] = "invalid_function_bounds"
		}
		return PatchOutcome{OK: false, Info: info}
	}
	if total == 0 {
		if opts.Verify {
			info["status"] = "unverified"
			return PatchOutcome{OK: false, Info: info}
		}
		if opts.AllowMissing {
			info["status"] = "skipped_missing"
			return PatchOutcome{OK: true, Info: info}
		}
		info["status"] = "missing_signature"
		return PatchOutcome{OK: false, Info: info}
	}
	if opts.Verify {
		vOK := len(patchedSites) == 0 && len(alreadySites) == 1
		info["status"] = ternary(vOK, "verified", "unverified")
		return PatchOutcome{OK: vOK, Info: info}
	}
	if len(patchedSites) == 0 {
		info["status"] = "already_patched"
		return PatchOutcome{OK: true, Info: info}
	}
	if opts.DryRun {
		info["status"] = "dry_run"
		return PatchOutcome{OK: true, Info: info}
	}
	var repl [4]byte
	binary.LittleEndian.PutUint32(repl[:], pidfdMovzX2Enos)
	for _, off := range patchedSites {
		copy(data[off:off+4], repl[:])
	}
	info["status"] = "patched"
	return PatchOutcome{OK: true, Info: info}
}

func decodeADRPAdd(pcVaddr uint64, wADRP, wADD uint32) (uint64, bool) {
	if (wADRP&adrpMask) != adrpVal || (wADD&addImmMask) != addImmVal {
		return 0, false
	}
	rdADRP := wADRP & 0x1F
	rnADD := (wADD >> 5) & 0x1F
	if rdADRP == 31 || rdADRP != rnADD {
		return 0, false
	}
	immlo := int64((wADRP >> 29) & 0x3)
	immhi := int64((wADRP >> 5) & 0x7FFFF)
	imm21 := (immhi << 2) | immlo
	if imm21&(1<<20) != 0 {
		imm21 -= 1 << 21
	}
	page := (pcVaddr &^ 0xFFF) + uint64(imm21<<12)
	imm12 := uint64((wADD >> 10) & 0xFFF)
	return page + imm12, true
}

func containsInt(slice []int, v int) bool {
	for _, x := range slice {
		if x == v {
			return true
		}
	}
	return false
}

func applyPluginCLI(data []byte, ctx *ElfContext, opts PatchOptions) PatchOutcome {
	if len(ctx.Regions) == 0 {
		return PatchOutcome{
			OK:   false,
			Info: map[string]any{"name": "plugin_cli", "error": "no_elf_found"},
		}
	}
	var execClean, execPatched, proxyClean, proxyPatched []int
	ok := true

	for i := range ctx.Regions {
		r := &ctx.Regions[i]
		limit := r.RegionEnd
		if limit > len(data) {
			limit = len(data)
		}
		if !r.HasText || r.PclnTab == nil {
			continue
		}
		textStart, hasTS := r.resolveTextStart(data)
		if !hasTS {
			continue
		}
		textSec := findSection(r.Sections, []byte(".text"))
		if entryOff, size, found := r.findFunction(data, pluginExecFunc); found && textSec != nil {
			fnEnd := textStart + entryOff + size
			if size < 8 || fnEnd > limit || fnEnd < textStart {
				ok = false
			} else {
				start := textStart + entryOff
				nwords := size / 4
				for w := 0; w+1 < nwords; w++ {
					pcFile := start + w*4
					if pcFile < r.TextOff {
						continue
					}
					pcVaddr := textSec.Addr + uint64(pcFile-r.TextOff)
					w0, _ := readU32LE(data, pcFile)
					w1, _ := readU32LE(data, pcFile+4)
					targetVA, valid := decodeADRPAdd(pcVaddr, w0, w1)
					if !valid {
						continue
					}
					targetOff, mapped := vaddrToOffset(r.Sections, r.Base, targetVA)
					if !mapped || targetOff < r.Base || targetOff+len(pluginExecTarget) > limit {
						continue
					}
					chunk := data[targetOff : targetOff+len(pluginExecTarget)]
					if bytes.Equal(chunk, pluginExecTarget) && !containsInt(execClean, targetOff) {
						execClean = append(execClean, targetOff)
					} else if bytes.Equal(chunk, pluginExecRepl) && !containsInt(execPatched, targetOff) {
						execPatched = append(execPatched, targetOff)
					}
				}
			}
		}

		if entryOff, size, found := r.findFunction(data, pluginProxyFunc); found {
			fnOff := textStart + entryOff
			if size < 4 || fnOff < 0 || fnOff+4 > limit {
				ok = false
			} else {
				w0, _ := readU32LE(data, fnOff)
				if w0 == pluginProxyClean {
					proxyClean = append(proxyClean, fnOff)
				} else if w0 == pluginProxyRet {
					proxyPatched = append(proxyPatched, fnOff)
				}
			}
		}
	}

	execTotal := len(execClean) + len(execPatched)
	proxyTotal := len(proxyClean) + len(proxyPatched)
	info := map[string]any{
		"name":          "plugin_cli",
		"exec_clean":    HexOffsets(execClean),
		"exec_patched":  HexOffsets(execPatched),
		"proxy_clean":   HexOffsets(proxyClean),
		"proxy_patched": HexOffsets(proxyPatched),
	}
	if execTotal > 1 || proxyTotal > 1 {
		info["status"] = fmt.Sprintf("unexpected_count_exec_%d_proxy_%d", execTotal, proxyTotal)
		return PatchOutcome{OK: false, Info: info}
	}
	if !ok {
		info["status"] = "invalid_function_bounds"
		return PatchOutcome{OK: false, Info: info}
	}
	if execTotal == 0 || proxyTotal == 0 {
		if opts.Verify {
			info["status"] = "unverified"
			return PatchOutcome{OK: false, Info: info}
		}
		if opts.AllowMissing {
			info["status"] = "skipped_missing"
			return PatchOutcome{OK: true, Info: info}
		}
		info["status"] = "missing_signature"
		return PatchOutcome{OK: false, Info: info}
	}
	if opts.Verify {
		vOK := len(execClean) == 0 && len(execPatched) == 1 && len(proxyClean) == 0 && len(proxyPatched) == 1
		info["status"] = ternary(vOK, "verified", "unverified")
		return PatchOutcome{OK: vOK, Info: info}
	}
	if len(execClean) == 0 && len(proxyClean) == 0 {
		info["status"] = "already_patched"
		return PatchOutcome{OK: true, Info: info}
	}
	if opts.DryRun {
		info["status"] = "dry_run"
		return PatchOutcome{OK: true, Info: info}
	}
	for _, off := range execClean {
		copy(data[off:off+len(pluginExecRepl)], pluginExecRepl)
	}
	var retBytes [4]byte
	binary.LittleEndian.PutUint32(retBytes[:], pluginProxyRet)
	for _, off := range proxyClean {
		copy(data[off:off+4], retBytes[:])
	}
	info["status"] = "patched"
	return PatchOutcome{OK: true, Info: info}
}
