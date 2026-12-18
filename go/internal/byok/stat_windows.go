//go:build windows

package byok

import (
	"os"
	"syscall"
)

func statFileMeta(info os.FileInfo) fileMeta {
	if info == nil {
		return fileMeta{}
	}
	meta := fileMeta{
		mtimeNs: info.ModTime().UnixNano(),
		ctimeNs: info.ModTime().UnixNano(),
		size:    info.Size(),
	}
	if st, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && st != nil {
		meta.ctimeNs = st.CreationTime.Nanoseconds()
	}
	return meta
}

// statPathMeta augments statFileMeta with the 64-bit NTFS file index on Windows so
// rapid same-size atomic renames are reliably detected even within a single NTFS timer tick.
func statPathMeta(path string, info os.FileInfo) fileMeta {
	meta := statFileMeta(info)
	if path == "" || info == nil {
		return meta
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return meta
	}
	share := uint32(syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE)
	h, err := syscall.CreateFile(p, 0, share, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return meta
	}
	defer syscall.CloseHandle(h)
	var fi syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &fi); err == nil {
		meta.ino = (uint64(fi.FileIndexHigh) << 32) | uint64(fi.FileIndexLow)
	}
	return meta
}
