//go:build linux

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
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		meta.ino = uint64(st.Ino)
		meta.ctimeNs = int64(st.Ctim.Sec)*1_000_000_000 + int64(st.Ctim.Nsec)
	}
	return meta
}

func statPathMeta(_ string, info os.FileInfo) fileMeta {
	return statFileMeta(info)
}
