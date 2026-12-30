package builder

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// DefaultAlignment is the standard Android 4-byte ZIP entry alignment.
	DefaultAlignment = 4
	// SoAlignment is the Android 15+ 16 KiB (16384 byte) page alignment required
	// for stored uncompressed .so shared libraries.
	SoAlignment = 16384

	zipSigLFH  uint32 = 0x04034b50
	zipSigCDH  uint32 = 0x02014b50
	zipSigEOCD uint32 = 0x06054b50

	zipFlagDataDescriptor uint16 = 0x0008
	androidAlignExtraID   uint16 = 0xd9d5
)

type zipCDEntry struct {
	createVersion  uint16
	extractVersion uint16
	flags          uint16
	method         uint16
	modTime        uint16
	modDate        uint16
	crc32          uint32
	compSize       uint32
	uncompSize     uint32
	internalAttr   uint16
	externalAttr   uint32
	headerOffset   uint32
	name           []byte
	extra          []byte
	comment        []byte
}

func readZipCentralDirectory(f *os.File) ([]zipCDEntry, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fileSize := info.Size()
	if fileSize < 22 {
		return nil, errors.New("not a valid zip file: file smaller than EOCD")
	}

	maxSearch := int64(22 + 65535)
	if fileSize < maxSearch {
		maxSearch = fileSize
	}
	tailStart := fileSize - maxSearch
	tail := make([]byte, maxSearch)
	if _, err := f.ReadAt(tail, tailStart); err != nil {
		return nil, fmt.Errorf("read EOCD tail: %w", err)
	}

	eocdIdx := -1
	for i := len(tail) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(tail[i:i+4]) != zipSigEOCD {
			continue
		}
		commentLen := int(binary.LittleEndian.Uint16(tail[i+20 : i+22]))
		if i+22+commentLen == len(tail) {
			eocdIdx = i
			break
		}
	}
	if eocdIdx < 0 {
		return nil, errors.New("not a valid zip file: EOCD signature not found")
	}

	eocd := tail[eocdIdx : eocdIdx+22]
	totalEntriesRaw := binary.LittleEndian.Uint16(eocd[10:12])
	cdSizeRaw := binary.LittleEndian.Uint32(eocd[12:16])
	cdOffsetRaw := binary.LittleEndian.Uint32(eocd[16:20])
	if totalEntriesRaw == 0xFFFF || cdSizeRaw == 0xFFFFFFFF || cdOffsetRaw == 0xFFFFFFFF {
		return nil, errors.New("ZIP64 archives are not supported by pure-Go aligner")
	}
	totalEntries := int(totalEntriesRaw)
	cdSize := int64(cdSizeRaw)
	cdOffset := int64(cdOffsetRaw)
	eocdFilePos := tailStart + int64(eocdIdx)

	if cdOffset < 0 || cdSize < 0 || cdOffset+cdSize > eocdFilePos {
		return nil, fmt.Errorf("corrupt central directory bounds (offset=%d size=%d eocd=%d)", cdOffset, cdSize, eocdFilePos)
	}

	cdBuf := make([]byte, cdSize)
	if _, err := f.ReadAt(cdBuf, cdOffset); err != nil {
		return nil, fmt.Errorf("read central directory: %w", err)
	}

	entries := make([]zipCDEntry, 0, totalEntries)
	pos := 0
	for len(entries) < totalEntries {
		if pos+46 > len(cdBuf) {
			return nil, fmt.Errorf("truncated central directory at entry %d", len(entries))
		}
		sig := binary.LittleEndian.Uint32(cdBuf[pos : pos+4])
		if sig != zipSigCDH {
			return nil, fmt.Errorf("invalid central directory signature %#x at entry %d", sig, len(entries))
		}
		nameLen := int(binary.LittleEndian.Uint16(cdBuf[pos+28 : pos+30]))
		extraLen := int(binary.LittleEndian.Uint16(cdBuf[pos+30 : pos+32]))
		commentLen := int(binary.LittleEndian.Uint16(cdBuf[pos+32 : pos+34]))
		entryEnd := pos + 46 + nameLen + extraLen + commentLen
		if entryEnd > len(cdBuf) {
			return nil, fmt.Errorf("truncated central directory variable fields at entry %d", len(entries))
		}

		e := zipCDEntry{
			createVersion:  binary.LittleEndian.Uint16(cdBuf[pos+4 : pos+6]),
			extractVersion: binary.LittleEndian.Uint16(cdBuf[pos+6 : pos+8]),
			flags:          binary.LittleEndian.Uint16(cdBuf[pos+8 : pos+10]),
			method:         binary.LittleEndian.Uint16(cdBuf[pos+10 : pos+12]),
			modTime:        binary.LittleEndian.Uint16(cdBuf[pos+12 : pos+14]),
			modDate:        binary.LittleEndian.Uint16(cdBuf[pos+14 : pos+16]),
			crc32:          binary.LittleEndian.Uint32(cdBuf[pos+16 : pos+20]),
			compSize:       binary.LittleEndian.Uint32(cdBuf[pos+20 : pos+24]),
			uncompSize:     binary.LittleEndian.Uint32(cdBuf[pos+24 : pos+28]),
			internalAttr:   binary.LittleEndian.Uint16(cdBuf[pos+36 : pos+38]),
			externalAttr:   binary.LittleEndian.Uint32(cdBuf[pos+38 : pos+42]),
			headerOffset:   binary.LittleEndian.Uint32(cdBuf[pos+42 : pos+46]),
			name:           append([]byte(nil), cdBuf[pos+46:pos+46+nameLen]...),
			extra:          append([]byte(nil), cdBuf[pos+46+nameLen:pos+46+nameLen+extraLen]...),
			comment:        append([]byte(nil), cdBuf[pos+46+nameLen+extraLen:entryEnd]...),
		}
		if e.compSize == 0xFFFFFFFF || e.uncompSize == 0xFFFFFFFF || e.headerOffset == 0xFFFFFFFF {
			return nil, fmt.Errorf("ZIP64 entry %q is not supported by pure-Go aligner", string(e.name))
		}
		entries = append(entries, e)
		pos = entryEnd
	}
	return entries, nil
}

// VerifyAlignment proves the alignment of every stored (uncompressed) entry in
// apkPath by re-reading each Local File Header directly from disk.
// Stored .so entries must start on a SoAlignment (16384) boundary; all other
// stored entries must start on `alignment`.
func VerifyAlignment(apkPath string, alignment int) (bool, []string) {
	if alignment <= 0 {
		alignment = DefaultAlignment
	}
	var problems []string
	f, err := os.Open(apkPath)
	if err != nil {
		return false, []string{fmt.Sprintf("cannot inspect %s: %v", apkPath, err)}
	}
	defer f.Close()

	entries, err := readZipCentralDirectory(f)
	if err != nil {
		return false, []string{fmt.Sprintf("cannot inspect %s: %v", apkPath, err)}
	}

	var hdr [30]byte
	for _, e := range entries {
		if e.method != 0 {
			continue
		}
		name := string(e.name)
		off := int64(e.headerOffset)
		n, readErr := f.ReadAt(hdr[:], off)
		if readErr != nil || n < 30 {
			problems = append(problems, fmt.Sprintf("%s: truncated local header", name))
			continue
		}
		sig := binary.LittleEndian.Uint32(hdr[0:4])
		if sig != zipSigLFH {
			problems = append(problems, fmt.Sprintf("%s: invalid local header signature %#x", name, sig))
			continue
		}
		nlen := int64(binary.LittleEndian.Uint16(hdr[26:28]))
		elen := int64(binary.LittleEndian.Uint16(hdr[28:30]))
		dataOffset := off + 30 + nlen + elen
		required := int64(alignment)
		if strings.HasSuffix(name, ".so") {
			required = SoAlignment
		}
		if dataOffset%required != 0 {
			problems = append(problems, fmt.Sprintf("%s: data offset %d not aligned to %d bytes", name, dataOffset, required))
		}
	}
	return len(problems) == 0, problems
}

// AlignWithBinary attempts alignment via the system `zipalign` binary, requesting
// 16 KiB pages for .so entries (-P 16, in KiB) and falling back to -p for older builds.
func AlignWithBinary(inAPK, outAPK string, alignment int) bool {
	if alignment <= 0 {
		alignment = DefaultAlignment
	}
	zipalignBin, err := exec.LookPath("zipalign")
	if err != nil {
		return false
	}
	pageSizeKB := SoAlignment / 1024
	if pageSizeKB <= 0 {
		pageSizeKB = 16
	}
	cmd := exec.Command(zipalignBin, "-f", "-p", "-P", strconv.Itoa(pageSizeKB), strconv.Itoa(alignment), inAPK, outAPK)
	if err := cmd.Run(); err == nil {
		return true
	}
	fallback := exec.Command(zipalignBin, "-f", "-p", strconv.Itoa(alignment), inAPK, outAPK)
	return fallback.Run() == nil
}

// AlignNative performs pure-Go Android ZIP alignment without external tools.
// Stored entries are padded with the Android 0xd9d5 extra header so uncompressed
// data starts on a multiple of 16384 bytes (.so) or `alignment` bytes (others).
// Raw payloads are copied directly without decompression, bit-3 Data Descriptor
// entries are resolved using Central Directory sizes with bit-3 cleared in the
// output, and the written archive is proven fail-closed via VerifyAlignment.
func AlignNative(inAPK, outAPK string, alignment int) error {
	if alignment <= 0 {
		alignment = DefaultAlignment
	}
	fin, err := os.Open(inAPK)
	if err != nil {
		return fmt.Errorf("open input apk %s: %w", inAPK, err)
	}

	inInfo, err := fin.Stat()
	if err != nil {
		fin.Close()
		return fmt.Errorf("stat input apk %s: %w", inAPK, err)
	}
	inSize := inInfo.Size()

	entries, err := readZipCentralDirectory(fin)
	if err != nil {
		fin.Close()
		return fmt.Errorf("parse input apk %s: %w", inAPK, err)
	}

	if err := os.MkdirAll(filepath.Dir(outAPK), 0o755); err != nil {
		fin.Close()
		return fmt.Errorf("create output dir: %w", err)
	}

	fout, err := os.CreateTemp(filepath.Dir(outAPK), ".align_tmp_*")
	if err != nil {
		fin.Close()
		return fmt.Errorf("create temp aligned apk in %s: %w", filepath.Dir(outAPK), err)
	}
	tmpOut := fout.Name()

	cleanupOnErr := func(retErr error) error {
		fout.Close()
		fin.Close()
		_ = os.Remove(tmpOut)
		return retErr
	}

	type writtenCD struct {
		entry       zipCDEntry
		outFlags    uint16
		extra       []byte
		localOffset uint32
	}

	written := make([]writtenCD, 0, len(entries))
	var outPos int64
	copyBuf := make([]byte, 65536)
	var lfhHdr [30]byte

	for _, e := range entries {
		name := string(e.name)
		if n, rErr := fin.ReadAt(lfhHdr[:], int64(e.headerOffset)); rErr != nil || n < 30 {
			return cleanupOnErr(fmt.Errorf("corrupt local header at offset %d for %s", e.headerOffset, name))
		}
		sig := binary.LittleEndian.Uint32(lfhHdr[0:4])
		if sig != zipSigLFH {
			return cleanupOnErr(fmt.Errorf("invalid local header signature at offset %d: %#x", e.headerOffset, sig))
		}
		lfhNameLen := int64(binary.LittleEndian.Uint16(lfhHdr[26:28]))
		lfhExtraLen := int64(binary.LittleEndian.Uint16(lfhHdr[28:30]))
		payloadOffset := int64(e.headerOffset) + 30 + lfhNameLen + lfhExtraLen
		if payloadOffset < 0 || payloadOffset > inSize || int64(e.compSize) > inSize-payloadOffset {
			return cleanupOnErr(fmt.Errorf("entry %s payload out of bounds (offset=%d size=%d file=%d)", name, payloadOffset, e.compSize, inSize))
		}

		entryAlign := int64(alignment)
		if e.method == 0 && strings.HasSuffix(name, ".so") {
			entryAlign = SoAlignment
		}

		if outPos > 0xFFFFFFFF {
			return cleanupOnErr(fmt.Errorf("archive exceeds 32-bit ZIP offset limit at %s", name))
		}
		localHeaderOffset := outPos

		extra := make([]byte, len(e.extra))
		copy(extra, e.extra)

		if e.method == 0 {
			currentDataPos := localHeaderOffset + 30 + int64(len(e.name)) + int64(len(extra))
			rem := currentDataPos % entryAlign
			if rem != 0 {
				padLen := entryAlign - rem
				if padLen < 4 {
					padLen += entryAlign
				}
				padDataLen := padLen - 4
				if padDataLen < 0 || padDataLen > 0xFFFF {
					return cleanupOnErr(fmt.Errorf("alignment padding %d exceeds 16-bit extra field limit for %s", padDataLen, name))
				}
				padBlock := make([]byte, padLen)
				binary.LittleEndian.PutUint16(padBlock[0:2], androidAlignExtraID)
				binary.LittleEndian.PutUint16(padBlock[2:4], uint16(padDataLen))
				extra = append(extra, padBlock...)
			}
		}

		if len(e.name) > 0xFFFF || len(e.comment) > 0xFFFF || len(extra) > 0xFFFF {
			return cleanupOnErr(fmt.Errorf("header variable field exceeds 65535 bytes for %s", name))
		}

		outFlags := e.flags &^ zipFlagDataDescriptor

		var outLFH [30]byte
		binary.LittleEndian.PutUint32(outLFH[0:4], zipSigLFH)
		binary.LittleEndian.PutUint16(outLFH[4:6], e.extractVersion)
		binary.LittleEndian.PutUint16(outLFH[6:8], outFlags)
		binary.LittleEndian.PutUint16(outLFH[8:10], e.method)
		binary.LittleEndian.PutUint16(outLFH[10:12], e.modTime)
		binary.LittleEndian.PutUint16(outLFH[12:14], e.modDate)
		binary.LittleEndian.PutUint32(outLFH[14:18], e.crc32)
		binary.LittleEndian.PutUint32(outLFH[18:22], e.compSize)
		binary.LittleEndian.PutUint32(outLFH[22:26], e.uncompSize)
		binary.LittleEndian.PutUint16(outLFH[26:28], uint16(len(e.name)))
		binary.LittleEndian.PutUint16(outLFH[28:30], uint16(len(extra)))

		if _, err := fout.Write(outLFH[:]); err != nil {
			return cleanupOnErr(err)
		}
		if _, err := fout.Write(e.name); err != nil {
			return cleanupOnErr(err)
		}
		if len(extra) > 0 {
			if _, err := fout.Write(extra); err != nil {
				return cleanupOnErr(err)
			}
		}
		outPos += 30 + int64(len(e.name)) + int64(len(extra))

		// Copy raw payload using Central Directory compressed size so bit-3 Data
		// Descriptor entries (where LFH csize == 0) copy without truncation.
		bytesLeft := int64(e.compSize)
		readAtPos := payloadOffset
		for bytesLeft > 0 {
			chunkLen := int64(len(copyBuf))
			if bytesLeft < chunkLen {
				chunkLen = bytesLeft
			}
			n, rErr := fin.ReadAt(copyBuf[:chunkLen], readAtPos)
			if n > 0 {
				if _, wErr := fout.Write(copyBuf[:n]); wErr != nil {
					return cleanupOnErr(wErr)
				}
				readAtPos += int64(n)
				outPos += int64(n)
				bytesLeft -= int64(n)
			}
			if rErr != nil {
				if errors.Is(rErr, io.EOF) && bytesLeft == 0 {
					break
				}
				return cleanupOnErr(fmt.Errorf("unexpected EOF while reading %s: %w", name, rErr))
			}
		}

		written = append(written, writtenCD{
			entry:       e,
			outFlags:    outFlags,
			extra:       extra,
			localOffset: uint32(localHeaderOffset),
		})
	}

	if outPos > 0xFFFFFFFF {
		return cleanupOnErr(errors.New("central directory offset exceeds 32-bit ZIP limit"))
	}
	cdStart := outPos
	var cdHdr [46]byte
	for _, w := range written {
		binary.LittleEndian.PutUint32(cdHdr[0:4], zipSigCDH)
		binary.LittleEndian.PutUint16(cdHdr[4:6], w.entry.createVersion)
		binary.LittleEndian.PutUint16(cdHdr[6:8], w.entry.extractVersion)
		binary.LittleEndian.PutUint16(cdHdr[8:10], w.outFlags)
		binary.LittleEndian.PutUint16(cdHdr[10:12], w.entry.method)
		binary.LittleEndian.PutUint16(cdHdr[12:14], w.entry.modTime)
		binary.LittleEndian.PutUint16(cdHdr[14:16], w.entry.modDate)
		binary.LittleEndian.PutUint32(cdHdr[16:20], w.entry.crc32)
		binary.LittleEndian.PutUint32(cdHdr[20:24], w.entry.compSize)
		binary.LittleEndian.PutUint32(cdHdr[24:28], w.entry.uncompSize)
		binary.LittleEndian.PutUint16(cdHdr[28:30], uint16(len(w.entry.name)))
		binary.LittleEndian.PutUint16(cdHdr[30:32], uint16(len(w.extra)))
		binary.LittleEndian.PutUint16(cdHdr[32:34], uint16(len(w.entry.comment)))
		binary.LittleEndian.PutUint16(cdHdr[34:36], 0)
		binary.LittleEndian.PutUint16(cdHdr[36:38], w.entry.internalAttr)
		binary.LittleEndian.PutUint32(cdHdr[38:42], w.entry.externalAttr)
		binary.LittleEndian.PutUint32(cdHdr[42:46], w.localOffset)

		if _, err := fout.Write(cdHdr[:]); err != nil {
			return cleanupOnErr(err)
		}
		if _, err := fout.Write(w.entry.name); err != nil {
			return cleanupOnErr(err)
		}
		if len(w.extra) > 0 {
			if _, err := fout.Write(w.extra); err != nil {
				return cleanupOnErr(err)
			}
		}
		if len(w.entry.comment) > 0 {
			if _, err := fout.Write(w.entry.comment); err != nil {
				return cleanupOnErr(err)
			}
		}
		outPos += 46 + int64(len(w.entry.name)) + int64(len(w.extra)) + int64(len(w.entry.comment))
	}

	cdSize := outPos - cdStart
	if len(written) > 0xFFFF || cdSize > 0xFFFFFFFF {
		return cleanupOnErr(errors.New("central directory exceeds 32-bit ZIP limits"))
	}

	var eocd [22]byte
	binary.LittleEndian.PutUint32(eocd[0:4], zipSigEOCD)
	binary.LittleEndian.PutUint16(eocd[4:6], 0)
	binary.LittleEndian.PutUint16(eocd[6:8], 0)
	binary.LittleEndian.PutUint16(eocd[8:10], uint16(len(written)))
	binary.LittleEndian.PutUint16(eocd[10:12], uint16(len(written)))
	binary.LittleEndian.PutUint32(eocd[12:16], uint32(cdSize))
	binary.LittleEndian.PutUint32(eocd[16:20], uint32(cdStart))
	binary.LittleEndian.PutUint16(eocd[20:22], 0)
	if _, err := fout.Write(eocd[:]); err != nil {
		return cleanupOnErr(err)
	}

	if err := fout.Close(); err != nil {
		fin.Close()
		_ = os.Remove(tmpOut)
		return err
	}
	fin.Close()

	if err := os.Rename(tmpOut, outAPK); err != nil {
		_ = os.Remove(tmpOut)
		return fmt.Errorf("finalize aligned apk %s: %w", outAPK, err)
	}

	ok, problems := VerifyAlignment(outAPK, alignment)
	if !ok {
		limit := len(problems)
		if limit > 10 {
			limit = 10
		}
		return fmt.Errorf("alignment proof failed for %s:\n  %s", outAPK, strings.Join(problems[:limit], "\n  "))
	}
	return nil
}

// AlignAPK aligns inAPK -> outAPK using the system zipalign fast path when
// available, proving alignment fail-closed and falling back to AlignNative if
// zipalign is unavailable or fails the 16 KiB .so alignment proof.
func AlignAPK(inAPK, outAPK string, alignment int) error {
	if alignment <= 0 {
		alignment = DefaultAlignment
	}
	if _, err := os.Stat(inAPK); err != nil {
		return fmt.Errorf("input file %s not found: %w", inAPK, err)
	}

	if AlignWithBinary(inAPK, outAPK, alignment) {
		ok, problems := VerifyAlignment(outAPK, alignment)
		if ok {
			fmt.Printf("[OK] ZipAligned using binary: %s\n", outAPK)
			return nil
		}
		fmt.Fprintln(os.Stderr, "[WARN] zipalign output failed alignment proof; re-aligning in Go:")
		limit := len(problems)
		if limit > 5 {
			limit = 5
		}
		for _, p := range problems[:limit] {
			fmt.Fprintf(os.Stderr, "[WARN]   %s\n", p)
		}
		if err := AlignNative(inAPK, outAPK, alignment); err != nil {
			return fmt.Errorf("could not prove 16 KiB .so alignment for %s: %w", outAPK, err)
		}
		fmt.Printf("[OK] ZipAligned using native Go aligner: %s\n", outAPK)
		return nil
	}

	if err := AlignNative(inAPK, outAPK, alignment); err != nil {
		return fmt.Errorf("ZipAlign failed for %s (alignment not proven): %w", outAPK, err)
	}
	fmt.Printf("[OK] ZipAligned using native Go aligner (zipalign unavailable): %s\n", outAPK)
	return nil
}
