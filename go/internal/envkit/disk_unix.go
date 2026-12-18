//go:build !windows

package envkit

import (
	"fmt"
	"os"
	"syscall"
)

func getDiskUsage(dir string) (total, used, free uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, 0, err
	}
	if st.Bsize <= 0 {
		return 0, 0, 0, fmt.Errorf("invalid statfs block size: %d", st.Bsize)
	}
	bsize := uint64(st.Bsize)
	total = uint64(st.Blocks) * bsize
	free = uint64(st.Bavail) * bsize
	bfree := uint64(st.Bfree) * bsize
	if total >= bfree {
		used = total - bfree
	}
	return total, used, free, nil
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".agy-preflight-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}
