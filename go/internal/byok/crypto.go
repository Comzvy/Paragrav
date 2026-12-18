package byok

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Bundle and local storage format constants matching bundle-crypto.mjs & WebCrypto.
const (
	BundleFormat            = "agy-byok-bundle-v1"
	BundleVersion           = 1
	BundleKDF               = "PBKDF2-SHA256"
	BundleCipher            = "AES-256-GCM"
	DefaultPBKDF2Iterations = 200_000
	MinPBKDF2Iterations     = 100_000
	MaxPBKDF2Iterations     = 2_000_000
	MaxBundleBytes          = 2 * 1024 * 1024
	SaltBytes               = 16
	IVBytes                 = 12
	TagBytes                = 16
	KeyBytes                = 32
	LocalStateFormat        = "agy-byok-desktop-state-v1"
)

var strictBase64Re = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)

// PlainBundle is an unencrypted `agy-byok-bundle-v1` envelope.
type PlainBundle struct {
	Format     string         `json:"format"`
	Version    int            `json:"version"`
	Encrypted  bool           `json:"encrypted"`
	ExportedAt string         `json:"exportedAt"`
	Config     map[string]any `json:"config"`
	SlotMap    map[string]int `json:"slotMap"`
}

// EncryptedBundle is an encrypted `agy-byok-bundle-v1` envelope compatible byte-for-byte with WebCrypto.
type EncryptedBundle struct {
	Format     string `json:"format"`
	Version    int    `json:"version"`
	Encrypted  bool   `json:"encrypted"`
	ExportedAt string `json:"exportedAt"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
	Cipher     string `json:"cipher"`
	IV         string `json:"iv"`
	Ciphertext string `json:"ciphertext"`
}

// LocalStateEnvelope is the on-disk `agy-byok-desktop-state-v1` wrapper.
type LocalStateEnvelope struct {
	Format    string         `json:"format"`
	Version   int            `json:"version"`
	UpdatedAt string         `json:"updatedAt"`
	Config    map[string]any `json:"config"`
	SlotMap   map[string]int `json:"slotMap"`
}

// EncryptBundleOptions configures EncryptBundle.
type EncryptBundleOptions struct {
	Config     map[string]any
	SlotMap    map[string]int
	Passphrase string
	ExportedAt string
	Iterations int
	Salt       []byte
	IV         []byte
}

// DecryptedPayload holds the normalized config and slotMap extracted from an encrypted bundle.
type DecryptedPayload struct {
	Config  map[string]any
	SlotMap map[string]int
}

// ImportResult is returned by ParseImportInput and ParseImportObject.
type ImportResult struct {
	Config       map[string]any
	SlotMap      map[string]int
	SourceFormat string
	Encrypted    bool
	ExportedAt   string
}

// StoredState represents the loaded on-disk state and metadata used for live-reload detection.
type StoredState struct {
	Config     map[string]any
	SlotMap    map[string]int
	Exists     bool
	FilePath   string
	MtimeNs    int64
	CtimeNs    int64
	Size       int64
	Ino        uint64
	ConfigHash string
}

// SaveResult describes an atomic state write.
type SaveResult struct {
	FilePath   string
	ConfigHash string
}

type fileMeta struct {
	mtimeNs int64
	ctimeNs int64
	size    int64
	ino     uint64
}

// ErrBundleTooLarge signals a bundle or decrypted payload exceeding MaxBundleBytes.
var ErrBundleTooLarge = errors.New("bundle payload exceeds maximum allowed size")

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// PBKDF2SHA256 implements RFC 2898 / RFC 8018 PBKDF2-HMAC-SHA256 using Go stdlib only.
func PBKDF2SHA256(password, salt []byte, iter, keyLen int) []byte {
	const (
		hashLen      = sha256.Size
		maxPBKDF2Len = 64 * 1024 * 1024
	)
	if iter <= 0 || keyLen <= 0 || keyLen > maxPBKDF2Len {
		return nil
	}
	numBlocks := (keyLen-1)/hashLen + 1
	dk := make([]byte, 0, numBlocks*hashLen)
	var blockBuf [4]byte
	u := make([]byte, hashLen)
	t := make([]byte, hashLen)
	defer func() {
		zeroBytes(u)
		zeroBytes(t)
	}()

	prf := hmac.New(sha256.New, password)
	for block := 1; block <= numBlocks; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(blockBuf[:], uint32(block))
		prf.Write(blockBuf[:])
		u = prf.Sum(u[:0])
		copy(t, u)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for x := 0; x < hashLen; x++ {
				t[x] ^= u[x]
			}
		}
		dk = append(dk, t...)
	}
	if len(dk) > keyLen {
		zeroBytes(dk[keyLen:])
	}
	return dk[:keyLen]
}

func decodeStrictBase64(val any, fieldName string, maxDecodedBytes int) ([]byte, error) {
	s, ok := val.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return nil, fmt.Errorf("Invalid bundle: missing base64 field %q", fieldName)
	}
	cleaned := strings.TrimSpace(s)
	if maxDecodedBytes > 0 {
		maxEncodedLen := ((maxDecodedBytes + 2) / 3) * 4
		if len(cleaned) > maxEncodedLen {
			return nil, fmt.Errorf("Encrypted bundle field %q exceeds maximum allowed size (%d bytes): %w", fieldName, maxDecodedBytes, ErrBundleTooLarge)
		}
	}
	if !strictBase64Re.MatchString(cleaned) || len(cleaned)%4 != 0 {
		return nil, fmt.Errorf("Invalid bundle: malformed base64 field %q", fieldName)
	}
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("Invalid bundle: malformed base64 field %q", fieldName)
	}
	return decoded, nil
}

func validateConfigShape(cfg map[string]any) error {
	if cfg == nil {
		return errors.New("Invalid config: expected a JSON object")
	}
	if rawProfiles, has := cfg["profiles"]; has && rawProfiles != nil {
		if _, ok := rawProfiles.([]any); !ok {
			return errors.New(`Invalid config: "profiles" must be an array`)
		}
	}
	if rawProviders, has := cfg["providers"]; has && rawProviders != nil {
		if _, ok := rawProviders.(map[string]any); !ok {
			return errors.New(`Invalid config: "providers" must be an object`)
		}
	}

	_, hasProfiles := cfg["profiles"].([]any)
	_, hasProviders := cfg["providers"].(map[string]any)
	_, hasEnabled := cfg["enabled"].(bool)
	_, hasActiveProvider := cfg["activeProvider"].(string)
	_, hasSchemaVersion := asFloat(cfg["schemaVersion"])
	if !hasProfiles && !hasProviders && !hasEnabled && !hasActiveProvider && !hasSchemaVersion {
		return errors.New("Invalid config: missing profiles/providers fields")
	}

	if profiles, ok := cfg["profiles"].([]any); ok {
		for i, item := range profiles {
			p, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("Invalid config: profiles[%d] must be an object", i)
			}
			if rawModels, has := p["models"]; has && rawModels != nil {
				if _, ok := rawModels.([]any); !ok {
					return fmt.Errorf("Invalid config: profiles[%d].models must be an array", i)
				}
			}
			if bu := strings.TrimSpace(asString(p["baseUrl"])); bu != "" {
				if _, err := ValidateUpstreamURL(bu, 0); err != nil {
					return err
				}
			}
		}
	}
	if providers, ok := cfg["providers"].(map[string]any); ok {
		for k, rawProv := range providers {
			if IsDangerousPropKey(k) {
				continue
			}
			prov, ok := rawProv.(map[string]any)
			if !ok {
				continue
			}
			if bu := strings.TrimSpace(asString(prov["baseUrl"])); bu != "" {
				if _, err := ValidateUpstreamURL(bu, 0); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func extractConfigAndSlotMapFromInner(innerObj map[string]any) (*DecryptedPayload, error) {
	if innerObj == nil {
		return nil, errors.New("Invalid bundle payload: expected JSON object")
	}
	// Canonical `{ config, slotMap }` or nested plaintext `agy-byok-bundle-v1`
	if cfgObj, ok := innerObj["config"].(map[string]any); ok && cfgObj != nil {
		if err := validateConfigShape(cfgObj); err != nil {
			return nil, err
		}
		var rawSlotMap map[string]any
		if sm, ok := innerObj["slotMap"].(map[string]any); ok {
			rawSlotMap = sm
		}
		return &DecryptedPayload{
			Config:  MigrateAndNormalizeConfig(cfgObj),
			SlotMap: SanitizeSlotMap(rawSlotMap),
		}, nil
	}
	// Raw `config_json_v1` fallback
	if err := validateConfigShape(innerObj); err != nil {
		return nil, err
	}
	return &DecryptedPayload{
		Config:  MigrateAndNormalizeConfig(innerObj),
		SlotMap: map[string]int{},
	}, nil
}

// CreatePlainBundle constructs a validated plaintext `agy-byok-bundle-v1` envelope.
func CreatePlainBundle(config map[string]any, slotMap map[string]int, exportedAt string) (*PlainBundle, error) {
	sanitized, err := SanitizeJSONTree(config, 0)
	if err != nil {
		return nil, err
	}
	safeConfig, ok := sanitized.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid config: expected a JSON object")
	}
	if err := validateConfigShape(safeConfig); err != nil {
		return nil, err
	}
	if exportedAt == "" {
		exportedAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return &PlainBundle{
		Format:     BundleFormat,
		Version:    BundleVersion,
		Encrypted:  false,
		ExportedAt: exportedAt,
		Config:     MigrateAndNormalizeConfig(safeConfig),
		SlotMap:    SanitizeSlotMapInt(slotMap),
	}, nil
}

// EncryptBundle encrypts `{ config, slotMap }` into an `agy-byok-bundle-v1` envelope
// byte-for-byte compatible with WebCrypto PBKDF2-SHA256 + AES-256-GCM.
func EncryptBundle(opts EncryptBundleOptions) (*EncryptedBundle, error) {
	sanitized, err := SanitizeJSONTree(opts.Config, 0)
	if err != nil {
		return nil, err
	}
	safeConfig, ok := sanitized.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid config: expected a JSON object")
	}
	if err := validateConfigShape(safeConfig); err != nil {
		return nil, err
	}
	if opts.Passphrase == "" {
		return nil, errors.New("Passphrase is required for encrypted bundle export")
	}
	iterations := opts.Iterations
	if iterations == 0 {
		iterations = DefaultPBKDF2Iterations
	}
	if iterations < MinPBKDF2Iterations || iterations > MaxPBKDF2Iterations {
		return nil, fmt.Errorf("Invalid PBKDF2 iterations: expected integer in [%d, %d]", MinPBKDF2Iterations, MaxPBKDF2Iterations)
	}

	var saltBuf []byte
	if opts.Salt != nil {
		if len(opts.Salt) != SaltBytes {
			return nil, fmt.Errorf("Salt must be exactly %d bytes", SaltBytes)
		}
		saltBuf = make([]byte, SaltBytes)
		copy(saltBuf, opts.Salt)
	} else {
		saltBuf = make([]byte, SaltBytes)
		if _, err := rand.Read(saltBuf); err != nil {
			return nil, fmt.Errorf("Failed to generate random salt: %w", err)
		}
	}

	var ivBuf []byte
	if opts.IV != nil {
		if len(opts.IV) != IVBytes {
			return nil, fmt.Errorf("IV must be exactly %d bytes", IVBytes)
		}
		ivBuf = make([]byte, IVBytes)
		copy(ivBuf, opts.IV)
	} else {
		ivBuf = make([]byte, IVBytes)
		if _, err := rand.Read(ivBuf); err != nil {
			return nil, fmt.Errorf("Failed to generate random IV: %w", err)
		}
	}

	type innerBundlePayload struct {
		Config  map[string]any `json:"config"`
		SlotMap map[string]int `json:"slotMap"`
	}
	inner := innerBundlePayload{
		Config:  MigrateAndNormalizeConfig(safeConfig),
		SlotMap: SanitizeSlotMapInt(opts.SlotMap),
	}
	plaintext, err := marshalJSONNoEscape(inner)
	if err != nil {
		return nil, fmt.Errorf("Failed to serialize bundle payload: %w", err)
	}
	defer zeroBytes(plaintext)

	if len(plaintext) > MaxBundleBytes {
		return nil, fmt.Errorf("Bundle payload exceeds maximum allowed size (%d bytes): %w", MaxBundleBytes, ErrBundleTooLarge)
	}

	passBuf := []byte(opts.Passphrase)
	defer zeroBytes(passBuf)

	key := PBKDF2SHA256(passBuf, saltBuf, iterations, KeyBytes)
	defer zeroBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("AES cipher init failed: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("AES-GCM init failed: %w", err)
	}
	combined := gcm.Seal(nil, ivBuf, plaintext, nil)

	exportedAt := opts.ExportedAt
	if exportedAt == "" {
		exportedAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	}

	return &EncryptedBundle{
		Format:     BundleFormat,
		Version:    BundleVersion,
		Encrypted:  true,
		ExportedAt: exportedAt,
		KDF:        BundleKDF,
		Iterations: iterations,
		Salt:       base64.StdEncoding.EncodeToString(saltBuf),
		Cipher:     BundleCipher,
		IV:         base64.StdEncoding.EncodeToString(ivBuf),
		Ciphertext: base64.StdEncoding.EncodeToString(combined),
	}, nil
}

// DecryptBundle decrypts an encrypted `agy-byok-bundle-v1` object (WebCrypto ciphertext||16B_tag layout).
func DecryptBundle(bundleObj map[string]any, passphrase string) (*DecryptedPayload, error) {
	if bundleObj == nil {
		return nil, errors.New("Invalid bundle: expected JSON object")
	}
	format := asString(bundleObj["format"])
	if format != BundleFormat {
		if format == "" {
			format = "(missing)"
		}
		return nil, fmt.Errorf("Unsupported bundle format: %s", format)
	}
	version, okVer := asExactInt(bundleObj["version"])
	if !okVer || version != BundleVersion {
		return nil, fmt.Errorf("Unsupported bundle version: %v", bundleObj["version"])
	}
	if enc, ok := bundleObj["encrypted"].(bool); !ok || !enc {
		return nil, errors.New("Bundle is not marked as encrypted")
	}
	kdf := asString(bundleObj["kdf"])
	if kdf != BundleKDF {
		if kdf == "" {
			kdf = "(missing)"
		}
		return nil, fmt.Errorf("Unsupported KDF: %s", kdf)
	}
	cipherName := asString(bundleObj["cipher"])
	if cipherName != BundleCipher {
		if cipherName == "" {
			cipherName = "(missing)"
		}
		return nil, fmt.Errorf("Unsupported cipher: %s", cipherName)
	}
	iterations, okIter := asExactInt(bundleObj["iterations"])
	if !okIter || iterations < MinPBKDF2Iterations || iterations > MaxPBKDF2Iterations {
		return nil, fmt.Errorf("Unsupported PBKDF2 iteration count: %v", bundleObj["iterations"])
	}
	if passphrase == "" {
		return nil, errors.New("Passphrase is required to decrypt this encrypted bundle")
	}

	saltBuf, err := decodeStrictBase64(bundleObj["salt"], "salt", 1024)
	if err != nil {
		return nil, err
	}
	ivBuf, err := decodeStrictBase64(bundleObj["iv"], "iv", 1024)
	if err != nil {
		return nil, err
	}
	combinedBuf, err := decodeStrictBase64(bundleObj["ciphertext"], "ciphertext", MaxBundleBytes+TagBytes)
	if err != nil {
		return nil, err
	}
	if len(saltBuf) != SaltBytes {
		return nil, fmt.Errorf("Invalid bundle salt length: expected %d bytes, got %d", SaltBytes, len(saltBuf))
	}
	if len(ivBuf) != IVBytes {
		return nil, fmt.Errorf("Invalid bundle IV length: expected %d bytes, got %d", IVBytes, len(ivBuf))
	}
	if len(combinedBuf) < TagBytes {
		return nil, errors.New("Invalid bundle ciphertext: shorter than 16-byte GCM auth tag")
	}
	if len(combinedBuf) > MaxBundleBytes+TagBytes {
		return nil, fmt.Errorf("Encrypted bundle payload exceeds maximum allowed size (%d bytes): %w", MaxBundleBytes, ErrBundleTooLarge)
	}

	passBuf := []byte(passphrase)
	defer zeroBytes(passBuf)

	key := PBKDF2SHA256(passBuf, saltBuf, iterations, KeyBytes)
	defer zeroBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.New("Decryption failed: wrong passphrase or corrupted bundle")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("Decryption failed: wrong passphrase or corrupted bundle")
	}
	plainBuf, err := gcm.Open(nil, ivBuf, combinedBuf, nil)
	if err != nil {
		return nil, errors.New("Decryption failed: wrong passphrase or corrupted bundle")
	}
	defer zeroBytes(plainBuf)

	if len(plainBuf) > MaxBundleBytes {
		return nil, fmt.Errorf("Decrypted bundle payload exceeds maximum allowed size (%d bytes): %w", MaxBundleBytes, ErrBundleTooLarge)
	}

	var parsedRaw any
	if err := json.Unmarshal(plainBuf, &parsedRaw); err != nil {
		return nil, errors.New("Decrypted bundle payload is not valid JSON")
	}
	sanitized, err := SanitizeJSONTree(parsedRaw, 0)
	if err != nil {
		return nil, err
	}
	innerObj, ok := sanitized.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid bundle payload: expected JSON object")
	}
	return extractConfigAndSlotMapFromInner(innerObj)
}

// ParseImportInput parses a JSON string representing an encrypted/plaintext `agy-byok-bundle-v1`,
// local `agy-byok-desktop-state-v1`, or raw Android `config_json_v1`.
func ParseImportInput(rawText, passphrase string) (*ImportResult, error) {
	if len(rawText) > MaxBundleBytes {
		return nil, fmt.Errorf("Input bundle exceeds maximum allowed size (%d bytes): %w", MaxBundleBytes, ErrBundleTooLarge)
	}
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" {
		return nil, errors.New("Input bundle is empty")
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return nil, fmt.Errorf("Input is not valid JSON: %v", err)
	}
	rootObj, ok := parsed.(map[string]any)
	if !ok || rootObj == nil {
		return nil, errors.New("Bundle root must be a JSON object")
	}
	return ParseImportObject(rootObj, passphrase)
}

// ParseImportObject parses an already-decoded JSON object using the same format dispatch as ParseImportInput.
func ParseImportObject(rawObj map[string]any, passphrase string) (*ImportResult, error) {
	if rawObj == nil {
		return nil, errors.New("Bundle root must be a JSON object")
	}
	sanitized, err := SanitizeJSONTree(rawObj, 0)
	if err != nil {
		return nil, err
	}
	obj, ok := sanitized.(map[string]any)
	if !ok || obj == nil {
		return nil, errors.New("Bundle root must be a JSON object")
	}

	format := asString(obj["format"])
	if format == BundleFormat {
		ver, okVer := asExactInt(obj["version"])
		if !okVer || ver != BundleVersion {
			return nil, fmt.Errorf("Unsupported bundle version: %v", obj["version"])
		}
		enc, hasBool := obj["encrypted"].(bool)
		if !hasBool {
			return nil, errors.New(`Bundle is missing boolean "encrypted" field`)
		}
		if enc {
			dec, err := DecryptBundle(obj, passphrase)
			if err != nil {
				return nil, err
			}
			return &ImportResult{
				Config:       dec.Config,
				SlotMap:      dec.SlotMap,
				SourceFormat: BundleFormat,
				Encrypted:    true,
				ExportedAt:   asString(obj["exportedAt"]),
			}, nil
		}
		cfgObj, ok := obj["config"].(map[string]any)
		if !ok || cfgObj == nil {
			return nil, errors.New(`Plaintext bundle is missing "config" object`)
		}
		if err := validateConfigShape(cfgObj); err != nil {
			return nil, err
		}
		rawSM, _ := obj["slotMap"].(map[string]any)
		return &ImportResult{
			Config:       MigrateAndNormalizeConfig(cfgObj),
			SlotMap:      SanitizeSlotMap(rawSM),
			SourceFormat: BundleFormat,
			Encrypted:    false,
			ExportedAt:   asString(obj["exportedAt"]),
		}, nil
	}

	if format == LocalStateFormat {
		cfgObj, ok := obj["config"].(map[string]any)
		if !ok || cfgObj == nil {
			return nil, errors.New(`Invalid desktop state: missing "config" object`)
		}
		if err := validateConfigShape(cfgObj); err != nil {
			return nil, err
		}
		rawSM, _ := obj["slotMap"].(map[string]any)
		return &ImportResult{
			Config:       MigrateAndNormalizeConfig(cfgObj),
			SlotMap:      SanitizeSlotMap(rawSM),
			SourceFormat: LocalStateFormat,
			Encrypted:    false,
			ExportedAt:   asString(obj["updatedAt"]),
		}, nil
	}

	if rawFmt, hasFmt := obj["format"]; hasFmt && rawFmt != nil && rawFmt != "" {
		return nil, fmt.Errorf("Unsupported bundle format: %v", rawFmt)
	}

	// Raw config_json_v1
	if err := validateConfigShape(obj); err != nil {
		return nil, err
	}
	return &ImportResult{
		Config:       MigrateAndNormalizeConfig(obj),
		SlotMap:      map[string]int{},
		SourceFormat: "raw-config",
		Encrypted:    false,
		ExportedAt:   "",
	}, nil
}

// IsEncryptedBundleObject returns true when obj is an encrypted `agy-byok-bundle-v1` envelope.
func IsEncryptedBundleObject(obj map[string]any) bool {
	if obj == nil {
		return false
	}
	enc, ok := obj["encrypted"].(bool)
	return ok && enc && asString(obj["format"]) == BundleFormat
}

// GetDefaultConfigPath resolves the OS-appropriate config file path, honoring env overrides.
func GetDefaultConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("AGY_BYOK_CONFIG_PATH")); p != "" {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	if d := strings.TrimSpace(os.Getenv("AGY_BYOK_CONFIG_DIR")); d != "" {
		if abs, err := filepath.Abs(d); err == nil {
			return filepath.Join(abs, "config.json")
		}
		return filepath.Join(d, "config.json")
	}
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "agy-desktop-byok", "config.json")
		}
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		if abs, err := filepath.Abs(xdg); err == nil {
			return filepath.Join(abs, "agy-desktop-byok", "config.json")
		}
		return filepath.Join(xdg, "agy-desktop-byok", "config.json")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return filepath.Join(home, ".config", "agy-desktop-byok", "config.json")
}

func isDedicatedSecretDir(baseName string) bool {
	return baseName == "agy-remote-byok" || baseName == "agy-desktop-byok"
}

func hardenSecretFile(filePath string) {
	enforcePosixMode(filePath, 0o600)
	EnforceWindowsUserOnlyACL(filePath, false)
}

func ensureParentDir(dir string, chmodDedicated bool) error {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = dir
	}

	// Collect any non-existent directories before MkdirAll so we ONLY chmod newly created directories.
	var toCreate []string
	cur := absDir
	for depth := 0; depth < 64; depth++ {
		if _, statErr := os.Stat(cur); statErr == nil {
			break
		} else if !errors.Is(statErr, os.ErrNotExist) {
			break
		}
		toCreate = append(toCreate, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}

	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return err
	}

	if len(toCreate) > 0 {
		for i := len(toCreate) - 1; i >= 0; i-- {
			enforcePosixMode(toCreate[i], 0o700)
		}
		EnforceWindowsUserOnlyACL(absDir, true)
	} else if chmodDedicated && isDedicatedSecretDir(filepath.Base(absDir)) {
		enforcePosixMode(absDir, 0o700)
		EnforceWindowsUserOnlyACL(absDir, true)
	}
	return nil
}

func renameAtomic(tmpPath, resolved string) error {
	err := os.Rename(tmpPath, resolved)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	// On Windows, concurrent readers or antivirus scanners can briefly hold the
	// destination path open and cause transient MoveFileExW sharing violations.
	backoff := 10 * time.Millisecond
	for attempt := 0; attempt < 4; attempt++ {
		time.Sleep(backoff)
		backoff *= 2
		if err = os.Rename(tmpPath, resolved); err == nil {
			return nil
		}
	}
	return err
}

func writeAtomicSecretBytes(resolved string, data []byte, chmodDedicated bool) error {
	dir := filepath.Dir(resolved)
	if err := ensureParentDir(dir, chmodDedicated); err != nil {
		return err
	}
	rnd := make([]byte, 12)
	if _, err := rand.Read(rnd); err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.tmp.%d.%s", resolved, os.Getpid(), hex.EncodeToString(rnd))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	createdTmp := true
	defer func() {
		if createdTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	// Harden temp file BEFORE rename: on Windows rename replaces the destination inode and drops previous ACLs.
	hardenSecretFile(tmpPath)
	if err := renameAtomic(tmpPath, resolved); err != nil {
		return err
	}
	createdTmp = false
	hardenSecretFile(resolved)
	return nil
}

// SaveStoredState atomically writes local BYOK state (`config` + `slotMap`) with 0600 permissions
// and returns the resolved path and SHA-256 hex configHash.
func SaveStoredState(filePath string, config map[string]any, slotMap map[string]int) (*SaveResult, error) {
	target := filePath
	if target == "" {
		target = GetDefaultConfigPath()
	}
	resolved, err := filepath.Abs(target)
	if err != nil {
		resolved = target
	}
	sanitized, err := SanitizeJSONTree(config, 0)
	if err != nil {
		return nil, err
	}
	safeConfig, _ := sanitized.(map[string]any)
	env := LocalStateEnvelope{
		Format:    LocalStateFormat,
		Version:   1,
		UpdatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Config:    MigrateAndNormalizeConfig(safeConfig),
		SlotMap:   SanitizeSlotMapInt(slotMap),
	}
	data, err := marshalJSONIndentNoEscape(env)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(data)
	sum := sha256.Sum256(data)
	configHash := hex.EncodeToString(sum[:])
	if err := writeAtomicSecretBytes(resolved, data, true); err != nil {
		return nil, err
	}
	return &SaveResult{
		FilePath:   resolved,
		ConfigHash: configHash,
	}, nil
}

// WriteSecretJSONFile atomically writes an arbitrary secret-bearing JSON value with 0600 permissions.
func WriteSecretJSONFile(filePath string, obj any) (string, error) {
	resolved, err := filepath.Abs(filePath)
	if err != nil {
		resolved = filePath
	}
	data, err := marshalJSONIndentNoEscape(obj)
	if err != nil {
		return "", err
	}
	defer zeroBytes(data)
	if err := writeAtomicSecretBytes(resolved, data, false); err != nil {
		return "", err
	}
	return resolved, nil
}

// LoadStoredState loads state from disk (supports local state wrapper, plaintext bundle, or raw config).
func LoadStoredState(filePath string) (*StoredState, error) {
	target := filePath
	if target == "" {
		target = GetDefaultConfigPath()
	}
	resolved, err := filepath.Abs(target)
	if err != nil {
		resolved = target
	}
	f, err := os.Open(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &StoredState{
				Config:   MigrateAndNormalizeConfig(nil),
				SlotMap:  map[string]int{},
				Exists:   false,
				FilePath: resolved,
			}, nil
		}
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("Stored config path is a directory: %s", resolved)
	}
	if info.Size() > MaxBundleBytes {
		return nil, fmt.Errorf("Stored config file exceeds maximum allowed size (%d bytes): %s", MaxBundleBytes, resolved)
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxBundleBytes+1))
	if err != nil {
		return nil, err
	}
	defer zeroBytes(raw)
	if len(raw) > MaxBundleBytes {
		return nil, fmt.Errorf("Stored config file exceeds maximum allowed size (%d bytes): %s", MaxBundleBytes, resolved)
	}
	sum := sha256.Sum256(raw)
	configHash := hex.EncodeToString(sum[:])

	parsed, err := ParseImportInput(string(raw), "")
	if err != nil {
		return nil, err
	}
	meta := statPathMeta(resolved, info)
	return &StoredState{
		Config:     parsed.Config,
		SlotMap:    parsed.SlotMap,
		Exists:     true,
		FilePath:   resolved,
		MtimeNs:    meta.mtimeNs,
		CtimeNs:    meta.ctimeNs,
		Size:       meta.size,
		Ino:        meta.ino,
		ConfigHash: configHash,
	}, nil
}

// WritePIDFile atomically writes the current process PID with 0600 permissions.
func WritePIDFile(pidFile string) error {
	if strings.TrimSpace(pidFile) == "" {
		return nil
	}
	resolved, err := filepath.Abs(pidFile)
	if err != nil {
		resolved = pidFile
	}
	data := []byte(strconv.Itoa(os.Getpid()) + "\n")
	return writeAtomicSecretBytes(resolved, data, false)
}

// RemoveOwnPIDFile removes pidFile only if it contains the current process's PID.
func RemoveOwnPIDFile(pidFile string) {
	if strings.TrimSpace(pidFile) == "" {
		return
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	if strings.TrimSpace(string(raw)) == strconv.Itoa(os.Getpid()) {
		_ = os.Remove(pidFile)
	}
}
