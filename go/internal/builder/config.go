package builder

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	versionNameAttrRe     = regexp.MustCompile(`android:versionName="[^"]*"`)
	versionCodeAttrRe     = regexp.MustCompile(`android:versionCode="[^"]*"`)
	manifestPackageAttrRe = regexp.MustCompile(`package="[^"]*"`)
	javaPkgIdentRe        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
)

// ConfigOptions configures Phase 01 config generation (01_gen_config.py port).
type ConfigOptions struct {
	ProjectRoot string
	BuildDir    string
	EnvFile     string
	SrcManifest string
	DevMode     bool
	IgnoreEnv   bool
}

// ConfigResult contains resolved values and generated file paths from GenConfig.
type ConfigResult struct {
	BuildConfigPath string
	GenXMLPath      string
	ManifestPath    string
	PkgBase         string
	AppID           string
	Port            string
	PortDev         string
	GatewayPort     string
	CoreVersion     string
	AppVersionName  string
	AppVersionCode  string
	OAuthScheme     string
	AppName         string
	MinAPI          string
	TargetSDK       string
	IsDev           bool
}

// ParseAppEnv parses a KEY=VALUE config file (e.g. config/app.env), stripping
// comments, surrounding whitespace, and enclosing double/single quotes.
func ParseAppEnv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	data := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if key != "" {
			data[key] = val
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}

func envOrDefault(m map[string]string, key, def string) string {
	if v, ok := m[key]; ok {
		return v
	}
	return def
}

func javaString(value string) string {
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func xmlEscape(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#x27;")
		default:
			b.WriteByte(value[i])
		}
	}
	return b.String()
}

// GenConfig generates BuildConfig.java, res/values/gen.xml, and a fail-closed
// dev-aware AndroidManifest.xml with version attributes rewritten from config/app.env.
func GenConfig(opts ConfigOptions) (*ConfigResult, error) {
	projectRoot := opts.ProjectRoot
	if projectRoot == "" {
		var err error
		projectRoot, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	}
	buildDir := opts.BuildDir
	if buildDir == "" {
		buildDir = filepath.Join(projectRoot, "build")
	}
	envFile := opts.EnvFile
	if envFile == "" {
		envFile = filepath.Join(projectRoot, "config", "app.env")
	}
	srcManifest := opts.SrcManifest
	if srcManifest == "" {
		srcManifest = filepath.Join(projectRoot, "app", "src", "main", "AndroidManifest.xml")
	}

	envMap := make(map[string]string)
	if _, err := os.Stat(envFile); err == nil {
		parsed, parseErr := ParseAppEnv(envFile)
		if parseErr != nil {
			return nil, parseErr
		}
		envMap = parsed
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	isDev := opts.DevMode || (!opts.IgnoreEnv && os.Getenv("DEV_MODE") == "1")

	pkgBase := envOrDefault(envMap, "PKG", "com.paragrav")
	appID := pkgBase
	if isDev {
		appID = envOrDefault(envMap, "PKG_DEV", "com.paragrav.dev")
	}
	portDev := envOrDefault(envMap, "PORT_DEV", "45258")
	port := envOrDefault(envMap, "PORT", "45257")
	if isDev {
		port = portDev
	}
	gwPort := envOrDefault(envMap, "GATEWAY_PORT", "45260")
	if isDev {
		gwPort = envOrDefault(envMap, "GATEWAY_PORT_DEV", "45261")
	}
	coreVersion := envOrDefault(envMap, "CORE_VERSION", "2.11.0")
	appVersionName := envOrDefault(envMap, "APP_VERSION_NAME", "2.4.1")
	appVersionCode := envOrDefault(envMap, "APP_VERSION_CODE", "17")
	oauthScheme := envOrDefault(envMap, "OAUTH_SCHEME", "antigravity")
	appName := envOrDefault(envMap, "APP_NAME", "Paragrav")
	if isDev {
		appName = envOrDefault(envMap, "APP_NAME_DEV", "Paragrav Dev")
	}
	minAPI := envOrDefault(envMap, "MIN_API", "24")
	targetSDK := envOrDefault(envMap, "TARGET_SDK", "28")
	isDebug := "false"
	if isDev {
		isDebug = "true"
	}

	if !javaPkgIdentRe.MatchString(pkgBase) {
		return nil, fmt.Errorf("invalid PKG identifier in app.env: %q", pkgBase)
	}
	if !javaPkgIdentRe.MatchString(appID) {
		return nil, fmt.Errorf("invalid application ID in app.env: %q", appID)
	}
	for _, nf := range []struct{ k, v string }{
		{"PORT", port},
		{"PORT_DEV", portDev},
		{"GATEWAY_PORT", gwPort},
		{"APP_VERSION_CODE", appVersionCode},
		{"MIN_API", minAPI},
		{"TARGET_SDK", targetSDK},
	} {
		if !digitsOnlyRe.MatchString(nf.v) {
			return nil, fmt.Errorf("invalid integer value for %s in app.env: %q", nf.k, nf.v)
		}
	}

	pkgParts := append([]string{buildDir, "gen"}, strings.Split(pkgBase, ".")...)
	pkgDir := filepath.Join(pkgParts...)
	resValuesDir := filepath.Join(buildDir, "res", "values")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		return nil, fmt.Errorf("create gen package dir: %w", err)
	}
	if err := os.MkdirAll(resValuesDir, 0o755); err != nil {
		return nil, fmt.Errorf("create res values dir: %w", err)
	}

	// 1. BuildConfig.java (always in com.paragrav package for source/Kotlin compatibility)
	buildConfigPath := filepath.Join(pkgDir, "BuildConfig.java")
	var bc strings.Builder
	fmt.Fprintf(&bc, "package %s;\n\n", pkgBase)
	bc.WriteString("public final class BuildConfig {\n")
	bc.WriteString("    private BuildConfig() {}\n\n")
	fmt.Fprintf(&bc, "    public static final String APPLICATION_ID = %s;\n", javaString(appID))
	fmt.Fprintf(&bc, "    public static final int PORT = %s;\n", port)
	fmt.Fprintf(&bc, "    public static final int PORT_DEV = %s;\n", portDev)
	fmt.Fprintf(&bc, "    public static final int GATEWAY_PORT = %s;\n", gwPort)
	fmt.Fprintf(&bc, "    public static final String CORE_VERSION = %s;\n", javaString(coreVersion))
	fmt.Fprintf(&bc, "    public static final String APP_VERSION_NAME = %s;\n", javaString(appVersionName))
	fmt.Fprintf(&bc, "    public static final int APP_VERSION_CODE = %s;\n", appVersionCode)
	fmt.Fprintf(&bc, "    public static final String OAUTH_SCHEME = %s;\n", javaString(oauthScheme))
	fmt.Fprintf(&bc, "    public static final String APP_NAME = %s;\n", javaString(appName))
	fmt.Fprintf(&bc, "    public static final int MIN_API = %s;\n", minAPI)
	fmt.Fprintf(&bc, "    public static final int TARGET_SDK = %s;\n", targetSDK)
	fmt.Fprintf(&bc, "    public static final boolean DEBUG = %s;\n", isDebug)
	slimAPK := "false"
	if os.Getenv("AGY_SLIM_APK") == "1" {
		slimAPK = "true"
	}
	fmt.Fprintf(&bc, "    public static final boolean SLIM_APK = %s;\n", slimAPK)
	bc.WriteString("}\n")
	if err := os.WriteFile(buildConfigPath, []byte(bc.String()), 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", buildConfigPath, err)
	}

	// 2. gen.xml
	genXMLPath := filepath.Join(resValuesDir, "gen.xml")
	var gx strings.Builder
	gx.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	gx.WriteString("<resources>\n")
	fmt.Fprintf(&gx, "    <string name=\"app_name\">%s</string>\n", xmlEscape(appName))
	fmt.Fprintf(&gx, "    <integer name=\"https_server_port\">%s</integer>\n", port)
	fmt.Fprintf(&gx, "    <integer name=\"gateway_port\">%s</integer>\n", gwPort)
	fmt.Fprintf(&gx, "    <string name=\"oauth_scheme\">%s</string>\n", xmlEscape(oauthScheme))
	gx.WriteString("</resources>\n")
	if err := os.WriteFile(genXMLPath, []byte(gx.String()), 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", genXMLPath, err)
	}

	// 3. AndroidManifest.xml (fail-closed version rewrite + dev-aware substitutions)
	rawManifest, err := os.ReadFile(srcManifest)
	if err != nil {
		return nil, fmt.Errorf("read manifest template %s: %w", srcManifest, err)
	}
	content := string(rawManifest)
	content = strings.ReplaceAll(content, "${applicationId}", appID)

	nameSubs := len(versionNameAttrRe.FindAllStringIndex(content, -1))
	codeSubs := len(versionCodeAttrRe.FindAllStringIndex(content, -1))
	if nameSubs != 1 || codeSubs != 1 {
		return nil, fmt.Errorf(
			"[ERROR] %s: expected exactly one android:versionName and one android:versionCode attribute (got versionName=%d, versionCode=%d). Refusing to emit a manifest whose version was not rewritten from config/app.env",
			srcManifest, nameSubs, codeSubs,
		)
	}

	escapedAppID := xmlEscape(appID)
	escapedVersionName := xmlEscape(appVersionName)
	wantVersionName := fmt.Sprintf(`android:versionName="%s"`, escapedVersionName)
	wantVersionCode := fmt.Sprintf(`android:versionCode="%s"`, appVersionCode)
	content = versionNameAttrRe.ReplaceAllLiteralString(content, wantVersionName)
	content = versionCodeAttrRe.ReplaceAllLiteralString(content, wantVersionCode)

	if !strings.Contains(content, wantVersionName) || !strings.Contains(content, wantVersionCode) {
		return nil, fmt.Errorf(
			"[ERROR] %s: version rewrite to %s/%s did not take effect",
			srcManifest, appVersionName, appVersionCode,
		)
	}

	// AGP 8+ templates omit package="..." from <manifest> (using Gradle namespace),
	// whereas standalone aapt/aapt2 requires package="<appID>" on <manifest>.
	if manifestPackageAttrRe.MatchString(content) {
		content = manifestPackageAttrRe.ReplaceAllLiteralString(content, fmt.Sprintf(`package="%s"`, escapedAppID))
	} else {
		content = strings.Replace(content, "<manifest", fmt.Sprintf(`<manifest package="%s"`, escapedAppID), 1)
	}

	if isDev {
		content = strings.ReplaceAll(content, pkgBase+".permission.INTERNAL_BROADCAST", appID+".permission.INTERNAL_BROADCAST")
		if !strings.Contains(content, "android:debuggable=") {
			content = strings.Replace(content, "<application", `<application android:debuggable="true"`, 1)
		}
		fmt.Printf("[*] Configured DEV manifest: package=%s, debuggable=true\n", appID)
	}

	targetManifest := filepath.Join(buildDir, "AndroidManifest.xml")
	if err := os.WriteFile(targetManifest, []byte(content), 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", targetManifest, err)
	}

	fmt.Printf("[OK] Generated BuildConfig.java -> %s\n", buildConfigPath)
	fmt.Printf("[OK] Generated gen.xml -> %s\n", genXMLPath)
	fmt.Printf("[OK] Generated manifest -> %s\n", targetManifest)

	return &ConfigResult{
		BuildConfigPath: buildConfigPath,
		GenXMLPath:      genXMLPath,
		ManifestPath:    targetManifest,
		PkgBase:         pkgBase,
		AppID:           appID,
		Port:            port,
		PortDev:         portDev,
		GatewayPort:     gwPort,
		CoreVersion:     coreVersion,
		AppVersionName:  appVersionName,
		AppVersionCode:  appVersionCode,
		OAuthScheme:     oauthScheme,
		AppName:         appName,
		MinAPI:          minAPI,
		TargetSDK:       targetSDK,
		IsDev:           isDev,
	}, nil
}
