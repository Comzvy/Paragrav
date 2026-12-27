//go:build unix

package pkgmgr

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

type pkgLock struct {
	f *os.File
}

func acquirePkgLock(cfg *Config) (*pkgLock, error) {
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	path := filepath.Join(cfg.PkgRoot, ".pkg.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("could not lock package manager: %w", err)
	}
	return &pkgLock{f: f}, nil
}

func (l *pkgLock) release() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}
