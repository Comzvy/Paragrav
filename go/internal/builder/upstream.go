package builder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// UpstreamLockPathRel is the single source of truth for upstream Antigravity core metadata.
const UpstreamLockPathRel = "config/upstream.lock.json"

// UpstreamLinuxArm64Spec pins the upstream Linux ARM64 language_server inputs and expected patched digests.
type UpstreamLinuxArm64Spec struct {
	URL                   string `json:"url"`
	ArchiveFilename       string `json:"archive_filename"`
	ArchiveSHA256         string `json:"archive_sha256"`
	BinaryFilename        string `json:"binary_filename"`
	PristineSHA256        string `json:"pristine_sha256"`
	PristineSize          int64  `json:"pristine_size"`
	PatchedFullSHA256     string `json:"patched_full_sha256"`
	PatchedNoBypassSHA256 string `json:"patched_nobypass_sha256"`
}

// UpstreamWindowsX64Spec pins the upstream Windows x64 language_server target version.
type UpstreamWindowsX64Spec struct {
	CoreVersion string `json:"core_version"`
}

// UpstreamLock is the authoritative schema-1 metadata contract for upstream Antigravity syncs.
type UpstreamLock struct {
	SchemaVersion int                    `json:"schema_version"`
	CoreVersion   string                 `json:"core_version"`
	BuildID       string                 `json:"build_id"`
	BuildTag      string                 `json:"build_tag"`
	LinuxArm64    UpstreamLinuxArm64Spec `json:"linux_arm64"`
	WindowsX64    UpstreamWindowsX64Spec `json:"windows_x64"`
}

var (
	reSemverStrict      = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?$`)
	reHex64Lower        = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reDesktopPathsVer   = regexp.MustCompile(`(CoreVersion\s*=\s*")([^"]+)(")`)
	reDesktopErgVer     = regexp.MustCompile(`(Version\s+[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?\s+\(Core\s+)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)(\))`)
	reWorkflowLSURL     = regexp.MustCompile(`(LANGUAGE_SERVER_URL:\s*')([^']+)(')`)
	reEnvCoreVersion    = regexp.MustCompile(`(?m)^(CORE_VERSION=)(.*)$`)
	reEnvCoreBuildTag   = regexp.MustCompile(`(?m)^(CORE_BUILD_TAG=)(.*)$`)
	reEnvAppVersionName = regexp.MustCompile(`(?m)^(APP_VERSION_NAME=)(.*)$`)
	reEnvAppVersionCode = regexp.MustCompile(`(?m)^(APP_VERSION_CODE=)(.*)$`)
	reDesktopAppVer     = regexp.MustCompile(`(var\s+AppVersionName\s*=\s*")([^"]+)(")`)
	reDesktopErgAppVer  = regexp.MustCompile(`(Version\s+)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)(\s+\(Core\s+)`)
	rePreReleaseNum     = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*\.)([0-9]+)$`)
	reApkTargetFull     = regexp.MustCompile(`(TargetSHAFull\s*=\s*")([0-9a-f]{64})(")`)
	reApkTargetNoBypass = regexp.MustCompile(`(TargetSHANoBypass\s*=\s*")([0-9a-f]{64})(")`)
	reReadmeCoreVer     = regexp.MustCompile(`(<code>language_server</code> \(<code>v)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)(</code>\))`)
	reReadmeBadgeVer    = regexp.MustCompile(`(badge/Upstream-v)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)(-[0-9a-fA-F]+)`)
	reReadmeBadgeAltVer = regexp.MustCompile(`(alt="Upstream Antigravity v)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)(")`)
	reSecurityIntroVer  = regexp.MustCompile(`(bundled/targeted with upstream ` + "`language_server`" + ` ` + "`v)([0-9]+\\.[0-9]+\\.[0-9]+(?:-[A-Za-z0-9._-]+)?)(`" + `\):)`)
	reSecurityTableVer  = regexp.MustCompile(`(\|\s*` + "`v[0-9]+\\.[0-9]+\\.x`" + `\s*\(Paragrav\)\s*\|\s*[^|]+\|\s*` + "`v)([0-9]+\\.[0-9]+\\.[0-9]+(?:-[A-Za-z0-9._-]+)?)(`" + `\s*\|\s*Yes\s*\|)`)
	reSiteBadgeCoreVer  = regexp.MustCompile(`(<span>Core (?:<span data-core-version>)?v)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)((?:</span>)?</span>)`)
	reSiteTopoCoreVer   = regexp.MustCompile(`(<code class="inline-code">language_server (?:<span data-core-version>)?v)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)((?:</span>)?</code>)`)
	reSiteStatusCoreVer = regexp.MustCompile(`(Upstream Core (?:<span data-core-version>)?v)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)`)
	reSiteWinCliCoreVer = regexp.MustCompile(`(%LOCALAPPDATA%\\Paragrav\\core\\(?:<span data-core-version>)?v)([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9._-]+)?)`)
)

// Validate enforces fail-closed invariants on an UpstreamLock payload.
func (l *UpstreamLock) Validate() error {
	if l == nil {
		return errors.New("upstream lock is nil")
	}
	if l.SchemaVersion != 1 {
		return fmt.Errorf("unsupported upstream.lock.json schema_version=%d (want 1)", l.SchemaVersion)
	}
	if !reSemverStrict.MatchString(l.CoreVersion) {
		return fmt.Errorf("invalid core_version %q", l.CoreVersion)
	}
	if strings.TrimSpace(l.BuildID) == "" {
		return errors.New("missing build_id in upstream.lock.json")
	}
	if strings.TrimSpace(l.BuildTag) == "" {
		return errors.New("missing build_tag in upstream.lock.json")
	}
	if !strings.HasPrefix(l.LinuxArm64.URL, "https://") {
		return fmt.Errorf("linux_arm64.url must use https://, got %q", l.LinuxArm64.URL)
	}
	if strings.TrimSpace(l.LinuxArm64.ArchiveFilename) == "" || strings.TrimSpace(l.LinuxArm64.BinaryFilename) == "" {
		return errors.New("linux_arm64.archive_filename and binary_filename are required")
	}
	for name, digest := range map[string]string{
		"archive_sha256":          l.LinuxArm64.ArchiveSHA256,
		"pristine_sha256":         l.LinuxArm64.PristineSHA256,
		"patched_full_sha256":     l.LinuxArm64.PatchedFullSHA256,
		"patched_nobypass_sha256": l.LinuxArm64.PatchedNoBypassSHA256,
	} {
		if !reHex64Lower.MatchString(digest) {
			return fmt.Errorf("linux_arm64.%s must be 64 lowercase hex chars, got %q", name, digest)
		}
	}
	if l.LinuxArm64.PristineSize <= 0 {
		return fmt.Errorf("linux_arm64.pristine_size must be > 0, got %d", l.LinuxArm64.PristineSize)
	}
	if !reSemverStrict.MatchString(l.WindowsX64.CoreVersion) {
		return fmt.Errorf("invalid windows_x64.core_version %q", l.WindowsX64.CoreVersion)
	}
	return nil
}

// LoadUpstreamLock loads and validates config/upstream.lock.json under projectRoot.
func LoadUpstreamLock(projectRoot string) (*UpstreamLock, error) {
	p := filepath.Join(projectRoot, filepath.FromSlash(UpstreamLockPathRel))
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", UpstreamLockPathRel, err)
	}
	var lock UpstreamLock
	if err := json.Unmarshal(raw, &lock); err != nil {
		return nil, fmt.Errorf("parse %s: %w", UpstreamLockPathRel, err)
	}
	if err := lock.Validate(); err != nil {
		return nil, err
	}
	return &lock, nil
}

// SaveUpstreamLock atomically writes a validated UpstreamLock to config/upstream.lock.json.
func SaveUpstreamLock(projectRoot string, lock *UpstreamLock) error {
	if err := lock.Validate(); err != nil {
		return err
	}
	p := filepath.Join(projectRoot, filepath.FromSlash(UpstreamLockPathRel))
	out, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	return writeFileAtomic(p, out, 0o644)
}

// ResolvePatchedTargetSHA resolves the expected patched language_server SHA-256
// from config/upstream.lock.json when present, falling back to the compiled constants
// only for isolated synthetic test directories that do not carry a lockfile.
func ResolvePatchedTargetSHA(projectRoot string, noBypass bool) (string, error) {
	lockPath := filepath.Join(projectRoot, filepath.FromSlash(UpstreamLockPathRel))
	if _, err := os.Stat(lockPath); err == nil {
		lock, lErr := LoadUpstreamLock(projectRoot)
		if lErr != nil {
			return "", lErr
		}
		if noBypass {
			return lock.LinuxArm64.PatchedNoBypassSHA256, nil
		}
		return lock.LinuxArm64.PatchedFullSHA256, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if noBypass {
		return TargetSHANoBypass, nil
	}
	return TargetSHAFull, nil
}

// UpstreamDrift describes one out-of-sync upstream version/SHA/URL reference across the repository.
type UpstreamDrift struct {
	File     string `json:"file"`
	Field    string `json:"field"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
}

func (d UpstreamDrift) String() string {
	return fmt.Sprintf("%s (%s): expected %q, found %q", d.File, d.Field, d.Expected, d.Actual)
}

// VerifyUpstreamConsistency verifies that config/upstream.lock.json matches every
// authoritative version, checksum, and URL file across Android, Core, Desktop, and CI.
func VerifyUpstreamConsistency(projectRoot string) (*UpstreamLock, []UpstreamDrift, error) {
	lock, err := LoadUpstreamLock(projectRoot)
	if err != nil {
		return nil, nil, err
	}

	var drifts []UpstreamDrift
	checkEq := func(file, field, want, got string) {
		if strings.TrimSpace(got) != strings.TrimSpace(want) {
			drifts = append(drifts, UpstreamDrift{
				File:     file,
				Field:    field,
				Expected: want,
				Actual:   got,
			})
		}
	}

	// 1. config/app.env
	appEnvPath := filepath.Join(projectRoot, "config", "app.env")
	if envMap, eErr := ParseAppEnv(appEnvPath); eErr != nil {
		drifts = append(drifts, UpstreamDrift{File: "config/app.env", Field: "file", Expected: "readable", Actual: eErr.Error()})
	} else {
		checkEq("config/app.env", "CORE_VERSION", lock.CoreVersion, envMap["CORE_VERSION"])
	}

	// 2. modules/core/spec/version.env
	verEnvPath := filepath.Join(projectRoot, "modules", "core", "spec", "version.env")
	if verMap, vErr := ParseAppEnv(verEnvPath); vErr != nil {
		drifts = append(drifts, UpstreamDrift{File: "modules/core/spec/version.env", Field: "file", Expected: "readable", Actual: vErr.Error()})
	} else {
		checkEq("modules/core/spec/version.env", "CORE_VERSION", lock.CoreVersion, verMap["CORE_VERSION"])
		checkEq("modules/core/spec/version.env", "CORE_BUILD_TAG", lock.BuildTag, verMap["CORE_BUILD_TAG"])
	}

	// 3. modules/core/spec/checksums.json
	csPath := filepath.Join(projectRoot, "modules", "core", "spec", "checksums.json")
	if csRaw, cErr := os.ReadFile(csPath); cErr != nil {
		drifts = append(drifts, UpstreamDrift{File: "modules/core/spec/checksums.json", Field: "file", Expected: "readable", Actual: cErr.Error()})
	} else {
		var cs struct {
			Archive struct {
				Filename string `json:"filename"`
				SHA256   string `json:"sha256"`
			} `json:"archive"`
			Binary struct {
				Filename string `json:"filename"`
				SHA256   string `json:"sha256"`
				Size     int64  `json:"size"`
			} `json:"binary"`
		}
		if jErr := json.Unmarshal(csRaw, &cs); jErr != nil {
			drifts = append(drifts, UpstreamDrift{File: "modules/core/spec/checksums.json", Field: "json", Expected: "valid", Actual: jErr.Error()})
		} else {
			checkEq("modules/core/spec/checksums.json", "archive.filename", lock.LinuxArm64.ArchiveFilename, cs.Archive.Filename)
			checkEq("modules/core/spec/checksums.json", "archive.sha256", lock.LinuxArm64.ArchiveSHA256, cs.Archive.SHA256)
			checkEq("modules/core/spec/checksums.json", "binary.filename", lock.LinuxArm64.BinaryFilename, cs.Binary.Filename)
			checkEq("modules/core/spec/checksums.json", "binary.sha256", lock.LinuxArm64.PristineSHA256, cs.Binary.SHA256)
			checkEq("modules/core/spec/checksums.json", "binary.size", fmt.Sprintf("%d", lock.LinuxArm64.PristineSize), fmt.Sprintf("%d", cs.Binary.Size))
		}
	}

	// 4. desktop/internal/config/paths.go
	desktopPaths := filepath.Join(projectRoot, "desktop", "internal", "config", "paths.go")
	if raw, rErr := os.ReadFile(desktopPaths); rErr == nil {
		m := reDesktopPathsVer.FindSubmatch(raw)
		got := ""
		if len(m) == 4 {
			got = string(m[2])
		}
		checkEq("desktop/internal/config/paths.go", "CoreVersion", lock.WindowsX64.CoreVersion, got)
	}

	// 5. desktop/assets/desktop-ergonomics.js
	desktopErg := filepath.Join(projectRoot, "desktop", "assets", "desktop-ergonomics.js")
	if raw, rErr := os.ReadFile(desktopErg); rErr == nil {
		m := reDesktopErgVer.FindSubmatch(raw)
		got := ""
		if len(m) == 4 {
			got = string(m[2])
		}
		checkEq("desktop/assets/desktop-ergonomics.js", "CoreVersion display", lock.WindowsX64.CoreVersion, got)
	}

	// 6. .github/workflows/build-and-release.yml (optional: skipped when workflow reads linux_arm64.url dynamically from upstream.lock.json)
	workflowPath := filepath.Join(projectRoot, ".github", "workflows", "build-and-release.yml")
	if raw, rErr := os.ReadFile(workflowPath); rErr == nil {
		if m := reWorkflowLSURL.FindSubmatch(raw); len(m) == 4 {
			checkEq(".github/workflows/build-and-release.yml", "LANGUAGE_SERVER_URL", lock.LinuxArm64.URL, string(m[2]))
		}
	}

	// 7. Fallback compiled constants in go/internal/builder/apk.go (prefer on-disk file when present)
	apkGoPath := filepath.Join(projectRoot, "go", "internal", "builder", "apk.go")
	if raw, rErr := os.ReadFile(apkGoPath); rErr == nil {
		gotFull := ""
		if m := reApkTargetFull.FindSubmatch(raw); len(m) == 4 {
			gotFull = string(m[2])
		}
		gotNoBypass := ""
		if m := reApkTargetNoBypass.FindSubmatch(raw); len(m) == 4 {
			gotNoBypass = string(m[2])
		}
		checkEq("go/internal/builder/apk.go", "TargetSHAFull", lock.LinuxArm64.PatchedFullSHA256, gotFull)
		checkEq("go/internal/builder/apk.go", "TargetSHANoBypass", lock.LinuxArm64.PatchedNoBypassSHA256, gotNoBypass)
	} else {
		checkEq("go/internal/builder/apk.go", "TargetSHAFull", lock.LinuxArm64.PatchedFullSHA256, TargetSHAFull)
		checkEq("go/internal/builder/apk.go", "TargetSHANoBypass", lock.LinuxArm64.PatchedNoBypassSHA256, TargetSHANoBypass)
	}

	// 8. Standalone runner SHA constants in go/internal/runner/prepare.go
	runnerPrepare := filepath.Join(projectRoot, "go", "internal", "runner", "prepare.go")
	if raw, rErr := os.ReadFile(runnerPrepare); rErr == nil {
		gotFull := ""
		if m := reApkTargetFull.FindSubmatch(raw); len(m) == 4 {
			gotFull = string(m[2])
		}
		gotNoBypass := ""
		if m := reApkTargetNoBypass.FindSubmatch(raw); len(m) == 4 {
			gotNoBypass = string(m[2])
		}
		checkEq("go/internal/runner/prepare.go", "TargetSHAFull", lock.LinuxArm64.PatchedFullSHA256, gotFull)
		checkEq("go/internal/runner/prepare.go", "TargetSHANoBypass", lock.LinuxArm64.PatchedNoBypassSHA256, gotNoBypass)
	}

	return lock, drifts, nil
}

// SyncUpstreamMetadata propagates config/upstream.lock.json values into every mirrored
// spec/config file in the repository (config/app.env, modules/core/spec/{version.env,checksums.json},
// desktop/internal/config/paths.go, desktop/assets/desktop-ergonomics.js, and
// .github/workflows/build-and-release.yml). Returns the list of updated relative file paths.
func SyncUpstreamMetadata(projectRoot string, lock *UpstreamLock) ([]string, error) {
	if err := lock.Validate(); err != nil {
		return nil, err
	}

	var updated []string
	updateRegexFile := func(rel string, mutate func(string) (string, error)) error {
		abs := filepath.Join(projectRoot, filepath.FromSlash(rel))
		raw, err := os.ReadFile(abs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("read %s: %w", rel, err)
		}
		orig := string(raw)
		next, err := mutate(orig)
		if err != nil {
			return fmt.Errorf("update %s: %w", rel, err)
		}
		if next != orig {
			if err := writeFileAtomic(abs, []byte(next), 0o644); err != nil {
				return fmt.Errorf("write %s: %w", rel, err)
			}
			updated = append(updated, rel)
		}
		return nil
	}

	// 1. config/app.env
	if err := updateRegexFile("config/app.env", func(s string) (string, error) {
		if !reEnvCoreVersion.MatchString(s) {
			return "", errors.New("CORE_VERSION line not found")
		}
		return reEnvCoreVersion.ReplaceAllString(s, "${1}"+lock.CoreVersion), nil
	}); err != nil {
		return updated, err
	}

	// 2. modules/core/spec/version.env
	if err := updateRegexFile("modules/core/spec/version.env", func(s string) (string, error) {
		if !reEnvCoreVersion.MatchString(s) || !reEnvCoreBuildTag.MatchString(s) {
			return "", errors.New("CORE_VERSION or CORE_BUILD_TAG line not found")
		}
		s = reEnvCoreVersion.ReplaceAllString(s, "${1}"+lock.CoreVersion)
		s = reEnvCoreBuildTag.ReplaceAllString(s, "${1}"+lock.BuildTag)
		return s, nil
	}); err != nil {
		return updated, err
	}

	// 3. modules/core/spec/checksums.json
	if err := updateRegexFile("modules/core/spec/checksums.json", func(_ string) (string, error) {
		payload := map[string]any{
			"archive": map[string]any{
				"filename": lock.LinuxArm64.ArchiveFilename,
				"sha256":   lock.LinuxArm64.ArchiveSHA256,
			},
			"binary": map[string]any{
				"filename": lock.LinuxArm64.BinaryFilename,
				"sha256":   lock.LinuxArm64.PristineSHA256,
				"size":     lock.LinuxArm64.PristineSize,
			},
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b) + "\n", nil
	}); err != nil {
		return updated, err
	}

	// 4. desktop/internal/config/paths.go
	if err := updateRegexFile("desktop/internal/config/paths.go", func(s string) (string, error) {
		if !reDesktopPathsVer.MatchString(s) {
			return "", errors.New("CoreVersion constant not found")
		}
		return reDesktopPathsVer.ReplaceAllString(s, "${1}"+lock.WindowsX64.CoreVersion+"${3}"), nil
	}); err != nil {
		return updated, err
	}

	// 5. desktop/assets/desktop-ergonomics.js
	if err := updateRegexFile("desktop/assets/desktop-ergonomics.js", func(s string) (string, error) {
		if !reDesktopErgVer.MatchString(s) {
			return "", errors.New("Version ... (Core ...) string not found")
		}
		return reDesktopErgVer.ReplaceAllString(s, "${1}"+lock.WindowsX64.CoreVersion+"${3}"), nil
	}); err != nil {
		return updated, err
	}

	// 6. .github/workflows/build-and-release.yml (skipped when workflow reads linux_arm64.url dynamically from upstream.lock.json)
	if err := updateRegexFile(".github/workflows/build-and-release.yml", func(s string) (string, error) {
		if !reWorkflowLSURL.MatchString(s) {
			return s, nil
		}
		return reWorkflowLSURL.ReplaceAllString(s, "${1}"+lock.LinuxArm64.URL+"${3}"), nil
	}); err != nil {
		return updated, err
	}

	// 7. go/internal/builder/apk.go fallback constants
	if err := updateRegexFile("go/internal/builder/apk.go", func(s string) (string, error) {
		if !reApkTargetFull.MatchString(s) || !reApkTargetNoBypass.MatchString(s) {
			return "", errors.New("TargetSHAFull or TargetSHANoBypass constant not found")
		}
		s = reApkTargetFull.ReplaceAllString(s, "${1}"+lock.LinuxArm64.PatchedFullSHA256+"${3}")
		s = reApkTargetNoBypass.ReplaceAllString(s, "${1}"+lock.LinuxArm64.PatchedNoBypassSHA256+"${3}")
		return s, nil
	}); err != nil {
		return updated, err
	}

	// 8. go/internal/runner/prepare.go standalone runner constants
	if err := updateRegexFile("go/internal/runner/prepare.go", func(s string) (string, error) {
		if !reApkTargetFull.MatchString(s) || !reApkTargetNoBypass.MatchString(s) {
			return "", errors.New("TargetSHAFull or TargetSHANoBypass constant not found")
		}
		s = reApkTargetFull.ReplaceAllString(s, "${1}"+lock.LinuxArm64.PatchedFullSHA256+"${3}")
		s = reApkTargetNoBypass.ReplaceAllString(s, "${1}"+lock.LinuxArm64.PatchedNoBypassSHA256+"${3}")
		return s, nil
	}); err != nil {
		return updated, err
	}

	// 9. README.md headline core version (supports both inline code snippet and shields.io badge)
	if err := updateRegexFile("README.md", func(s string) (string, error) {
		matched := false
		if reReadmeCoreVer.MatchString(s) {
			s = reReadmeCoreVer.ReplaceAllString(s, "${1}"+lock.CoreVersion+"${3}")
			matched = true
		}
		if reReadmeBadgeVer.MatchString(s) {
			s = reReadmeBadgeVer.ReplaceAllString(s, "${1}"+lock.CoreVersion+"${3}")
			matched = true
		}
		if reReadmeBadgeAltVer.MatchString(s) {
			s = reReadmeBadgeAltVer.ReplaceAllString(s, "${1}"+lock.CoreVersion+"${3}")
			matched = true
		}
		if !matched {
			return "", errors.New("language_server version snippet not found")
		}
		return s, nil
	}); err != nil {
		return updated, err
	}

	// 10. .github/SECURITY.md supported versions header & table row (leaves historical notes untouched)
	if err := updateRegexFile(".github/SECURITY.md", func(s string) (string, error) {
		if !reSecurityIntroVer.MatchString(s) || !reSecurityTableVer.MatchString(s) {
			return "", errors.New("SECURITY.md supported core version entries not found")
		}
		s = reSecurityIntroVer.ReplaceAllString(s, "${1}"+lock.CoreVersion+"${3}")
		s = reSecurityTableVer.ReplaceAllString(s, "${1}"+lock.CoreVersion+"${3}")
		return s, nil
	}); err != nil {
		return updated, err
	}

	// 11. site/index.html live core version labels (leaves historical release notes summary untouched)
	if err := updateRegexFile("site/index.html", func(s string) (string, error) {
		if !reSiteBadgeCoreVer.MatchString(s) || !reSiteTopoCoreVer.MatchString(s) ||
			!reSiteStatusCoreVer.MatchString(s) || !reSiteWinCliCoreVer.MatchString(s) {
			return "", errors.New("site/index.html core version placeholders not found")
		}
		s = reSiteBadgeCoreVer.ReplaceAllString(s, "${1}"+lock.CoreVersion+"${3}")
		s = reSiteTopoCoreVer.ReplaceAllString(s, "${1}"+lock.CoreVersion+"${3}")
		s = reSiteStatusCoreVer.ReplaceAllString(s, "${1}"+lock.CoreVersion)
		s = reSiteWinCliCoreVer.ReplaceAllString(s, "${1}"+lock.WindowsX64.CoreVersion)
		return s, nil
	}); err != nil {
		return updated, err
	}

	// 12. site/app.js live release status banner core version (dynamic via coreTag in current site/app.js)
	if err := updateRegexFile("site/app.js", func(s string) (string, error) {
		if reSiteStatusCoreVer.MatchString(s) {
			return reSiteStatusCoreVer.ReplaceAllString(s, "${1}"+lock.CoreVersion), nil
		}
		if strings.Contains(s, `" · Upstream Core " + coreTag`) {
			return s, nil
		}
		return "", errors.New("site/app.js Upstream Core version not found")
	}); err != nil {
		return updated, err
	}

	return updated, nil
}

// AppVersionBumpResult reports the old and new app version after BumpAppPatchVersion.
type AppVersionBumpResult struct {
	OldVersionName string   `json:"old_version_name"`
	NewVersionName string   `json:"new_version_name"`
	OldVersionCode int      `json:"old_version_code"`
	NewVersionCode int      `json:"new_version_code"`
	UpdatedFiles   []string `json:"updated_files"`
}

// BumpAppPatchVersion increments APP_VERSION_NAME (x.y.z -> x.y.(z+1), or
// x.y.z-<label>.N -> x.y.z-<label>.(N+1) for pre-releases like 1.1.5-rc.21)
// and APP_VERSION_CODE (+1) in config/app.env, desktop/internal/config/paths.go,
// and desktop/assets/desktop-ergonomics.js.
func BumpAppPatchVersion(projectRoot string) (*AppVersionBumpResult, error) {
	appEnvRel := "config/app.env"
	appEnvAbs := filepath.Join(projectRoot, filepath.FromSlash(appEnvRel))
	envMap, err := ParseAppEnv(appEnvAbs)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", appEnvRel, err)
	}
	oldVer := strings.TrimSpace(envMap["APP_VERSION_NAME"])
	coreVer, pre := splitSemverCoreAndPre(oldVer)
	major, minor, patch, ok := parseNumericTriple(coreVer)
	if !ok {
		return nil, fmt.Errorf("cannot bump non-numeric APP_VERSION_NAME %q", oldVer)
	}
	var newVer string
	if pre == "" {
		newVer = fmt.Sprintf("%d.%d.%d", major, minor, patch+1)
	} else {
		m := rePreReleaseNum.FindStringSubmatch(pre)
		if m == nil {
			return nil, fmt.Errorf("cannot bump non-numeric APP_VERSION_NAME %q", oldVer)
		}
		n, err := strconv.ParseUint(m[2], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("cannot bump non-numeric APP_VERSION_NAME %q", oldVer)
		}
		newVer = fmt.Sprintf("%d.%d.%d-%s%d", major, minor, patch, m[1], n+1)
	}
	var oldCode int
	if _, err := fmt.Sscanf(strings.TrimSpace(envMap["APP_VERSION_CODE"]), "%d", &oldCode); err != nil || oldCode <= 0 {
		return nil, fmt.Errorf("invalid APP_VERSION_CODE %q", envMap["APP_VERSION_CODE"])
	}
	newCode := oldCode + 1

	res := &AppVersionBumpResult{
		OldVersionName: oldVer,
		NewVersionName: newVer,
		OldVersionCode: oldCode,
		NewVersionCode: newCode,
	}

	update := func(rel string, mutate func(string) (string, error)) error {
		abs := filepath.Join(projectRoot, filepath.FromSlash(rel))
		raw, rErr := os.ReadFile(abs)
		if rErr != nil {
			if errors.Is(rErr, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("read %s: %w", rel, rErr)
		}
		orig := string(raw)
		next, mErr := mutate(orig)
		if mErr != nil {
			return fmt.Errorf("update %s: %w", rel, mErr)
		}
		if next != orig {
			if wErr := writeFileAtomic(abs, []byte(next), 0o644); wErr != nil {
				return fmt.Errorf("write %s: %w", rel, wErr)
			}
			res.UpdatedFiles = append(res.UpdatedFiles, rel)
		}
		return nil
	}

	if err := update(appEnvRel, func(s string) (string, error) {
		if !reEnvAppVersionName.MatchString(s) || !reEnvAppVersionCode.MatchString(s) {
			return "", errors.New("APP_VERSION_NAME or APP_VERSION_CODE line not found")
		}
		s = reEnvAppVersionName.ReplaceAllString(s, "${1}"+newVer)
		s = reEnvAppVersionCode.ReplaceAllString(s, fmt.Sprintf("${1}%d", newCode))
		return s, nil
	}); err != nil {
		return nil, err
	}

	if err := update("desktop/internal/config/paths.go", func(s string) (string, error) {
		if !reDesktopAppVer.MatchString(s) {
			return "", errors.New("AppVersionName var not found")
		}
		return reDesktopAppVer.ReplaceAllString(s, "${1}"+newVer+"${3}"), nil
	}); err != nil {
		return nil, err
	}

	if err := update("desktop/assets/desktop-ergonomics.js", func(s string) (string, error) {
		if !reDesktopErgAppVer.MatchString(s) {
			return "", errors.New("Version ... (Core ...) display string not found")
		}
		return reDesktopErgAppVer.ReplaceAllString(s, "${1}"+newVer+"${3}"), nil
	}); err != nil {
		return nil, err
	}

	return res, nil
}
