package byok

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestPBKDF2SHA256KnownVectors(t *testing.T) {
	cases := []struct {
		pass string
		salt string
		iter int
		want string
	}{
		{"password", "salt", 1, "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"},
		{"password", "salt", 2, "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43"},
		{"password", "salt", 4096, "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a"},
	}
	for _, tc := range cases {
		got := hex.EncodeToString(PBKDF2SHA256([]byte(tc.pass), []byte(tc.salt), tc.iter, 32))
		if got != tc.want {
			t.Fatalf("PBKDF2SHA256(iter=%d) = %s, want %s", tc.iter, got, tc.want)
		}
	}
}

func TestWebCryptoBundleInteropVectorAndRoundtrip(t *testing.T) {
	// Exact ciphertext produced by genuine WebCrypto `crypto.subtle` (PBKDF2-SHA256 200000 iters + AES-256-GCM).
	const (
		vecPass    = "paragrav-interop-2026"
		vecSaltB64 = "AQIDBAUGBwgJCgsMDQ4PEA=="
		vecIVB64   = "oaKjpKWmp6ipqqus"
		vecCTB64   = "x8SvmB6JNvDdsjIu9UuJF7EG53dx+3V44bMN4q5R5WwyjQi/prZfl7MY18UXf58yJyssVvydEVovLLH3oReTiU2X3itRfINRzPNS/krcqdYtPBmIzra2akkGkoZB0ZIsnCFQDomHDW2HgGIvYre2tdmfG6RS3BmFTGk5HJrftrh9p4xdAMkG32mCGIBPO9702PCllm3zhiLNA/YGYw8rmGCxTC6HDTR9BSqsvn5eNfLgiJWfBUjtSvH7zvhs9B83hAaLwNMNVq97L1lhf/BkRjhu4spnBCwbZIAaXn4mAPX5SoZjgQ3ePjkJar3SJwYtDnmiIo0ziatbk+OZct/hunSF/BdMqykuDPZitzpJaImXdjgzr+fIyeokR4JcNQivS48HBRfR1hymEcqek4nsKKnopz0TBVob+AJ2BZWEQqjjZTtwjvTNHo6zcl5Rc7skItusksAxfzMDlA6RKYWs4S38Gq0mFSJbQje3am1miVcUG9o="
	)

	webBundle := map[string]any{
		"format":     BundleFormat,
		"version":    1,
		"encrypted":  true,
		"exportedAt": "2026-12-08T00:00:00.000Z",
		"kdf":        BundleKDF,
		"iterations": DefaultPBKDF2Iterations,
		"salt":       vecSaltB64,
		"cipher":     BundleCipher,
		"iv":         vecIVB64,
		"ciphertext": vecCTB64,
	}

	dec, err := DecryptBundle(webBundle, vecPass)
	if err != nil {
		t.Fatalf("DecryptBundle(WebCrypto vector) failed: %v", err)
	}
	specs := ExtractSpecs(dec.Config)
	if len(specs) != 1 || specs[0].APIKey != "sk-interop-demo-key" {
		t.Fatalf("unexpected decrypted specs: %+v", specs)
	}
	if dec.SlotMap["agy-byok::auto::gpt-4.1"] != 1500 {
		t.Fatalf("expected slot 1500, got %d", dec.SlotMap["agy-byok::auto::gpt-4.1"])
	}

	// Wrong passphrase fails
	if _, err := DecryptBundle(webBundle, "wrong-passphrase"); err == nil || !strings.Contains(err.Error(), "Decryption failed") {
		t.Fatalf("expected Decryption failed for wrong passphrase, got %v", err)
	}

	// Tampered auth tag fails
	ctBytes, _ := base64.StdEncoding.DecodeString(vecCTB64)
	ctBytes[len(ctBytes)-1] ^= 0xff
	tampered := deepCloneMap(webBundle)
	tampered["ciphertext"] = base64.StdEncoding.EncodeToString(ctBytes)
	if _, err := DecryptBundle(tampered, vecPass); err == nil || !strings.Contains(err.Error(), "Decryption failed") {
		t.Fatalf("expected Decryption failed for tampered tag, got %v", err)
	}

	// EncryptBundle -> JSON -> ParseImportInput roundtrip
	salt, _ := hex.DecodeString("000102030405060708090a0b0c0d0e0f")
	iv, _ := hex.DecodeString("101112131415161718191a1b")
	enc, err := EncryptBundle(EncryptBundleOptions{
		Config:     dec.Config,
		SlotMap:    dec.SlotMap,
		Passphrase: "correct-horse-battery-staple!",
		ExportedAt: "2026-12-08T00:00:00.000Z",
		Iterations: MinPBKDF2Iterations,
		Salt:       salt,
		IV:         iv,
	})
	if err != nil {
		t.Fatalf("EncryptBundle failed: %v", err)
	}
	if enc.Format != BundleFormat || enc.Version != BundleVersion || !enc.Encrypted || enc.KDF != BundleKDF || enc.Cipher != BundleCipher {
		t.Fatalf("unexpected encrypted envelope metadata: %+v", enc)
	}
	rawEnc, err := json.Marshal(enc)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	imp, err := ParseImportInput(string(rawEnc), "correct-horse-battery-staple!")
	if err != nil {
		t.Fatalf("ParseImportInput(encrypted) failed: %v", err)
	}
	if !imp.Encrypted || imp.SourceFormat != BundleFormat {
		t.Fatalf("unexpected import metadata: %+v", imp)
	}
	impSpecs := ExtractSpecs(imp.Config)
	if len(impSpecs) != 1 || impSpecs[0].APIKey != "sk-interop-demo-key" {
		t.Fatalf("roundtrip apiKey mismatch: %+v", impSpecs)
	}
	if imp.SlotMap["agy-byok::auto::gpt-4.1"] != 1500 {
		t.Fatalf("roundtrip slotMap mismatch: %+v", imp.SlotMap)
	}
}

func TestBundleValidationBoundsDepthAndProtoPollution(t *testing.T) {
	minCfg := map[string]any{"schemaVersion": 2, "enabled": true, "profiles": []any{}}

	// PBKDF2 iteration bounds [100_000, 2_000_000]
	if _, err := EncryptBundle(EncryptBundleOptions{Config: minCfg, Passphrase: "pw", Iterations: 50_000}); err == nil || !strings.Contains(err.Error(), "Invalid PBKDF2 iterations") {
		t.Fatalf("expected invalid iterations error for 50k, got %v", err)
	}
	if _, err := EncryptBundle(EncryptBundleOptions{Config: minCfg, Passphrase: "pw", Iterations: 2_500_000}); err == nil || !strings.Contains(err.Error(), "Invalid PBKDF2 iterations") {
		t.Fatalf("expected invalid iterations error for 2.5M, got %v", err)
	}
	badIterBundle := map[string]any{
		"format":     BundleFormat,
		"version":    1,
		"encrypted":  true,
		"kdf":        BundleKDF,
		"iterations": 2_500_000,
		"salt":       base64.StdEncoding.EncodeToString(make([]byte, SaltBytes)),
		"cipher":     BundleCipher,
		"iv":         base64.StdEncoding.EncodeToString(make([]byte, IVBytes)),
		"ciphertext": base64.StdEncoding.EncodeToString(make([]byte, 32)),
	}
	if _, err := DecryptBundle(badIterBundle, "pw"); err == nil || !strings.Contains(err.Error(), "Unsupported PBKDF2 iteration count") {
		t.Fatalf("expected unsupported iteration count error, got %v", err)
	}

	// Malformed base64 rejected
	badB64 := deepCloneMap(badIterBundle)
	badB64["iterations"] = MinPBKDF2Iterations
	badB64["salt"] = "not!valid!b64"
	if _, err := DecryptBundle(badB64, "pw"); err == nil || !strings.Contains(err.Error(), "malformed base64") {
		t.Fatalf("expected malformed base64 error, got %v", err)
	}

	// Unknown bundle format rejected
	if _, err := ParseImportObject(map[string]any{"format": "agy-byok-bundle-v99", "profiles": []any{}}, ""); err == nil || !strings.Contains(err.Error(), "Unsupported bundle format") {
		t.Fatalf("expected unsupported format error, got %v", err)
	}

	// >2 MiB input rejected
	big := `{"schemaVersion":2,"enabled":true,"profiles":[],"pad":"` + strings.Repeat("x", MaxBundleBytes+100) + `"}`
	if _, err := ParseImportInput(big, ""); err == nil || !strings.Contains(strings.ToLower(err.Error()), "maximum allowed size") {
		t.Fatalf("expected max size error, got %v", err)
	}

	// Nesting depth > 16 rejected
	deep := map[string]any{"leaf": true}
	for i := 0; i < 20; i++ {
		deep = map[string]any{"nested": deep}
	}
	if _, err := SanitizeJSONTree(deep, 0); err == nil || !strings.Contains(strings.ToLower(err.Error()), "nesting depth exceeded") {
		t.Fatalf("expected nesting depth exceeded error, got %v", err)
	}

	// Prototype-polluting keys stripped & sanitized
	malicious := `{"schemaVersion":2,"enabled":true,"activeProvider":"__proto__",` +
		`"providers":{"__proto__":{"apiKey":"POLLUTED","baseUrl":"https://evil.example"},"constructor":{"apiKey":"POLLUTED2"}},` +
		`"profiles":[{"id":"p_evil","name":"Evil","providerId":"__proto__","apiKey":"POLLUTED_PROF","baseUrl":"https://api.openai.com/v1","models":[{"modelId":"gpt-4.1"}]}]}`
	imp, err := ParseImportInput(malicious, "")
	if err != nil {
		t.Fatalf("ParseImportInput(malicious) failed: %v", err)
	}
	specs := ExtractSpecs(imp.Config)
	if len(specs) != 1 || specs[0].ProviderID != "custom" {
		t.Fatalf("expected __proto__ providerId neutralized to custom, got %+v", specs)
	}
	if asString(imp.Config["activeProvider"]) == "__proto__" {
		t.Fatalf("activeProvider must not remain __proto__")
	}
}

func TestPlaintextRawV1MigrationAndAtomicStoragePerms(t *testing.T) {
	rawV1 := map[string]any{
		"enabled":        true,
		"activeProvider": "openai",
		"providers": map[string]any{
			"openai": map[string]any{
				"apiKey":       "sk-legacy-v1-key",
				"baseUrl":      "https://api.openai.com/v1",
				"wireProtocol": "openai",
				"models": []any{
					map[string]any{"modelId": "gpt-4.1", "displayName": "GPT-4.1", "enabled": true, "maxTokens": 128000},
				},
			},
		},
	}
	parsedRaw, err := ParseImportObject(rawV1, "")
	if err != nil {
		t.Fatalf("ParseImportObject(rawV1) failed: %v", err)
	}
	if parsedRaw.SourceFormat != "raw-config" {
		t.Fatalf("sourceFormat = %q, want raw-config", parsedRaw.SourceFormat)
	}
	specs := ExtractSpecs(parsedRaw.Config)
	if len(specs) != 1 || specs[0].ID != "migrated_openai" || specs[0].APIKey != "sk-legacy-v1-key" {
		t.Fatalf("unexpected v1 migration result: %+v", specs)
	}

	plain, err := CreatePlainBundle(parsedRaw.Config, map[string]int{
		"agy-byok::auto::gpt-4.1": 1510,
		"invalidSlot":             999,
	}, "")
	if err != nil {
		t.Fatalf("CreatePlainBundle failed: %v", err)
	}
	rawPlain, _ := json.Marshal(plain)
	parsedPlain, err := ParseImportInput(string(rawPlain), "")
	if err != nil {
		t.Fatalf("ParseImportInput(plain) failed: %v", err)
	}
	if parsedPlain.SlotMap["agy-byok::auto::gpt-4.1"] != 1510 {
		t.Fatalf("expected slot 1510, got %+v", parsedPlain.SlotMap)
	}
	if _, exists := parsedPlain.SlotMap["invalidSlot"]; exists {
		t.Fatalf("invalidSlot should have been filtered out")
	}

	tmpDir := t.TempDir()
	// Newly created nested dir gets 0700 and file gets 0600 on POSIX
	nestedCfg := filepath.Join(tmpDir, "nested", "config.json")
	saveRes, err := SaveStoredState(nestedCfg, parsedPlain.Config, parsedPlain.SlotMap)
	if err != nil {
		t.Fatalf("SaveStoredState failed: %v", err)
	}
	if len(saveRes.ConfigHash) != 64 {
		t.Fatalf("expected 64-hex sha256 configHash, got %q", saveRes.ConfigHash)
	}
	if runtime.GOOS != "windows" {
		fileInfo, _ := os.Stat(nestedCfg)
		dirInfo, _ := os.Stat(filepath.Dir(nestedCfg))
		if fileInfo.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 file perms, got %o", fileInfo.Mode().Perm())
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("expected 0700 dir perms, got %o", dirInfo.Mode().Perm())
		}
	}

	loaded, err := LoadStoredState(nestedCfg)
	if err != nil {
		t.Fatalf("LoadStoredState failed: %v", err)
	}
	if !loaded.Exists || loaded.ConfigHash != saveRes.ConfigHash || loaded.Size == 0 {
		t.Fatalf("unexpected loaded state metadata: %+v", loaded)
	}
	if loaded.SlotMap["agy-byok::auto::gpt-4.1"] != 1510 {
		t.Fatalf("reloaded slotMap mismatch: %+v", loaded.SlotMap)
	}

	// Pre-existing shared directory permissions must NOT be mutated
	sharedDir := filepath.Join(tmpDir, "shared")
	if err := os.Mkdir(sharedDir, 0o755); err != nil {
		t.Fatalf("mkdir shared: %v", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(sharedDir, 0o755)
	}
	exportPath := filepath.Join(sharedDir, "export.json")
	if _, err := WriteSecretJSONFile(exportPath, map[string]any{"ok": true}); err != nil {
		t.Fatalf("WriteSecretJSONFile failed: %v", err)
	}
	if runtime.GOOS != "windows" {
		sharedInfo, _ := os.Stat(sharedDir)
		if sharedInfo.Mode().Perm() != 0o755 {
			t.Fatalf("pre-existing shared dir mode mutated to %o", sharedInfo.Mode().Perm())
		}
		expInfo, _ := os.Stat(exportPath)
		if expInfo.Mode().Perm() != 0o600 {
			t.Fatalf("export file mode = %o, want 0600", expInfo.Mode().Perm())
		}
	}

	// PID file write & safe own-PID removal
	pidPath := filepath.Join(tmpDir, "proxy.pid")
	if err := WritePIDFile(pidPath); err != nil {
		t.Fatalf("WritePIDFile failed: %v", err)
	}
	pidBytes, _ := os.ReadFile(pidPath)
	if strings.TrimSpace(string(pidBytes)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("PID file mismatch: %q", string(pidBytes))
	}
	RemoveOwnPIDFile(pidPath)
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("expected own PID file removed")
	}

	// Foreign PID file must NOT be removed
	if err := os.WriteFile(pidPath, []byte("99999999\n"), 0o600); err != nil {
		t.Fatalf("write foreign pid: %v", err)
	}
	RemoveOwnPIDFile(pidPath)
	if got, err := os.ReadFile(pidPath); err != nil || !bytes.Contains(got, []byte("99999999")) {
		t.Fatalf("foreign PID file should not be removed")
	}
}

func TestCryptoHardeningBoundsDirectoryAndWindowsMetaACL(t *testing.T) {
	// PBKDF2 bounds & overflow guard
	if got := PBKDF2SHA256([]byte("pw"), []byte("salt"), 0, 32); got != nil {
		t.Fatalf("expected nil for iter=0")
	}
	if got := PBKDF2SHA256([]byte("pw"), []byte("salt"), 1, 0); got != nil {
		t.Fatalf("expected nil for keyLen=0")
	}
	if got := PBKDF2SHA256([]byte("pw"), []byte("salt"), 1, 100*1024*1024); got != nil {
		t.Fatalf("expected nil for excessive keyLen")
	}
	if got := PBKDF2SHA256([]byte("pw"), []byte("salt"), 1, 48); len(got) != 48 {
		t.Fatalf("expected 48-byte PBKDF2 output, got %d", len(got))
	}

	// Direct DecryptBundle rejects oversized ciphertext BEFORE decoding
	hugeCT := strings.Repeat("A", ((MaxBundleBytes+TagBytes+100)/3+1)*4)
	oversizedBundle := map[string]any{
		"format":     BundleFormat,
		"version":    1,
		"encrypted":  true,
		"kdf":        BundleKDF,
		"iterations": MinPBKDF2Iterations,
		"salt":       base64.StdEncoding.EncodeToString(make([]byte, SaltBytes)),
		"cipher":     BundleCipher,
		"iv":         base64.StdEncoding.EncodeToString(make([]byte, IVBytes)),
		"ciphertext": hugeCT,
	}
	if _, err := DecryptBundle(oversizedBundle, "pw"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "maximum allowed size") {
		t.Fatalf("expected ErrBundleTooLarge for oversized ciphertext, got %v", err)
	}

	// LoadStoredState rejects directory path cleanly
	dirPath := t.TempDir()
	if _, err := LoadStoredState(dirPath); err == nil || !strings.Contains(strings.ToLower(err.Error()), "directory") {
		t.Fatalf("expected directory error from LoadStoredState, got %v", err)
	}

	// statFileMeta(nil) safe
	if m := statFileMeta(nil); m.size != 0 || m.ino != 0 {
		t.Fatalf("statFileMeta(nil) unexpected: %+v", m)
	}

	// Atomic same-length replacement yields distinct file index on Windows and Unix
	cfgPath := filepath.Join(dirPath, "same-len.json")
	cfg1 := map[string]any{
		"schemaVersion": 2,
		"enabled":       true,
		"profiles": []any{
			map[string]any{"id": "p1", "providerId": "openai", "apiKey": "sk-key-aaaa1111", "baseUrl": "https://api.openai.com/v1"},
		},
	}
	cfg2 := map[string]any{
		"schemaVersion": 2,
		"enabled":       true,
		"profiles": []any{
			map[string]any{"id": "p1", "providerId": "openai", "apiKey": "sk-key-bbbb2222", "baseUrl": "https://api.openai.com/v1"},
		},
	}
	if _, err := SaveStoredState(cfgPath, cfg1, map[string]int{}); err != nil {
		t.Fatalf("SaveStoredState 1: %v", err)
	}
	st1, err := LoadStoredState(cfgPath)
	if err != nil {
		t.Fatalf("LoadStoredState 1: %v", err)
	}
	if _, err := SaveStoredState(cfgPath, cfg2, map[string]int{}); err != nil {
		t.Fatalf("SaveStoredState 2: %v", err)
	}
	st2, err := LoadStoredState(cfgPath)
	if err != nil {
		t.Fatalf("LoadStoredState 2: %v", err)
	}
	if st1.Ino == 0 || st2.Ino == 0 {
		t.Fatalf("expected non-zero file index (ino) on %s, got st1=%d st2=%d", runtime.GOOS, st1.Ino, st2.Ino)
	}
	if st1.Ino == st2.Ino && st1.MtimeNs == st2.MtimeNs && st1.CtimeNs == st2.CtimeNs && st1.Size == st2.Size {
		t.Fatalf("expected atomic rename to change metadata even for same-length file")
	}

	if runtime.GOOS == "windows" {
		if WindowsACLPrincipal() == "" {
			t.Fatalf("expected non-empty WindowsACLPrincipal on Windows")
		}
		aclFile := filepath.Join(dirPath, "acl-test.txt")
		if err := os.WriteFile(aclFile, []byte("secret"), 0o600); err != nil {
			t.Fatalf("write aclFile: %v", err)
		}
		if !EnforceWindowsUserOnlyACL(aclFile, false) {
			t.Fatalf("EnforceWindowsUserOnlyACL(file) returned false")
		}
		aclSubdir := filepath.Join(dirPath, "acl-dir")
		if err := os.Mkdir(aclSubdir, 0o700); err != nil {
			t.Fatalf("mkdir aclSubdir: %v", err)
		}
		if !EnforceWindowsUserOnlyACL(aclSubdir, true) {
			t.Fatalf("EnforceWindowsUserOnlyACL(dir) returned false")
		}
	}
}
