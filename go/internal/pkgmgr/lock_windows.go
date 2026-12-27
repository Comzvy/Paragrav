//go:build windows

package pkgmgr

type pkgLock struct{}

func acquirePkgLock(cfg *Config) (*pkgLock, error) {
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	return &pkgLock{}, nil
}

func (l *pkgLock) release() {}
