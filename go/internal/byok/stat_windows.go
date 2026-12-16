//go:build windows

package byok

import (
	"os"
	"syscall"
)

func statFileMeta(info os.FileInfo) fileMeta {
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
