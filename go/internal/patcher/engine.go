package patcher

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"

	"agy/internal/agycommon"
)

const (
	elfMagicStr     = "\x7fELF"
	emAArch64       = 183
	shtNoBits       = 8
	shfAlloc        = 0x2
	maxSecNameLen   = 512
	rAArch64Rel     = 1027
)

var pclnMagics = [3][]byte{
	{0xf1, 0xff, 0xff, 0xff},
	{0xf2, 0xff, 0xff, 0xff},
	{0xf0, 0xff, 0xff, 0xff},
}

// PatchOptions controls individual patch module behavior.
type PatchOptions struct {
	Verify       bool
	DryRun       bool
	AllowMissing bool
}

// PatchOutcome captures the result of a single patch module.
type PatchOutcome struct {
	OK   bool
	Info map[string]any
}

// Status returns the module status string.
func (o PatchOutcome) Status() string {
	if s, ok := o.Info["status"].(string); ok {
		return s
	}
	return "unknown"
}

// PipelineMode captures pipeline-level execution flags.
type PipelineMode struct {
	Verify       bool
	DryRun       bool
	AllowMissing bool
	SkipGates    bool
}

// HexOffsets formats offsets as lowercase "0x..." strings.
func HexOffsets(offsets []int) []string {
	out := make([]string, len(offsets))
	for i, x := range offsets {
		out[i] = fmt.Sprintf("0x%x", x)
	}
	return out
}

// BuildReport constructs the schema-1 patch report JSON map.
func BuildReport(corePath, shaInit, shaFinal string, size int, groups []map[string]any, mode PipelineMode, ok bool) map[string]any {
	return map[string]any{
		"schema": 1,
		"core": map[string]any{
			"path":           corePath,
			"sha256_initial": shaInit,
			"sha256_final":   shaFinal,
			"size":           size,
		},
		"generated_at": agycommon.NowUTCISO8601(),
		"mode": map[string]any{
			"verify":        mode.Verify,
			"dry_run":       mode.DryRun,
			"allow_missing": mode.AllowMissing,
			"skip_gates":    mode.SkipGates,
		},
		"ok":     ok,
		"groups": groups,
	}
}

func findSubsliceIn(data, needle []byte, start, end int) int {
	if end > len(data) {
		end = len(data)
	}
	if start < 0 || start > end || len(needle) == 0 {
		if len(needle) == 0 && start >= 0 && start <= end {
			return start
		}
		return -1
	}
	rel := bytes.Index(data[start:end], needle)
	if rel < 0 {
		return -1
	}
	return start + rel
}

func findOffsets(data, pattern []byte) []int {
	if len(pattern) == 0 {
		return nil
	}
	var out []int
	start := 0
	for {
		pos := findSubsliceIn(data, pattern, start, len(data))
		if pos < 0 {
			break
		}
		out = append(out, pos)
		start = pos + len(pattern)
	}
	return out
}

func countNonOverlapping(data, pattern []byte) int {
	if len(pattern) == 0 {
		return 0
	}
	return bytes.Count(data, pattern)
}

func readU16LE(data []byte, off int) (uint16, bool) {
	if off < 0 || off+2 > len(data) {
		return 0, false
	}
	return binary.LittleEndian.Uint16(data[off : off+2]), true
}

func readU32LE(data []byte, off int) (uint32, bool) {
	if off < 0 || off+4 > len(data) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(data[off : off+4]), true
}

func readI32LE(data []byte, off int) (int32, bool) {
	v, ok := readU32LE(data, off)
	return int32(v), ok
}

func readU64LE(data []byte, off int) (uint64, bool) {
	if off < 0 || off+8 > len(data) {
		return 0, false
	}
	return binary.LittleEndian.Uint64(data[off : off+8]), true
}

func readI64LE(data []byte, off int) (int64, bool) {
	v, ok := readU64LE(data, off)
	return int64(v), ok
}

// ElfSection holds a parsed ELF64 section header entry.
type ElfSection struct {
	Name   []byte
	ShType uint32
	Flags  uint64
	Addr   uint64
	Offset uint64
	Size   uint64
}

func isValidELF64(data []byte, base int) bool {
	if base < 0 || base+64 > len(data) {
		return false
	}
	if string(data[base:base+4]) != elfMagicStr || data[base+4] != 2 || data[base+5] != 1 {
		return false
	}
	eType, ok := readU16LE(data, base+16)
	if !ok {
		return false
	}
	eMachine, ok := readU16LE(data, base+18)
	if !ok || eMachine != emAArch64 || (eType != 2 && eType != 3) {
		return false
	}
	ePhoff, ok := readU64LE(data, base+32)
	if !ok {
		return false
	}
	ePhentsize, ok := readU16LE(data, base+54)
	if !ok {
		return false
	}
	ePhnum, ok := readU16LE(data, base+56)
	if !ok {
		return false
	}
	if ePhoff > 0 && ePhnum > 0 {
		if ePhentsize != 56 {
			return false
		}
		phEnd := uint64(base) + ePhoff + uint64(ePhnum)*uint64(ePhentsize)
		if phEnd < uint64(base) || phEnd > uint64(len(data)) {
			return false
		}
	}
	eShoff, ok := readU64LE(data, base+40)
	if !ok {
		return false
	}
	eShentsize, ok := readU16LE(data, base+58)
	if !ok {
		return false
	}
	eShnum, ok := readU16LE(data, base+60)
	if !ok {
		return false
	}
	eShstrndx, ok := readU16LE(data, base+62)
	if !ok {
		return false
	}
	if eShnum > 0 && eShoff > 0 {
		if eShentsize != 64 || eShnum > 4096 || eShstrndx >= eShnum {
			return false
		}
		shEnd := uint64(base) + eShoff + uint64(eShnum)*uint64(eShentsize)
		if shEnd < uint64(base) || shEnd > uint64(len(data)) {
			return false
		}
	}
	return true
}

func findELFHeaders(data []byte) []int {
	var bases []int
	if isValidELF64(data, 0) {
		bases = append(bases, 0)
	}
	magic := []byte(elfMagicStr)
	pos := 4
	for {
		hit := findSubsliceIn(data, magic, pos, len(data))
		if hit < 0 {
			break
		}
		if isValidELF64(data, hit) {
			bases = append(bases, hit)
		}
		pos = hit + 4
	}
	return bases
}

func getSections(data []byte, base int) []ElfSection {
	if base < 0 || base+64 > len(data) {
		return nil
	}
	eShoff, ok := readU64LE(data, base+40)
	if !ok {
		return nil
	}
	eShentsize, ok := readU16LE(data, base+58)
	if !ok {
		return nil
	}
	eShnum, ok := readU16LE(data, base+60)
	if !ok {
		return nil
	}
	eShstrndx, ok := readU16LE(data, base+62)
	if !ok {
		return nil
	}
	if !(eShoff > 0 && eShnum > 0 && eShentsize == 64 && eShnum <= 4096 && eShstrndx < eShnum) {
		return nil
	}
	if uint64(base)+eShoff+uint64(eShnum)*uint64(eShentsize) > uint64(len(data)) {
		return nil
	}
	shTableStart := base + int(eShoff)
	shstrEntry := shTableStart + int(eShstrndx)*int(eShentsize)
	shstrOff, ok := readU64LE(data, shstrEntry+24)
	if !ok {
		return nil
	}
	shstrSize, ok := readU64LE(data, shstrEntry+32)
	if !ok {
		return nil
	}
	shstrStart := uint64(base) + shstrOff
	shstrEnd := shstrStart + shstrSize
	if shstrStart >= uint64(len(data)) || shstrEnd > uint64(len(data)) {
		return nil
	}
	shstr := data[shstrStart:shstrEnd]
	sections := make([]ElfSection, 0, eShnum)
	for i := 0; i < int(eShnum); i++ {
		sEntry := shTableStart + i*int(eShentsize)
		shName, _ := readU32LE(data, sEntry)
		shType, _ := readU32LE(data, sEntry+4)
		shFlags, _ := readU64LE(data, sEntry+8)
		shAddr, _ := readU64LE(data, sEntry+16)
		shOffset, _ := readU64LE(data, sEntry+24)
		shSize, _ := readU64LE(data, sEntry+32)
		var name []byte
		if int(shName) < len(shstr) {
			tail := shstr[shName:]
			if len(tail) > maxSecNameLen {
				tail = tail[:maxSecNameLen]
			}
			if idx := bytes.IndexByte(tail, 0); idx >= 0 {
				name = append([]byte(nil), tail[:idx]...)
			} else {
				name = append([]byte(nil), tail...)
			}
		}
		sections = append(sections, ElfSection{
			Name:   name,
			ShType: shType,
			Flags:  shFlags,
			Addr:   shAddr,
			Offset: shOffset,
			Size:   shSize,
		})
	}
	return sections
}

func findSection(sections []ElfSection, name []byte) *ElfSection {
	for i := range sections {
		if bytes.Equal(sections[i].Name, name) {
			return &sections[i]
		}
	}
	return nil
}

func vaddrToOffset(sections []ElfSection, base int, vaddr uint64) (int, bool) {
	for _, requireAlloc := range []bool{true, false} {
		for _, sec := range sections {
			if sec.ShType == shtNoBits || sec.Size == 0 {
				continue
			}
			if requireAlloc {
				if sec.Flags&shfAlloc == 0 {
					continue
				}
			} else if sec.Addr == 0 {
				continue
			}
			end := sec.Addr + sec.Size
			if end < sec.Addr {
				end = math.MaxUint64
			}
			if sec.Addr <= vaddr && vaddr < end {
				off := uint64(base) + sec.Offset + (vaddr - sec.Addr)
				if off > uint64(math.MaxInt) {
					return 0, false
				}
				return int(off), true
			}
		}
	}
	return 0, false
}

func offsetToVaddr(sections []ElfSection, base, fileOff int) (uint64, bool) {
	fileOffU64 := uint64(fileOff)
	for _, requireAlloc := range []bool{true, false} {
		for _, sec := range sections {
			if sec.ShType == shtNoBits || sec.Size == 0 {
				continue
			}
			if requireAlloc && sec.Flags&shfAlloc == 0 {
				continue
			}
			start := uint64(base) + sec.Offset
			end := start + sec.Size
			if end < start {
				end = math.MaxUint64
			}
			if start <= fileOffU64 && fileOffU64 < end {
				return sec.Addr + (fileOffU64 - start), true
			}
		}
	}
	return 0, false
}

func getTextSectionWithSections(data []byte, base int, sections []ElfSection) (int, int, bool) {
	if base < 0 || base+64 > len(data) {
		return 0, 0, false
	}
	if sec := findSection(sections, []byte(".text")); sec != nil {
		start := uint64(base) + sec.Offset
		if start < uint64(len(data)) && start+sec.Size <= uint64(len(data)) {
			return int(start), int(sec.Size), true
		}
	}
	ePhoff, ok := readU64LE(data, base+32)
	if !ok {
		return 0, 0, false
	}
	ePhentsize, ok := readU16LE(data, base+54)
	if !ok {
		return 0, 0, false
	}
	ePhnum, ok := readU16LE(data, base+56)
	if !ok {
		return 0, 0, false
	}
	if ePhoff > 0 && ePhnum > 0 && ePhentsize >= 56 {
		for idx := 0; idx < int(ePhnum); idx++ {
			ph := uint64(base) + ePhoff + uint64(idx)*uint64(ePhentsize)
			if ph+56 > uint64(len(data)) {
				continue
			}
			pType, _ := readU32LE(data, int(ph))
			pFlags, _ := readU32LE(data, int(ph+4))
			pOffset, _ := readU64LE(data, int(ph+8))
			pFilesz, _ := readU64LE(data, int(ph+32))
			if pType == 1 && (pFlags&1) != 0 && pFilesz > 0 {
				segStart := uint64(base) + pOffset
				if segStart < uint64(len(data)) {
					avail := uint64(len(data)) - segStart
					if pFilesz > avail {
						pFilesz = avail
					}
					return int(segStart), int(pFilesz), true
				}
			}
		}
	}
	return 0, 0, false
}

// EncodeMOVZ encodes AArch64 `MOVZ X<reg>, #imm` (little-endian 4 bytes).
func EncodeMOVZ(reg, imm uint32) ([4]byte, error) {
	var out [4]byte
	if reg > 31 {
		return out, fmt.Errorf("invalid AArch64 register index: %d", reg)
	}
	if imm > 0xFFFF {
		return out, fmt.Errorf("immediate out of 16-bit range: %d", imm)
	}
	word := uint32(0xD2800000) | (imm << 5) | reg
	binary.LittleEndian.PutUint32(out[:], word)
	return out, nil
}

// EncodeMOVZX0 encodes AArch64 `MOVZ X0, #imm`.
func EncodeMOVZX0(imm uint32) ([4]byte, error) {
	return EncodeMOVZ(0, imm)
}

type funcBounds struct {
	entry int
	size  int
	found bool
}

// PclnTab holds parsed Go pcHeader locations and lookup caches.
type PclnTab struct {
	PclnBase       int
	FuncnameOff    int
	PclnOff        int
	Nfunc          int
	funcCache      map[string]funcBounds
	textStartCache map[[2]int]int
}

func findPclnTab(data []byte, base, regionEnd int) *PclnTab {
	if regionEnd > len(data) {
		regionEnd = len(data)
	}
	if base >= regionEnd {
		return nil
	}
	for _, magic := range pclnMagics {
		pos := base
		for {
			hit := findSubsliceIn(data, magic, pos, regionEnd)
			if hit < 0 {
				break
			}
			if hit+72 <= regionEnd {
				minLC := data[hit+6]
				ptrSize := data[hit+7]
				nfuncU64, ok1 := readU64LE(data, hit+8)
				funcnameOffU64, ok2 := readU64LE(data, hit+32)
				pclnOffU64, ok3 := readU64LE(data, hit+64)
				if ok1 && ok2 && ok3 && minLC == 4 && ptrSize == 8 && nfuncU64 >= 1 && nfuncU64 <= 1000000 {
					ft := uint64(hit) + funcnameOffU64
					pt := uint64(hit) + pclnOffU64
					ftEnd := pt + nfuncU64*8
					if ft >= uint64(base) && ft < uint64(regionEnd) &&
						pt >= uint64(base) && pt < uint64(regionEnd) &&
						ftEnd >= pt && ftEnd <= uint64(regionEnd) {
						return &PclnTab{
							PclnBase:       hit,
							FuncnameOff:    int(funcnameOffU64),
							PclnOff:        int(pclnOffU64),
							Nfunc:          int(nfuncU64),
							funcCache:      make(map[string]funcBounds),
							textStartCache: make(map[[2]int]int),
						}
					}
				}
			}
			pos = hit + 4
		}
	}
	return nil
}

func (p *PclnTab) findFunction(data []byte, funcName string) (int, int, bool) {
	if cached, ok := p.funcCache[funcName]; ok {
		return cached.entry, cached.size, cached.found
	}
	ft := p.PclnBase + p.FuncnameOff
	pt := p.PclnBase + p.PclnOff
	if ft > len(data) || pt > len(data) {
		p.funcCache[funcName] = funcBounds{}
		return 0, 0, false
	}
	target := make([]byte, len(funcName)+1)
	copy(target, funcName)
	target[len(funcName)] = 0

	limit := len(data)
	if pt > ft && pt < limit {
		limit = pt
	}
	nameOffsets := make(map[int32]struct{})
	pos := ft
	for {
		hit := findSubsliceIn(data, target, pos, limit)
		if hit < 0 {
			break
		}
		if hit == ft || data[hit-1] == 0 {
			rel := hit - ft
			if rel <= math.MaxInt32 {
				nameOffsets[int32(rel)] = struct{}{}
			}
		}
		pos = hit + 1
	}
	if len(nameOffsets) == 0 {
		p.funcCache[funcName] = funcBounds{}
		return 0, 0, false
	}

	for i := 0; i < p.Nfunc; i++ {
		entryPos := pt + i*8
		entryOff, ok := readU32LE(data, entryPos)
		if !ok {
			break
		}
		funcOff, ok := readU32LE(data, entryPos+4)
		if !ok {
			break
		}
		nameOff, ok := readI32LE(data, pt+int(funcOff)+4)
		if !ok {
			continue
		}
		if _, match := nameOffsets[nameOff]; match {
			size := 0
			if i+1 < p.Nfunc {
				if nextEntry, ok2 := readU32LE(data, pt+(i+1)*8); ok2 && nextEntry >= entryOff {
					size = int(nextEntry - entryOff)
				}
			}
			res := funcBounds{entry: int(entryOff), size: size, found: true}
			p.funcCache[funcName] = res
			return res.entry, res.size, true
		}
	}
	p.funcCache[funcName] = funcBounds{}
	return 0, 0, false
}

func (p *PclnTab) resolveTextStart(data []byte, base, regionEnd, textOff int, sections []ElfSection) int {
	key := [2]int{base, textOff}
	if cached, ok := p.textStartCache[key]; ok {
		return cached
	}
	val := computeTextStart(data, base, regionEnd, p.PclnBase, textOff, sections)
	p.textStartCache[key] = val
	return val
}

func computeTextStart(data []byte, base, regionEnd, pclnBase, textOff int, sections []ElfSection) int {
	limit := regionEnd
	if limit > len(data) {
		limit = len(data)
	}
	if pclnBase+32 > limit {
		return textOff
	}
	textSec := findSection(sections, []byte(".text"))
	if textSec == nil {
		return textOff
	}
	textAddr := textSec.Addr
	textSize := textSec.Size
	if textStart, ok := readU64LE(data, pclnBase+24); ok && textStart != 0 &&
		textAddr <= textStart && textStart < textAddr+textSize {
		delta := textStart - textAddr
		if delta <= uint64(math.MaxInt-textOff) {
			return textOff + int(delta)
		}
	}
	relaSec := findSection(sections, []byte(".rela.dyn"))
	if relaSec == nil {
		return textOff
	}
	pclnVaddr, ok := offsetToVaddr(sections, base, pclnBase)
	if !ok {
		return textOff
	}
	relaStartU64 := uint64(base) + relaSec.Offset
	if relaStartU64 < uint64(base) || relaStartU64 > uint64(limit) {
		return textOff
	}
	relaEndU64 := relaStartU64 + relaSec.Size
	if relaEndU64 > uint64(limit) {
		relaEndU64 = uint64(limit)
	}
	relaStart := int(relaStartU64)
	relaEnd := int(relaEndU64)
	if relaEnd <= relaStart {
		return textOff
	}
	usable := ((relaEnd - relaStart) / 24) * 24
	if usable == 0 {
		return textOff
	}

	moduledataVaddrs := make(map[uint64]struct{})
	type relaPair struct {
		rOffset uint64
		rAddend uint64
	}
	var textRelas []relaPair
	textHi := textAddr + 0x1000
	for off := relaStart; off < relaStart+usable; off += 24 {
		rOffset, _ := readU64LE(data, off)
		rInfo, _ := readU64LE(data, off+8)
		rAddend, _ := readI64LE(data, off+16)
		if (rInfo&0xFFFFFFFF) != rAArch64Rel || rAddend < 0 {
			continue
		}
		addendU64 := uint64(rAddend)
		if addendU64 == pclnVaddr {
			moduledataVaddrs[rOffset] = struct{}{}
		}
		if textAddr <= addendU64 && addendU64 <= textHi {
			textRelas = append(textRelas, relaPair{rOffset: rOffset, rAddend: addendU64})
		}
	}
	if len(moduledataVaddrs) == 0 {
		return textOff
	}
	var best uint64
	hasBest := false
	for _, rp := range textRelas {
		inMD := false
		for mv := range moduledataVaddrs {
			if mv <= rp.rOffset && rp.rOffset <= mv+0x100 {
				inMD = true
				break
			}
		}
		if inMD && (!hasBest || rp.rAddend < best) {
			best = rp.rAddend
			hasBest = true
		}
	}
	if hasBest && best >= textAddr {
		return textOff + int(best-textAddr)
	}
	return textOff
}

// ElfRegion caches parsed metadata for one embedded ELF64 AArch64 image.
type ElfRegion struct {
	Base        int
	RegionEnd   int
	Sections    []ElfSection
	HasText     bool
	TextOff     int
	TextSize    int
	PclnTab     *PclnTab
}

func (r *ElfRegion) resolveTextStart(data []byte) (int, bool) {
	if !r.HasText || r.PclnTab == nil {
		return 0, false
	}
	return r.PclnTab.resolveTextStart(data, r.Base, r.RegionEnd, r.TextOff, r.Sections), true
}

func (r *ElfRegion) findFunction(data []byte, funcName string) (int, int, bool) {
	if r.PclnTab == nil {
		return 0, 0, false
	}
	return r.PclnTab.findFunction(data, funcName)
}

// ElfContext caches headers, sections, .text, and pclntab across patch modules.
type ElfContext struct {
	Regions []ElfRegion
}

// ScanELFContext scans data once for all embedded ELF64 AArch64 images.
func ScanELFContext(data []byte) *ElfContext {
	bases := findELFHeaders(data)
	regions := make([]ElfRegion, 0, len(bases))
	for i, base := range bases {
		regionEnd := len(data)
		if i+1 < len(bases) {
			regionEnd = bases[i+1]
		}
		sections := getSections(data, base)
		textOff, textSize, hasText := getTextSectionWithSections(data, base, sections)
		var pcln *PclnTab
		if hasText {
			pcln = findPclnTab(data, base, regionEnd)
		}
		regions = append(regions, ElfRegion{
			Base:      base,
			RegionEnd: regionEnd,
			Sections:  sections,
			HasText:   hasText,
			TextOff:   textOff,
			TextSize:  textSize,
			PclnTab:   pcln,
		})
	}
	return &ElfContext{Regions: regions}
}

func sortUniqueInts(vals []int) []int {
	if len(vals) <= 1 {
		return vals
	}
	sort.Ints(vals)
	out := vals[:1]
	for _, v := range vals[1:] {
		if v != out[len(out)-1] {
			out = append(out, v)
		}
	}
	return out
}
