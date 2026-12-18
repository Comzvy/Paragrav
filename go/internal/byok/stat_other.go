//go:build !linux && !darwin && !windows

package byok

import "os"

func statFileMeta(info os.FileInfo) fileMeta {
	if info == nil {
		return fileMeta{}
	}
	return fileMeta{
		mtimeNs: info.ModTime().UnixNano(),
		ctimeNs: info.ModTime().UnixNano(),
		size:    info.Size(),
	}
}

func statPathMeta(_ string, info os.FileInfo) fileMeta {
	return statFileMeta(info)
}
