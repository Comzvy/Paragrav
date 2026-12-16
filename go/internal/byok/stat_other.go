//go:build !linux && !darwin && !windows

package byok

import "os"

func statFileMeta(info os.FileInfo) fileMeta {
	return fileMeta{
		mtimeNs: info.ModTime().UnixNano(),
		ctimeNs: info.ModTime().UnixNano(),
		size:    info.Size(),
	}
}
