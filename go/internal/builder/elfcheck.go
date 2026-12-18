package builder

import (
	"bufio"
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// ELFClass identifies the toolchain / hygiene contract for a shipped ELF binary.
type ELFClass string

const (
	// ELFClassRust covers Bionic Rust binaries & JNI libagy_native.so (0x4000 PT_LOAD, 0 LSE, BIND_NOW).
	ELFClassRust ELFClass = "rust"
	// ELFClassGlibc covers prebuilt glibc runtime loader/libs/core (0x10000 PT_LOAD, LSE allowed via emulator).
	ELFClassGlibc ELFClass = "glibc"
	// ELFClassLseCompat covers glibc liblse_compat.so (0x10000 PT_LOAD, glibc NEEDED, 0 LSE).
	ELFClassLseCompat ELFClass = "lse-compat"
	// ELFClassGo covers static Go linux/arm64 binaries (0x4000 PT_LOAD, 0 NEEDED; GOARM64=v8.0 LSE is runtime-guarded by HWCAP_ATOMICS).
	ELFClassGo ELFClass = "go"

	// RustELFAlignment is the Android 15+ 16 KiB PT_LOAD alignment for Rust/JNI/Go ELFs.
	RustELFAlignment uint64 = 0x4000
	// GlibcELFAlignment is the 64 KiB PT_LOAD alignment for prebuilt glibc runtime ELFs.
	GlibcELFAlignment uint64 = 0x10000
	// GoELFAlignment is the 16 KiB minimum PT_LOAD alignment for static Go arm64 ELFs.
	GoELFAlignment uint64 = 0x4000

	elfPTLoad     uint32 = 1
	elfPTDynamic  uint32 = 2
	elfPTGnuStack uint32 = 0x6474e551
	elfPTGnuRelro uint32 = 0x6474e552
	elfPFX        uint32 = 1

	elfDTNull    int64 = 0
	elfDTNeeded  int64 = 1
	elfDTStrtab  int64 = 5
	elfDTStrsz   int64 = 10
	elfDTRpath   int64 = 15
	elfDTBindNow int64 = 24
	elfDTRunpath int64 = 29
	elfDTFlags   int64 = 30
	elfDTFlags1  int64 = 0x6ffffffb

	elfDFBindNow uint64 = 0x8
	elfDF1Now    uint64 = 0x1

	elfMachineAArch64 uint16 = 183
)

var (
	// ARMv8.1+ LSE atomic mnemonics including all ordering (a/l/al) and size (b/h) suffixes.
	lseMnemonicRe = regexp.MustCompile(`^(ldadd|ldclr|ldeor|ldset|ldsmax|ldsmin|ldumax|ldumin|stadd|stclr|steor|stset|stsmax|stsmin|stumax|stumin|swp|cas|casp)(a|l|al)?(b|h)?$`)
	hexAddrColRe  = regexp.MustCompile(`^[0-9a-fA-F]+:$`)

	rustAllowedNeeded = map[string]bool{
		"libc.so":   true,
		"libdl.so":  true,
		"libm.so":   true,
		"liblog.so": true,
	}

	glibcAllowedNeeded = map[string]bool{
		"libc.so.6":               true,
		"libdl.so.2":              true,
		"libm.so.6":               true,
		"libpthread.so.0":         true,
		"librt.so.1":              true,
		"libresolv.so.2":          true,
		"libgcc_s.so.1":           true,
		"libnss_dns.so.2":         true,
		"libnss_files.so.2":       true,
		"ld-linux-aarch64.so.1":   true,
	}

	lseCompatAllowedNeeded = map[string]bool{
		"libc.so.6":  true,
		"libdl.so.2": true,
	}
)

// IsELFFile reports whether path is a regular file beginning with the 4-byte ELF magic.
func IsELFFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	n, err := io.ReadFull(f, magic[:])
	return err == nil && n == 4 && magic[0] == 0x7f && magic[1] == 'E' && magic[2] == 'L' && magic[3] == 'F'
}

// ELFPTLoadAlignments returns the p_align of every PT_LOAD segment in an ELF64
// little-endian file. Fails closed on malformed or truncated headers.
func ELFPTLoadAlignments(path string) ([]uint64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var ident [64]byte
	if _, err := io.ReadFull(f, ident[:]); err != nil {
		return nil, fmt.Errorf("not an ELF file (truncated header): %s", path)
	}
	if ident[0] != 0x7f || ident[1] != 'E' || ident[2] != 'L' || ident[3] != 'F' {
		return nil, fmt.Errorf("not an ELF file: %s", path)
	}
	if ident[4] != 2 || ident[5] != 1 {
		return nil, fmt.Errorf("unsupported ELF class/endianness (need ELF64 LE): %s", path)
	}

	phoff := binary.LittleEndian.Uint64(ident[32:40])
	phentsize := binary.LittleEndian.Uint16(ident[54:56])
	phnum := binary.LittleEndian.Uint16(ident[56:58])
	if phoff == 0 || phoff > math.MaxInt64 || phnum == 0 || phentsize < 56 {
		return nil, fmt.Errorf("no usable program header table: %s", path)
	}

	tableLen := uint64(phentsize) * uint64(phnum)
	if tableLen > 16*1024*1024 {
		return nil, fmt.Errorf("program header table unreasonably large (%d bytes): %s", tableLen, path)
	}
	table := make([]byte, tableLen)
	if _, err := f.ReadAt(table, int64(phoff)); err != nil {
		return nil, fmt.Errorf("truncated program header table: %s", path)
	}

	var aligns []uint64
	for i := 0; i < int(phnum); i++ {
		off := i * int(phentsize)
		pType := binary.LittleEndian.Uint32(table[off : off+4])
		if pType == elfPTLoad {
			pAlign := binary.LittleEndian.Uint64(table[off+48 : off+56])
			aligns = append(aligns, pAlign)
		}
	}
	return aligns, nil
}

// VerifyStagedELFAlignment fails closed unless every ELF file under runtimeDir
// has non-zero PT_LOAD alignments that are multiples of requiredAlignment
// (defaults to GlibcELFAlignment = 0x10000 when 0). Returns the number of ELFs checked.
func VerifyStagedELFAlignment(runtimeDir string, requiredAlignment uint64) (int, error) {
	if requiredAlignment == 0 {
		requiredAlignment = GlibcELFAlignment
	}
	info, err := os.Stat(runtimeDir)
	if err != nil || !info.IsDir() {
		return 0, fmt.Errorf("missing staged runtime directory: %s", runtimeDir)
	}

	relMap, err := collectRelFiles(runtimeDir)
	if err != nil {
		return 0, err
	}
	rels := make([]string, 0, len(relMap))
	for rel := range relMap {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	checked := 0
	var problems []string
	for _, rel := range rels {
		absPath := relMap[rel]
		f, openErr := os.Open(absPath)
		if openErr != nil {
			problems = append(problems, fmt.Sprintf("%s: unreadable (%v)", rel, openErr))
			continue
		}
		var magic [4]byte
		n, readErr := f.Read(magic[:])
		f.Close()
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			problems = append(problems, fmt.Sprintf("%s: unreadable (%v)", rel, readErr))
			continue
		}
		if n < 4 || magic[0] != 0x7f || magic[1] != 'E' || magic[2] != 'L' || magic[3] != 'F' {
			continue
		}

		aligns, alignErr := ELFPTLoadAlignments(absPath)
		if alignErr != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", rel, alignErr))
			continue
		}
		if len(aligns) == 0 {
			problems = append(problems, fmt.Sprintf("%s: no PT_LOAD segment", rel))
			continue
		}
		var bad []string
		for _, a := range aligns {
			if a == 0 || a%requiredAlignment != 0 {
				bad = append(bad, fmt.Sprintf("0x%x", a))
			}
		}
		if len(bad) > 0 {
			problems = append(problems, fmt.Sprintf(
				"%s: PT_LOAD alignment %s is not a multiple of 0x%x (16 KiB pages)",
				rel, strings.Join(bad, ", "), requiredAlignment,
			))
		}
		checked++
	}

	if len(problems) > 0 {
		return checked, fmt.Errorf("staged runtime ELF alignment check failed:\n  %s", strings.Join(problems, "\n  "))
	}
	if checked == 0 {
		return 0, fmt.Errorf("no ELF files found under %s; refusing to stage an empty runtime", runtimeDir)
	}
	fmt.Printf("[OK] Verified 16 KiB PT_LOAD alignment on %d staged runtime ELF(s).\n", checked)
	return checked, nil
}

// ELFMetadata holds parsed ELF64 LE program header and dynamic section attributes.
type ELFMetadata struct {
	Machine      uint16
	LoadAligns   []uint64
	HasGNUStack  bool
	GNUStackExec bool
	HasGNURelro  bool
	Needed       []string
	RPaths       []string
	RunPaths     []string
	HasBindNow   bool
}

type rawLoadSeg struct {
	flags  uint32
	offset uint64
	vaddr  uint64
	filesz uint64
	align  uint64
}

// ParseELFMetadata parses ELF64 little-endian program headers and dynamic tags
// directly from disk without requiring external tools like readelf.
func ParseELFMetadata(path string) (*ELFMetadata, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var ident [64]byte
	if _, err := io.ReadFull(f, ident[:]); err != nil {
		return nil, fmt.Errorf("truncated ELF header: %s", path)
	}
	if ident[0] != 0x7f || ident[1] != 'E' || ident[2] != 'L' || ident[3] != 'F' {
		return nil, fmt.Errorf("not an ELF file: %s", path)
	}
	if ident[4] != 2 || ident[5] != 1 {
		return nil, fmt.Errorf("unsupported ELF class/endianness (need ELF64 LE): %s", path)
	}

	machine := binary.LittleEndian.Uint16(ident[18:20])
	phoff := binary.LittleEndian.Uint64(ident[32:40])
	phentsize := binary.LittleEndian.Uint16(ident[54:56])
	phnum := binary.LittleEndian.Uint16(ident[56:58])
	if phoff == 0 || phoff > math.MaxInt64 || phnum == 0 || phentsize < 56 {
		return nil, fmt.Errorf("no usable program header table: %s", path)
	}

	tableLen := uint64(phentsize) * uint64(phnum)
	if tableLen > 16*1024*1024 {
		return nil, fmt.Errorf("program header table too large: %s", path)
	}
	table := make([]byte, tableLen)
	if _, err := f.ReadAt(table, int64(phoff)); err != nil {
		return nil, fmt.Errorf("truncated program header table: %s", path)
	}

	meta := &ELFMetadata{Machine: machine}
	var loads []rawLoadSeg
	var dynOff, dynSize uint64
	hasDyn := false

	for i := 0; i < int(phnum); i++ {
		off := i * int(phentsize)
		pType := binary.LittleEndian.Uint32(table[off : off+4])
		pFlags := binary.LittleEndian.Uint32(table[off+4 : off+8])
		pOffset := binary.LittleEndian.Uint64(table[off+8 : off+16])
		pVaddr := binary.LittleEndian.Uint64(table[off+16 : off+24])
		pFilesz := binary.LittleEndian.Uint64(table[off+32 : off+40])
		pAlign := binary.LittleEndian.Uint64(table[off+48 : off+56])

		switch pType {
		case elfPTLoad:
			meta.LoadAligns = append(meta.LoadAligns, pAlign)
			loads = append(loads, rawLoadSeg{
				flags:  pFlags,
				offset: pOffset,
				vaddr:  pVaddr,
				filesz: pFilesz,
				align:  pAlign,
			})
		case elfPTDynamic:
			dynOff = pOffset
			dynSize = pFilesz
			hasDyn = true
		case elfPTGnuStack:
			meta.HasGNUStack = true
			if (pFlags & elfPFX) != 0 {
				meta.GNUStackExec = true
			}
		case elfPTGnuRelro:
			meta.HasGNURelro = true
		}
	}

	if hasDyn && dynSize >= 16 {
		if dynOff > math.MaxInt64 || dynSize > 16*1024*1024 {
			return nil, fmt.Errorf("PT_DYNAMIC segment out of bounds (%d bytes at %d): %s", dynSize, dynOff, path)
		}
		dynBuf := make([]byte, dynSize)
		if _, err := f.ReadAt(dynBuf, int64(dynOff)); err != nil {
			return nil, fmt.Errorf("read PT_DYNAMIC: %w", err)
		}

		var strtabVAddr, strsz uint64
		var hasStrtab bool
		var neededOffs, rpathOffs, runpathOffs []uint64

		for pos := 0; pos+16 <= len(dynBuf); pos += 16 {
			tag := int64(binary.LittleEndian.Uint64(dynBuf[pos : pos+8]))
			val := binary.LittleEndian.Uint64(dynBuf[pos+8 : pos+16])
			if tag == elfDTNull {
				break
			}
			switch tag {
			case elfDTStrtab:
				strtabVAddr = val
				hasStrtab = true
			case elfDTStrsz:
				strsz = val
			case elfDTNeeded:
				neededOffs = append(neededOffs, val)
			case elfDTRpath:
				rpathOffs = append(rpathOffs, val)
			case elfDTRunpath:
				runpathOffs = append(runpathOffs, val)
			case elfDTBindNow:
				meta.HasBindNow = true
			case elfDTFlags:
				if (val & elfDFBindNow) != 0 {
					meta.HasBindNow = true
				}
			case elfDTFlags1:
				if (val & elfDF1Now) != 0 {
					meta.HasBindNow = true
				}
			}
		}

		if len(neededOffs) > 0 || len(rpathOffs) > 0 || len(runpathOffs) > 0 {
			var strtab []byte
			if hasStrtab && strsz > 0 && strsz <= 16*1024*1024 {
				for _, seg := range loads {
					if strtabVAddr >= seg.vaddr && strtabVAddr-seg.vaddr < seg.filesz {
						delta := strtabVAddr - seg.vaddr
						if delta > math.MaxUint64-seg.offset {
							continue
						}
						fileOff := seg.offset + delta
						if fileOff > math.MaxInt64 {
							continue
						}
						avail := seg.filesz - delta
						readLen := strsz
						if readLen > avail {
							readLen = avail
						}
						buf := make([]byte, readLen)
						if _, rErr := f.ReadAt(buf, int64(fileOff)); rErr == nil {
							strtab = buf
						}
						break
					}
				}
			}
			if strtab == nil {
				if ef, eErr := elf.Open(path); eErr == nil {
					if sec := ef.Section(".dynstr"); sec != nil {
						if data, dErr := sec.Data(); dErr == nil {
							strtab = data
						}
					}
					ef.Close()
				}
			}
			if strtab != nil {
				for _, off := range neededOffs {
					meta.Needed = append(meta.Needed, readCString(strtab, off))
				}
				for _, off := range rpathOffs {
					meta.RPaths = append(meta.RPaths, readCString(strtab, off))
				}
				for _, off := range runpathOffs {
					meta.RunPaths = append(meta.RunPaths, readCString(strtab, off))
				}
			}
		}
	}

	return meta, nil
}

func readCString(buf []byte, offset uint64) string {
	if offset >= uint64(len(buf)) {
		return ""
	}
	sub := buf[offset:]
	if idx := bytes.IndexByte(sub, 0); idx >= 0 {
		return string(sub[:idx])
	}
	return string(sub)
}

// DecodeAArch64LSE decodes a single 32-bit little-endian AArch64 instruction word
// and reports whether it is an ARMv8.1+ LSE atomic instruction (LDADD/LDCLR/LDEOR/
// LDSET/LDSMAX/LDSMIN/LDUMAX/LDUMIN/ST*/SWP/CAS/CASP), returning its mnemonic.
func DecodeAArch64LSE(insn uint32) (string, bool) {
	sz := (insn >> 30) & 0x3
	sizeSuffix := ""
	switch sz {
	case 0:
		sizeSuffix = "b"
	case 1:
		sizeSuffix = "h"
	}

	// Pattern 1: Atomic memory operations (LDADD..LDUMIN, STADD..STUMIN, SWP)
	// size[31:30] 111000 A[23] R[22] 1 Rs[20:16] o3[15] opc[14:12] 00 Rn[9:5] Rt[4:0]
	if ((insn>>24)&0x3F) == 0x38 && ((insn>>21)&1) == 1 && ((insn>>10)&0x3) == 0 {
		opBits := (insn >> 12) & 0xF
		if opBits <= 8 {
			aBit := (insn >> 23) & 1
			rBit := (insn >> 22) & 1
			rt := insn & 0x1F
			order := ""
			if aBit == 1 && rBit == 1 {
				order = "al"
			} else if aBit == 1 {
				order = "a"
			} else if rBit == 1 {
				order = "l"
			}
			var base string
			if opBits == 8 {
				base = "swp"
			} else {
				ops := [8]string{"add", "clr", "eor", "set", "smax", "smin", "umax", "umin"}
				if rt == 31 && aBit == 0 {
					base = "st" + ops[opBits]
				} else {
					base = "ld" + ops[opBits]
				}
			}
			return base + order + sizeSuffix, true
		}
	}

	// Pattern 2: Compare and Swap (CAS, CASA, CASL, CASAL, CASB/CASH variants)
	// size[31:30] 001000 1 L[22] 1 Rs[20:16] o0[15] 11111[14:10] Rn[9:5] Rt[4:0]
	if ((insn>>24)&0x3F) == 0x08 && ((insn>>23)&1) == 1 && ((insn>>21)&1) == 1 && ((insn>>10)&0x1F) == 0x1F {
		lBit := (insn >> 22) & 1
		o0Bit := (insn >> 15) & 1
		order := ""
		if lBit == 1 && o0Bit == 1 {
			order = "al"
		} else if lBit == 1 {
			order = "a"
		} else if o0Bit == 1 {
			order = "l"
		}
		return "cas" + order + sizeSuffix, true
	}

	// Pattern 3: Compare and Swap Pair (CASP, CASPA, CASPL, CASPAL)
	// 0 sz[30] 001000 0 L[22] 1 Rs[20:16] o0[15] 11111[14:10] Rn[9:5] Rt[4:0]
	// Note bit 31 MUST be 0 (bit 31 == 1 is ARMv8.0 LDXP/STXP).
	if (insn>>31) == 0 && ((insn>>24)&0x3F) == 0x08 && ((insn>>23)&1) == 0 && ((insn>>21)&1) == 1 && ((insn>>10)&0x1F) == 0x1F {
		lBit := (insn >> 22) & 1
		o0Bit := (insn >> 15) & 1
		order := ""
		if lBit == 1 && o0Bit == 1 {
			order = "al"
		} else if lBit == 1 {
			order = "a"
		} else if o0Bit == 1 {
			order = "l"
		}
		return "casp" + order, true
	}

	return "", false
}

// FindObjdumpBin discovers llvm-objdump / aarch64-linux-gnu-objdump / objdump.
func FindObjdumpBin(ndkToolchainBin string) string {
	exeSuffix := ""
	if runtime.GOOS == "windows" {
		exeSuffix = ".exe"
	}
	if ndkToolchainBin != "" {
		cand := filepath.Join(ndkToolchainBin, "llvm-objdump"+exeSuffix)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	for _, name := range []string{"llvm-objdump", "aarch64-linux-gnu-objdump", "objdump"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// ScanAArch64LSE scans an ELF binary for ARMv8.1+ LSE atomic instructions.
// Uses objdumpBin when provided and capable of disassembling AArch64, falling back
// seamlessly to the pure-Go AArch64 instruction decoder when objdump is absent or
// returns 0 disassembled instructions.
func ScanAArch64LSE(path string, objdumpBin string) (int, []string, error) {
	if objdumpBin != "" {
		cmd := exec.Command(objdumpBin, "-d", "--no-show-raw-insn", path)
		out, err := cmd.Output()
		if err == nil {
			insns := 0
			var hits []string
			scanner := bufio.NewScanner(bytes.NewReader(out))
			scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" {
					continue
				}
				fields := strings.Fields(line)
				if len(fields) < 2 || !hexAddrColRe.MatchString(fields[0]) {
					continue
				}
				insns++
				mnemonic := strings.ToLower(fields[1])
				if lseMnemonicRe.MatchString(mnemonic) {
					if len(hits) < 10 {
						hits = append(hits, line)
					}
				}
			}
			if insns > 0 {
				return insns, hits, nil
			}
		}
	}
	return ScanAArch64LSENative(path)
}

type mappingRange struct {
	addr   uint64
	isData bool
}

// ScanAArch64LSENative disassembles executable AArch64 code ranges directly in pure Go
// without requiring llvm-objdump or binutils objdump.
func ScanAArch64LSENative(path string) (int, []string, error) {
	ef, err := elf.Open(path)
	if err == nil {
		defer ef.Close()
		if ef.Machine != elf.EM_AARCH64 {
			return 0, nil, fmt.Errorf("%s is not an AArch64 ELF (machine=%v)", path, ef.Machine)
		}

		// Collect ARM ELF mapping symbols ($x / $d) per section when .symtab exists
		// so literal pools inside .text are not misclassified as instructions.
		sectionMaps := make(map[elf.SectionIndex][]mappingRange)
		if syms, sErr := ef.Symbols(); sErr == nil {
			for _, sym := range syms {
				if sym.Name == "$x" || strings.HasPrefix(sym.Name, "$x.") {
					sectionMaps[sym.Section] = append(sectionMaps[sym.Section], mappingRange{addr: sym.Value, isData: false})
				} else if sym.Name == "$d" || strings.HasPrefix(sym.Name, "$d.") {
					sectionMaps[sym.Section] = append(sectionMaps[sym.Section], mappingRange{addr: sym.Value, isData: true})
				}
			}
			for secIdx := range sectionMaps {
				sort.SliceStable(sectionMaps[secIdx], func(i, j int) bool {
					return sectionMaps[secIdx][i].addr < sectionMaps[secIdx][j].addr
				})
			}
		}

		insns := 0
		var hits []string
		foundExecSection := false
		for idx, sec := range ef.Sections {
			if sec.Type != elf.SHT_PROGBITS || (sec.Flags&elf.SHF_EXECINSTR) == 0 || sec.Size < 4 {
				continue
			}
			foundExecSection = true
			data, dErr := sec.Data()
			if dErr != nil {
				return 0, nil, fmt.Errorf("read executable section %s: %w", sec.Name, dErr)
			}
			mRanges := sectionMaps[elf.SectionIndex(idx)]
			rIdx := 0
			inData := false
			for off := 0; off+4 <= len(data); off += 4 {
				pc := sec.Addr + uint64(off)
				for rIdx < len(mRanges) && mRanges[rIdx].addr <= pc {
					inData = mRanges[rIdx].isData
					rIdx++
				}
				if inData {
					continue
				}
				word := binary.LittleEndian.Uint32(data[off : off+4])
				insns++
				if mnem, isLSE := DecodeAArch64LSE(word); isLSE {
					if len(hits) < 10 {
						hits = append(hits, fmt.Sprintf("%x:\t%s\t(0x%08x)", pc, mnem, word))
					}
				}
			}
		}
		if foundExecSection {
			return insns, hits, nil
		}
	}

	// Fallback for stripped/sectionless ELFs: scan PF_X PT_LOAD segments directly.
	f, openErr := os.Open(path)
	if openErr != nil {
		return 0, nil, openErr
	}
	defer f.Close()

	st, stErr := f.Stat()
	if stErr != nil {
		return 0, nil, stErr
	}
	fileSize := uint64(st.Size())

	var ident [64]byte
	if _, rErr := io.ReadFull(f, ident[:]); rErr != nil {
		return 0, nil, rErr
	}
	if ident[0] != 0x7f || ident[1] != 'E' || ident[2] != 'L' || ident[3] != 'F' {
		return 0, nil, fmt.Errorf("not an ELF file: %s", path)
	}
	if ident[4] != 2 || ident[5] != 1 {
		return 0, nil, fmt.Errorf("unsupported ELF class/endianness (need ELF64 LE): %s", path)
	}
	if binary.LittleEndian.Uint16(ident[18:20]) != elfMachineAArch64 {
		return 0, nil, fmt.Errorf("%s is not an AArch64 ELF", path)
	}
	phoff := binary.LittleEndian.Uint64(ident[32:40])
	phentsize := binary.LittleEndian.Uint16(ident[54:56])
	phnum := binary.LittleEndian.Uint16(ident[56:58])
	if phoff == 0 || phoff > fileSize || phnum == 0 || phentsize < 56 {
		return 0, nil, fmt.Errorf("no usable program header table: %s", path)
	}
	tableLen := uint64(phentsize) * uint64(phnum)
	if tableLen > 16*1024*1024 || tableLen > fileSize-phoff {
		return 0, nil, fmt.Errorf("program header table out of bounds: %s", path)
	}
	table := make([]byte, tableLen)
	if _, rErr := f.ReadAt(table, int64(phoff)); rErr != nil {
		return 0, nil, rErr
	}

	insns := 0
	var hits []string
	for i := 0; i < int(phnum); i++ {
		off := i * int(phentsize)
		pType := binary.LittleEndian.Uint32(table[off : off+4])
		pFlags := binary.LittleEndian.Uint32(table[off+4 : off+8])
		if pType != elfPTLoad || (pFlags&elfPFX) == 0 {
			continue
		}
		pOffset := binary.LittleEndian.Uint64(table[off+8 : off+16])
		pVaddr := binary.LittleEndian.Uint64(table[off+16 : off+24])
		pFilesz := binary.LittleEndian.Uint64(table[off+32 : off+40])
		if pOffset > fileSize || pFilesz > fileSize-pOffset {
			return 0, nil, fmt.Errorf("PT_LOAD segment out of file bounds in %s", path)
		}
		// Skip ELF header + phdr table if segment starts at file offset 0.
		startDelta := uint64(0)
		if pOffset == 0 && pFilesz > phoff+uint64(len(table)) {
			startDelta = (phoff + uint64(len(table)) + 3) &^ uint64(3)
		}
		if startDelta >= pFilesz {
			continue
		}
		segLen := pFilesz - startDelta
		if segLen > 512*1024*1024 {
			return 0, nil, fmt.Errorf("PT_LOAD executable segment unreasonably large (%d bytes) in %s", segLen, path)
		}
		segBuf := make([]byte, segLen)
		if _, rErr := f.ReadAt(segBuf, int64(pOffset+startDelta)); rErr != nil {
			return 0, nil, rErr
		}
		for pos := 0; pos+4 <= len(segBuf); pos += 4 {
			word := binary.LittleEndian.Uint32(segBuf[pos : pos+4])
			insns++
			if mnem, isLSE := DecodeAArch64LSE(word); isLSE {
				if len(hits) < 10 {
					hits = append(hits, fmt.Sprintf("%x:\t%s\t(0x%08x)", pVaddr+startDelta+uint64(pos), mnem, word))
				}
			}
		}
	}
	return insns, hits, nil
}

// VerifyELFArtifact verifies all ELF hygiene invariants for a single shipped binary
// according to its ELFClass, returning a list of violation messages (empty if valid).
func VerifyELFArtifact(path string, class ELFClass, objdumpBin string) []string {
	name := filepath.Base(path)
	var alignReq uint64
	switch class {
	case ELFClassRust:
		alignReq = RustELFAlignment
	case ELFClassGlibc, ELFClassLseCompat:
		alignReq = GlibcELFAlignment
	case ELFClassGo:
		alignReq = GoELFAlignment
	default:
		return []string{fmt.Sprintf("unknown artifact class %q for %s", class, name)}
	}

	meta, err := ParseELFMetadata(path)
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", name, err)}
	}

	var failures []string

	// 1. Class-specific DT_NEEDED hygiene.
	var badDeps []string
	switch class {
	case ELFClassRust:
		for _, dep := range meta.Needed {
			if !rustAllowedNeeded[dep] {
				badDeps = append(badDeps, dep)
			}
		}
	case ELFClassGlibc:
		for _, dep := range meta.Needed {
			if !glibcAllowedNeeded[dep] {
				badDeps = append(badDeps, dep)
			}
		}
	case ELFClassLseCompat:
		for _, dep := range meta.Needed {
			if !lseCompatAllowedNeeded[dep] {
				badDeps = append(badDeps, dep)
			}
		}
	case ELFClassGo:
		badDeps = append(badDeps, meta.Needed...)
	}
	if len(badDeps) > 0 {
		failures = append(failures, fmt.Sprintf("Unexpected shared library dependency in %s (%s class): %s", name, class, strings.Join(badDeps, ", ")))
	}

	// 2. Zero DT_RPATH / DT_RUNPATH.
	if len(meta.RPaths) > 0 || len(meta.RunPaths) > 0 {
		all := append(append([]string(nil), meta.RPaths...), meta.RunPaths...)
		failures = append(failures, fmt.Sprintf("%s carries RPATH/RUNPATH (must be none): %s", name, strings.Join(all, ", ")))
	}

	// 3. Zero ARMv8.1+ LSE atomics for rust and lse-compat classes.
	// ELFClassGlibc is emulated by liblse_compat.so; ELFClassGo (GOARM64=v8.0) compiles
	// runtime-dispatched LSE fast paths guarded by cpu.ARM64.HasATOMICS (HWCAP_ATOMICS),
	// so static disassembly sees casal/ldaddal that ARMv8.0-A CPUs never execute.
	if class == ELFClassRust || class == ELFClassLseCompat {
		insnCount, hits, scanErr := ScanAArch64LSE(path, objdumpBin)
		if scanErr != nil {
			failures = append(failures, fmt.Sprintf("%s LSE scan failed: %v", name, scanErr))
		} else if insnCount == 0 {
			failures = append(failures, fmt.Sprintf("%s produced 0 disassembled instructions (wrong-architecture binary or objdump?)", name))
		} else if len(hits) > 0 {
			limit := len(hits)
			if limit > 5 {
				limit = 5
			}
			failures = append(failures, fmt.Sprintf("%s contains ARMv8.1+ LSE atomic instruction(s) (SIGILL on ARMv8.0-A): %s", name, strings.Join(hits[:limit], "; ")))
		}
	}

	// 4. Per-class PT_LOAD alignment.
	if len(meta.LoadAligns) == 0 {
		failures = append(failures, fmt.Sprintf("%s (%s) has no PT_LOAD segment(s)", name, class))
	} else {
		var badAligns []string
		for _, a := range meta.LoadAligns {
			if a == 0 || a%alignReq != 0 {
				badAligns = append(badAligns, fmt.Sprintf("0x%x is not a multiple of 0x%x", a, alignReq))
			}
		}
		if len(badAligns) > 0 {
			failures = append(failures, fmt.Sprintf("%s (%s) has non-0x%x aligned PT_LOAD segment(s): %s", name, class, alignReq, strings.Join(badAligns, ", ")))
		}
	}

	// 5. PT_GNU_STACK non-executable (required for rust, glibc, lse-compat; checked if present for static Go).
	if class != ELFClassGo {
		if !meta.HasGNUStack {
			failures = append(failures, fmt.Sprintf("%s has no PT_GNU_STACK segment", name))
		} else if meta.GNUStackExec {
			failures = append(failures, fmt.Sprintf("%s has an executable stack (PT_GNU_STACK is RWE)", name))
		}
	} else if meta.HasGNUStack && meta.GNUStackExec {
		failures = append(failures, fmt.Sprintf("%s has an executable stack (PT_GNU_STACK is RWE)", name))
	}

	// 6. PT_GNU_RELRO required for dynamic classes (rust, glibc, lse-compat).
	if class != ELFClassGo && !meta.HasGNURelro {
		failures = append(failures, fmt.Sprintf("%s has no PT_GNU_RELRO segment (full RELRO required)", name))
	}

	// 7. BIND_NOW required for rust class.
	if class == ELFClassRust && !meta.HasBindNow {
		failures = append(failures, fmt.Sprintf("%s was not linked with -z now (BIND_NOW missing)", name))
	}

	return failures
}
