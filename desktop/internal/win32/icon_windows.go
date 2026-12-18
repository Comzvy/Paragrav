//go:build windows

package win32

import (
	"encoding/binary"
	"unsafe"
)

type icoEntry struct {
	width    int
	height   int
	bitCount int
	size     uint32
	offset   uint32
}

// selectBestICOEntry parses a standard Windows .ico file header and selects
// the entry best matching targetSize (preferring >= targetSize and highest color
// depth, or the largest available entry otherwise).
func selectBestICOEntry(icoBytes []byte, targetSize int) (icoEntry, bool) {
	if len(icoBytes) < 6 {
		return icoEntry{}, false
	}
	reserved := binary.LittleEndian.Uint16(icoBytes[0:2])
	imgType := binary.LittleEndian.Uint16(icoBytes[2:4])
	count := int(binary.LittleEndian.Uint16(icoBytes[4:6]))
	if reserved != 0 || imgType != 1 || count <= 0 {
		return icoEntry{}, false
	}
	if len(icoBytes) < 6+count*16 {
		return icoEntry{}, false
	}

	if targetSize <= 0 {
		targetSize = 32
	}

	var best icoEntry
	bestScore := -1 << 30
	found := false

	for i := 0; i < count; i++ {
		base := 6 + i*16
		w := int(icoBytes[base])
		if w == 0 {
			w = 256
		}
		h := int(icoBytes[base+1])
		if h == 0 {
			h = 256
		}
		bitCount := int(binary.LittleEndian.Uint16(icoBytes[base+6 : base+8]))
		if bitCount == 0 {
			bitCount = 32
		}
		bytesInRes := binary.LittleEndian.Uint32(icoBytes[base+8 : base+12])
		imageOffset := binary.LittleEndian.Uint32(icoBytes[base+12 : base+16])
		if bytesInRes == 0 || uint64(imageOffset)+uint64(bytesInRes) > uint64(len(icoBytes)) {
			continue
		}

		// Score exact match highest, then smallest >= target, then largest < target.
		var score int
		diff := w - targetSize
		switch {
		case diff == 0:
			score = 100000 + bitCount*10
		case diff > 0:
			score = 50000 - diff*10 + bitCount
		default:
			score = 10000 + w*10 + bitCount
		}

		if !found || score > bestScore {
			found = true
			bestScore = score
			best = icoEntry{
				width:    w,
				height:   h,
				bitCount: bitCount,
				size:     bytesInRes,
				offset:   imageOffset,
			}
		}
	}

	return best, found
}

// LoadIconFromICOBytes creates a Win32 HICON from raw .ico file bytes (supporting
// both BMP/DIB and PNG-compressed ICO frames). Returns 0 if bytes are empty or
// invalid. Call DestroyIcon on the returned handle when no longer needed.
func LoadIconFromICOBytes(icoBytes []byte, width, height int) uintptr {
	target := width
	if target <= 0 {
		target = height
	}
	entry, ok := selectBestICOEntry(icoBytes, target)
	if !ok {
		return 0
	}

	frame := icoBytes[entry.offset : entry.offset+entry.size]
	if len(frame) == 0 {
		return 0
	}
	if width <= 0 {
		width = entry.width
	}
	if height <= 0 {
		height = entry.height
	}

	hIcon, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&frame[0])),
		uintptr(len(frame)),
		1,          // fIcon = TRUE
		0x00030000, // dwVer = 0x00030000
		uintptr(width),
		uintptr(height),
		0, // LR_DEFAULTCOLOR
	)
	return hIcon
}

// DestroyIcon releases a Win32 HICON previously created by LoadIconFromICOBytes.
func DestroyIcon(hIcon uintptr) {
	if hIcon != 0 {
		_, _, _ = procDestroyIcon.Call(hIcon)
	}
}
