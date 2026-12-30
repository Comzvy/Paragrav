package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agy/internal/builder"
	"agy/internal/builder/webpatch"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		return cmdAPK(nil)
	}

	switch args[0] {
	case "help", "-h", "--help":
		printUsage()
		return 0
	case "apk":
		return cmdAPK(args[1:])
	case "rust":
		return cmdRust(args[1:])
	case "config":
		return cmdConfig(args[1:])
	case "stage":
		return cmdStage(args[1:])
	case "align":
		return cmdAlign(args[1:])
	case "sign":
		return cmdSign(args[1:])
	case "verify":
		return cmdVerify(args[1:])
	case "verify-elf":
		return cmdVerifyELF(args[1:])
	case "env":
		return cmdEnv(args[1:])
	case "web":
		return cmdWeb(args[1:])
	case "upstream":
		return cmdUpstream(args[1:])
	default:
		// If the first argument is a flag (e.g. `agy-build --dev`), default to `apk`.
		if strings.HasPrefix(args[0], "-") {
			return cmdAPK(args)
		}
		fmt.Fprintf(os.Stderr, "[ERROR] Unknown subcommand: %s\n", args[0])
		printUsage()
		return 2
	}
}

func printUsage() {
	fmt.Print(`Usage: agy-build [subcommand] [options]

Subcommands:
  apk (default)   Build, align, sign, and verify the Paragrav APK
                  Flags: --dev|-d, --bypass|--region-bypass, --no-bypass|--standard,
                         --prefix <name>, --out|-o <apk_path>, --gradle, --release|-r,
                         --skip-rust, --with-go, --allow-missing-node, --project-root <dir>
  rust            Build ARMv8.0-A Rust binaries & libagy_native.so + ELF hygiene audit
                  Flags: --with-lse-compat, --with-go, --skip-env-refresh, --project-root <dir>
  config          Generate BuildConfig.java, gen.xml, and AndroidManifest.xml
                  Flags: --dev|-d, --build-dir <dir>, --project-root <dir> [build_dir]
  stage           Stage runtime (agy-core-kit + agy-patcher), web, env, and app assets
                  Flags: --bypass|--region-bypass, --no-bypass|--standard,
                         --allow-missing-node, --project-root <dir> [staging_dir]
  align           Align APK (4-byte + 16 KiB .so) with fail-closed proof
                  Args:  <in_apk> <out_apk> [alignment]
  sign            Sign APK (v2/v3 only) with fail-closed release policy
                  Flags: --release|-r, --dev|-d, --tools-dir <dir>
                  Args:  <aligned_apk> <out_apk> [keystore [alias [key_pass [store_pass]]]]
  verify          Verify APK signature scheme (v1=false, v2=true, v3=true in release mode)
                  Flags: --release|-r, --dev|-d, --min-sdk <n>
                  Args:  <apk_path>
  verify-elf      Verify ARMv8.0-A / 16 KiB PT_LOAD / RELRO / BIND_NOW / NEEDED ELF hygiene
                  Flags: --rust <file>, --go <file>, --glibc <file>, --lse-compat <file>, --objdump <bin>
  env             Pack bootstrap/assets/manifest: env [bootstrap|assets|all|manifest]
                  Flags: --no-trim, --check, --zip <p>, --out <p>, --extra-deb <p>,
                         --env-dir <dir>, --assets-dir <dir>, --project-root <dir>
  web             Build web bundles or patch/diagnose main.js: web [build|patch-main]
                  Flags: --web-dir <dir>, --diagnose, --json, --allow-missing-node,
                         --project-root <dir> [file]
  upstream        Watch, evaluate, verify, diagnose, or sync upstream Antigravity metadata:
                  upstream [check|diagnose|sync|watch|evaluate] [--json] [--main-js <file>]
                           [--build-id <id>] [--url <url>] [--binary <file>] [--apply] [--bump-patch]
                           [--json-out <file>] [--markdown-out <file>] [--project-root <dir>]
  help            Show this usage message
`)
}

func defaultNoBypassFromEnv() bool {
	noBypass := true
	if v := os.Getenv("NO_BYPASS"); v != "" {
		noBypass = v != "0"
	}
	if os.Getenv("REGION_BYPASS") == "1" || os.Getenv("BYPASS") == "1" {
		noBypass = false
	}
	if os.Getenv("SKIP_GATES") == "1" {
		noBypass = true
	}
	return noBypass
}

func cmdAPK(args []string) int {
	opts := builder.APKBuildOptions{
		DevMode:  os.Getenv("DEV_MODE") == "1",
		NoBypass: defaultNoBypassFromEnv(),
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build apk [--dev|-d] [--bypass|--no-bypass] [--prefix <name>] [--out|-o <apk_path>] [--gradle] [--release|-r] [--skip-rust] [--with-go]")
			return 0
		case "--dev", "-d":
			opts.DevMode = true
		case "--bypass", "--region-bypass", "--with-bypass":
			opts.NoBypass = false
		case "--no-bypass", "--nobypass", "--no-region-bypass", "--skip-gates", "--no-gates", "--standard":
			opts.NoBypass = true
		case "--gradle":
			opts.UseGradle = true
		case "--release", "-r":
			opts.ReleaseSign = true
		case "--skip-rust":
			opts.SkipRust = true
		case "--with-go":
			opts.BuildGoAndroid = true
		case "--allow-missing-node":
			opts.AllowMissingNode = true
		case "--prefix":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires a prefix value\n", arg)
				return 2
			}
			i++
			opts.CustomPrefix = args[i]
		case "--out", "-o":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires an output APK path\n", arg)
				return 2
			}
			i++
			opts.CustomOut = args[i]
		case "--project-root":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires a directory path\n", arg)
				return 2
			}
			i++
			opts.ProjectRoot = args[i]
		default:
			fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
			return 2
		}
	}

	if _, err := builder.BuildAPK(opts); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	return 0
}

func cmdVerifyELF(args []string) int {
	type target struct {
		path string
		cls  builder.ELFClass
	}
	var targets []target
	objdumpBin := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build verify-elf [--rust <file>]... [--go <file>]... [--glibc <file>]... [--lse-compat <file>]... [--objdump <bin>]")
			return 0
		case "--rust", "--go", "--glibc", "--lse-compat", "--objdump":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires a path\n", arg)
				return 2
			}
			i++
			switch arg {
			case "--rust":
				targets = append(targets, target{path: args[i], cls: builder.ELFClassRust})
			case "--go":
				targets = append(targets, target{path: args[i], cls: builder.ELFClassGo})
			case "--glibc":
				targets = append(targets, target{path: args[i], cls: builder.ELFClassGlibc})
			case "--lse-compat":
				targets = append(targets, target{path: args[i], cls: builder.ELFClassLseCompat})
			case "--objdump":
				objdumpBin = args[i]
			}
		default:
			fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
			return 2
		}
	}
	if len(targets) == 0 {
		fmt.Fprintln(os.Stderr, "[ERROR] verify-elf requires at least one artifact flag (--rust, --go, --glibc, --lse-compat)")
		return 2
	}
	var allViolations []string
	for _, t := range targets {
		allViolations = append(allViolations, builder.VerifyELFArtifact(t.path, t.cls, objdumpBin)...)
	}
	if len(allViolations) > 0 {
		for _, v := range allViolations {
			fmt.Fprintf(os.Stderr, "[ERROR] %s\n", v)
		}
		return 1
	}
	fmt.Printf("[OK] Verified ELF hygiene on %d artifact(s).\n", len(targets))
	return 0
}

func cmdRust(args []string) int {
	opts := builder.RustBuildOptions{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build rust [--with-lse-compat] [--with-go] [--skip-env-refresh] [--project-root <dir>]")
			return 0
		case "--with-lse-compat":
			opts.BuildLseCompat = true
		case "--with-go":
			opts.BuildGoAndroid = true
		case "--skip-env-refresh":
			opts.SkipEnvRefresh = true
		case "--project-root":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires a directory path\n", arg)
				return 2
			}
			i++
			opts.ProjectRoot = args[i]
		default:
			fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
			return 2
		}
	}
	root, err := builder.ResolveProjectRoot(opts.ProjectRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	opts.ProjectRoot = root
	if err := builder.BuildRust(opts); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	return 0
}

func cmdConfig(args []string) int {
	opts := builder.ConfigOptions{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build config [--dev|-d] [--build-dir <dir>] [--project-root <dir>] [build_dir]")
			return 0
		case "--dev", "-d":
			opts.DevMode = true
		case "--build-dir":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires a directory path\n", arg)
				return 2
			}
			i++
			opts.BuildDir = args[i]
		case "--project-root":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires a directory path\n", arg)
				return 2
			}
			i++
			opts.ProjectRoot = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
				return 2
			}
			opts.BuildDir = arg
		}
	}
	root, err := builder.ResolveProjectRoot(opts.ProjectRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	opts.ProjectRoot = root
	if _, err := builder.GenConfig(opts); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	return 0
}

func cmdStage(args []string) int {
	opts := builder.StageAssetsOptions{
		NoBypass: os.Getenv("NO_BYPASS") == "1" || os.Getenv("SKIP_GATES") == "1",
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build stage [--bypass|--no-bypass] [--allow-missing-node] [--project-root <dir>] [staging_dir]")
			return 0
		case "--no-bypass", "--nobypass", "--skip-gates", "--no-gates", "--standard":
			opts.NoBypass = true
		case "--bypass", "--region-bypass", "--with-bypass":
			opts.NoBypass = false
		case "--allow-missing-node":
			opts.AllowMissingNode = true
		case "--project-root":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires a directory path\n", arg)
				return 2
			}
			i++
			opts.ProjectRoot = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
				return 2
			}
			opts.StagingDir = arg
		}
	}
	root, err := builder.ResolveProjectRoot(opts.ProjectRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	opts.ProjectRoot = root
	if _, err := builder.StageAssets(opts); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	return 0
}

func cmdAlign(args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("Usage: agy-build align <in_apk> <out_apk> [alignment]")
		return 0
	}
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: agy-build align <in_apk> <out_apk> [alignment]")
		return 2
	}
	alignment := builder.DefaultAlignment
	if len(args) >= 3 {
		v, err := strconv.Atoi(args[2])
		if err != nil || v <= 0 {
			fmt.Fprintf(os.Stderr, "[ERROR] invalid alignment %q\n", args[2])
			return 2
		}
		alignment = v
	}
	if err := builder.AlignAPK(args[0], args[1], alignment); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	return 0
}

func cmdSign(args []string) int {
	opts := builder.SignOptions{}
	var pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build sign [--release|-r|--dev|-d] [--tools-dir <dir>] <aligned_apk> <out_apk> [keystore [alias [key_pass [store_pass]]]]")
			return 0
		case "--release", "-r":
			opts.Mode = "release"
		case "--dev", "-d":
			opts.Mode = "dev"
		case "--tools-dir":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires a directory path\n", arg)
				return 2
			}
			i++
			opts.ToolsDir = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
				return 2
			}
			pos = append(pos, arg)
		}
	}
	if len(pos) < 2 {
		fmt.Fprintln(os.Stderr, "[ERROR] sign requires <aligned_apk> <out_apk>")
		return 2
	}
	opts.AlignedAPK = pos[0]
	opts.OutAPK = pos[1]
	if len(pos) >= 3 {
		opts.Keystore = pos[2]
	}
	if len(pos) >= 4 {
		opts.KeyAlias = pos[3]
	}
	if len(pos) >= 5 {
		opts.KeyPass = pos[4]
	}
	if len(pos) >= 6 {
		opts.StorePass = pos[5]
	}
	if opts.ToolsDir == "" {
		if root, err := builder.ResolveProjectRoot(""); err == nil {
			opts.ToolsDir = filepath.Join(root, "tools")
		}
	}
	if err := builder.SignAPK(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	return 0
}

func cmdVerify(args []string) int {
	opts := builder.VerifyOptions{}
	var pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build verify [--release|-r|--dev|-d] [--min-sdk <n>] <apk_path>")
			return 0
		case "--release", "-r":
			opts.Mode = "release"
		case "--dev", "-d":
			opts.Mode = "dev"
		case "--min-sdk":
			if i+1 >= len(args) || args[i+1] == "" {
				fmt.Fprintf(os.Stderr, "[ERROR] %s requires an integer value\n", arg)
				return 2
			}
			i++
			opts.MinSDK = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
				return 2
			}
			pos = append(pos, arg)
		}
	}
	if len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "[ERROR] verify requires <apk_path>")
		return 2
	}
	opts.APKPath = pos[0]
	if err := builder.VerifyAPK(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	return 0
}

func cmdEnv(args []string) int {
	mode := "all"
	var (
		projectRoot string
		envDir      string
		assetsDir   string
		zipPath     string
		outPath     string
		extraDebs   []string
		noTrim      bool
		check       bool
		pos         []string
	)

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build env [bootstrap|assets|all|manifest] [--no-trim] [--check] [--zip <p>] [--out <p>] [--extra-deb <p>] [--env-dir <dir>] [--assets-dir <dir>] [--project-root <dir>]")
			return 0
		case "--no-trim":
			noTrim = true
		case "--check":
			check = true
		case "--zip":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --zip requires a path")
				return 2
			}
			i++
			zipPath = args[i]
		case "--out":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --out requires a path")
				return 2
			}
			i++
			outPath = args[i]
		case "--extra-deb":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --extra-deb requires a path")
				return 2
			}
			i++
			extraDebs = append(extraDebs, args[i])
		case "--env-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --env-dir requires a directory path")
				return 2
			}
			i++
			envDir = args[i]
		case "--assets-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --assets-dir requires a directory path")
				return 2
			}
			i++
			assetsDir = args[i]
		case "--project-root":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --project-root requires a directory path")
				return 2
			}
			i++
			projectRoot = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
				return 2
			}
			pos = append(pos, arg)
		}
	}

	if len(pos) > 0 {
		mode = pos[0]
	}

	// Direct pack_bootstrap invocation when --zip and --out are supplied.
	if mode == "bootstrap" && (zipPath != "" || outPath != "") {
		if err := builder.PackBootstrap(builder.PackBootstrapOptions{
			ZipPath:   zipPath,
			OutTarGz:  outPath,
			NoTrim:    noTrim,
			ExtraDebs: extraDebs,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0
	}

	// Direct manifest directory invocation (`agy-build env manifest [--check] <dir>`).
	if mode == "manifest" && len(pos) >= 2 {
		targetDir := pos[1]
		if check {
			if err := builder.VerifyManifest(targetDir); err != nil {
				fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
				return 1
			}
			return 0
		}
		if _, err := builder.WriteManifest(targetDir); err != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0
	}

	root, err := builder.ResolveProjectRoot(projectRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	if err := builder.PackEnvAssets(builder.EnvPackOptions{
		ProjectRoot: root,
		EnvDir:      envDir,
		AssetsDir:   assetsDir,
		Mode:        mode,
		Check:       check,
		NoTrim:      noTrim,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}
	return 0
}

func cmdWeb(args []string) int {
	sub := "build"
	var (
		projectRoot      string
		webDir           string
		allowMissingNode bool
		diagnose         bool
		asJSON           bool
		pos              []string
	)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build web [build|patch-main] [--web-dir <dir>] [--diagnose] [--json] [--allow-missing-node] [--project-root <dir>] [main.js]")
			return 0
		case "--allow-missing-node":
			allowMissingNode = true
		case "--diagnose":
			diagnose = true
		case "--json":
			asJSON = true
		case "--web-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --web-dir requires a directory path")
				return 2
			}
			i++
			webDir = args[i]
		case "--project-root":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --project-root requires a directory path")
				return 2
			}
			i++
			projectRoot = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
				return 2
			}
			pos = append(pos, arg)
		}
	}
	if len(pos) > 0 {
		sub = pos[0]
	}

	switch sub {
	case "build":
		if webDir == "" {
			root, err := builder.ResolveProjectRoot(projectRoot)
			if err != nil {
				fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
				return 1
			}
			webDir = filepath.Join(root, "web")
		}
		if _, err := builder.BuildWebBundles(builder.WebBuildOptions{
			WebDir:           webDir,
			AllowMissingNode: allowMissingNode,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
			return 1
		}
		return 0
	case "patch-main":
		target := ""
		if len(pos) >= 2 {
			target = pos[1]
		} else {
			if webDir == "" {
				root, err := builder.ResolveProjectRoot(projectRoot)
				if err != nil {
					fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
					return 1
				}
				webDir = filepath.Join(root, "web")
			}
			target = filepath.Join(webDir, "main.js")
		}
		if diagnose {
			rep, err := webpatch.DiagnoseMainFile(target)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%v\n", err)
				return 1
			}
			if asJSON {
				b, _ := json.MarshalIndent(rep, "", "  ")
				fmt.Println(string(b))
			} else {
				fmt.Print(webpatch.FormatDiagnoseReport(rep))
			}
			if !rep.OK {
				return 1
			}
			return 0
		}
		if err := webpatch.PatchMainFile(target); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "[ERROR] Unknown web subcommand: %s (expected build|patch-main)\n", sub)
		return 2
	}
}

func cmdUpstream(args []string) int {
	sub := "check"
	var (
		projectRoot string
		mainJSPath  string
		buildID     string
		binaryURL   string
		binaryPath  string
		patcherBin  string
		workDir     string
		jsonOut     string
		markdownOut string
		asJSON      bool
		skipHead    bool
		apply       bool
		bumpPatch   bool
		pos         []string
	)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println("Usage: agy-build upstream [check|diagnose|sync|watch|evaluate] [options]")
			fmt.Println("  --json                  Emit structured JSON to stdout")
			fmt.Println("  --main-js <file>        Custom web/main.js path for diagnose")
			fmt.Println("  --skip-head             Skip HTTP HEAD binary probe during watch")
			fmt.Println("  --build-id <id>         Candidate upstream build_id (e.g. 2.42.0-6194469217894400)")
			fmt.Println("  --url <url>             Override linux-arm64 download URL (must pass host allowlist)")
			fmt.Println("  --binary <file>         Evaluate a local pristine language_server binary without downloading")
			fmt.Println("  --patcher <bin>         Explicit path to agy-patcher binary")
			fmt.Println("  --work-dir <dir>        Scratch directory for evaluate")
			fmt.Println("  --apply                 Apply verified upgrade to web/, upstream.lock.json & mirrored metadata (fail-closed)")
			fmt.Println("  --bump-patch            With --apply, also increment APP_VERSION_NAME patch & APP_VERSION_CODE")
			fmt.Println("  --json-out <file>       Write JSON evaluation report to file")
			fmt.Println("  --markdown-out <file>   Write Markdown compatibility report to file")
			fmt.Println("  --project-root <dir>    Explicit Paragrav project root")
			return 0
		case "--json":
			asJSON = true
		case "--skip-head":
			skipHead = true
		case "--apply":
			apply = true
		case "--bump-patch":
			bumpPatch = true
		case "--main-js":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --main-js requires a file path")
				return 2
			}
			i++
			mainJSPath = args[i]
		case "--build-id":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --build-id requires a value")
				return 2
			}
			i++
			buildID = args[i]
		case "--url":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --url requires a URL")
				return 2
			}
			i++
			binaryURL = args[i]
		case "--binary":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --binary requires a file path")
				return 2
			}
			i++
			binaryPath = args[i]
		case "--patcher":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --patcher requires a file path")
				return 2
			}
			i++
			patcherBin = args[i]
		case "--work-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --work-dir requires a directory path")
				return 2
			}
			i++
			workDir = args[i]
		case "--json-out":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --json-out requires a file path")
				return 2
			}
			i++
			jsonOut = args[i]
		case "--markdown-out":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --markdown-out requires a file path")
				return 2
			}
			i++
			markdownOut = args[i]
		case "--project-root":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "[ERROR] --project-root requires a directory path")
				return 2
			}
			i++
			projectRoot = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "[ERROR] Unknown argument: %s\n", arg)
				return 2
			}
			pos = append(pos, arg)
		}
	}
	if len(pos) > 0 {
		sub = pos[0]
	}

	root, err := builder.ResolveProjectRoot(projectRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		return 1
	}

	switch sub {
	case "check":
		lock, drifts, err := builder.VerifyUpstreamConsistency(root)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
			return 1
		}
		if asJSON {
			b, _ := json.MarshalIndent(map[string]any{
				"ok":     len(drifts) == 0,
				"lock":   lock,
				"drifts": drifts,
			}, "", "  ")
			fmt.Println(string(b))
		} else if len(drifts) == 0 {
			fmt.Printf("[OK] upstream.lock.json (%s / %s) is synchronized across Android, Core, Desktop, and CI\n",
				lock.CoreVersion, lock.BuildID)
		} else {
			fmt.Fprintf(os.Stderr, "[ERROR] Found %d drift(s) against %s:\n", len(drifts), builder.UpstreamLockPathRel)
			for _, d := range drifts {
				fmt.Fprintf(os.Stderr, "  - %s\n", d.String())
			}
		}
		if len(drifts) > 0 {
			return 1
		}
		return 0

	case "sync":
		lock, err := builder.LoadUpstreamLock(root)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
			return 1
		}
		updated, err := builder.SyncUpstreamMetadata(root, lock)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] sync failed: %v\n", err)
			return 1
		}
		_, drifts, vErr := builder.VerifyUpstreamConsistency(root)
		if vErr != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] verify after sync: %v\n", vErr)
			return 1
		}
		if asJSON {
			b, _ := json.MarshalIndent(map[string]any{
				"ok":      len(drifts) == 0,
				"updated": updated,
				"drifts":  drifts,
			}, "", "  ")
			fmt.Println(string(b))
		} else {
			if len(updated) == 0 {
				fmt.Printf("[OK] All files already match %s (%s)\n", builder.UpstreamLockPathRel, lock.CoreVersion)
			} else {
				fmt.Printf("[OK] Synchronized %d file(s) from %s (%s):\n", len(updated), builder.UpstreamLockPathRel, lock.CoreVersion)
				for _, u := range updated {
					fmt.Printf("  - %s\n", u)
				}
			}
			for _, d := range drifts {
				fmt.Fprintf(os.Stderr, "  [DRIFT] %s\n", d.String())
			}
		}
		if len(drifts) > 0 {
			return 1
		}
		return 0

	case "diagnose":
		lock, drifts, lErr := builder.VerifyUpstreamConsistency(root)
		if mainJSPath == "" {
			mainJSPath = filepath.Join(root, "web", "main.js")
		}
		webRep, wErr := webpatch.DiagnoseMainFile(mainJSPath)
		ok := lErr == nil && len(drifts) == 0 && wErr == nil && webRep.OK
		if asJSON {
			payload := map[string]any{
				"ok":           ok,
				"lock":         lock,
				"drifts":       drifts,
				"web_diagnose": webRep,
			}
			if lErr != nil {
				payload["lock_error"] = lErr.Error()
			}
			if wErr != nil {
				payload["web_error"] = wErr.Error()
			}
			b, _ := json.MarshalIndent(payload, "", "  ")
			fmt.Println(string(b))
		} else {
			if lErr != nil {
				fmt.Fprintf(os.Stderr, "[ERROR] lockfile check: %v\n", lErr)
			} else if len(drifts) > 0 {
				fmt.Fprintf(os.Stderr, "[FAIL] Upstream lockfile drift (%d):\n", len(drifts))
				for _, d := range drifts {
					fmt.Fprintf(os.Stderr, "  - %s\n", d.String())
				}
			} else {
				fmt.Printf("[OK] Upstream lockfile synchronized (%s / %s)\n", lock.CoreVersion, lock.BuildID)
			}
			if wErr != nil {
				fmt.Fprintf(os.Stderr, "[ERROR] webpatch diagnose: %v\n", wErr)
			} else {
				fmt.Print(webpatch.FormatDiagnoseReport(webRep))
			}
		}
		if !ok {
			return 1
		}
		return 0

	case "watch":
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		res, err := builder.WatchUpstream(ctx, builder.WatchOptions{
			ProjectRoot:   root,
			SkipHeadCheck: skipHead,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] upstream watch: %v\n", err)
			return 1
		}
		if asJSON {
			b, _ := json.MarshalIndent(res, "", "  ")
			fmt.Println(string(b))
		} else {
			status := "UP-TO-DATE"
			if res.UpdateAvailable {
				status = "UPDATE AVAILABLE"
			}
			fmt.Printf("[%s] Pinned: v%s (%s) | Google Latest: v%s (%s) via %s [%s]\n",
				status, res.CurrentVersion, res.CurrentBuildID,
				res.Latest.CoreVersion, res.Latest.BuildID, res.Latest.Source, res.Reason)
			if res.Latest.BinaryVerified {
				fmt.Printf("  Linux ARM64 binary: %s (%d bytes, Last-Modified: %s)\n",
					res.Latest.LinuxArm64URL, res.Latest.ContentLength, res.Latest.LastModified)
			}
		}
		return 0

	case "evaluate":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		rep, err := builder.EvaluateUpstream(ctx, builder.EvaluateOptions{
			ProjectRoot:  root,
			BuildID:      buildID,
			BinaryURL:    binaryURL,
			BinaryPath:   binaryPath,
			PatcherBin:   patcherBin,
			WorkDir:      workDir,
			Apply:        apply,
			BumpAppPatch: bumpPatch,
		})
		if rep != nil {
			if jsonOut != "" {
				if mkErr := os.MkdirAll(filepath.Dir(jsonOut), 0o755); mkErr != nil {
					fmt.Fprintf(os.Stderr, "[ERROR] mkdir for --json-out: %v\n", mkErr)
					return 1
				}
				b, _ := json.MarshalIndent(rep, "", "  ")
				b = append(b, '\n')
				if wErr := os.WriteFile(jsonOut, b, 0o644); wErr != nil {
					fmt.Fprintf(os.Stderr, "[ERROR] write --json-out: %v\n", wErr)
					return 1
				}
			}
			if markdownOut != "" {
				if mkErr := os.MkdirAll(filepath.Dir(markdownOut), 0o755); mkErr != nil {
					fmt.Fprintf(os.Stderr, "[ERROR] mkdir for --markdown-out: %v\n", mkErr)
					return 1
				}
				md := builder.FormatEvaluateMarkdown(rep)
				if wErr := os.WriteFile(markdownOut, []byte(md), 0o644); wErr != nil {
					fmt.Fprintf(os.Stderr, "[ERROR] write --markdown-out: %v\n", wErr)
					return 1
				}
			}
			if asJSON {
				b, _ := json.MarshalIndent(rep, "", "  ")
				fmt.Println(string(b))
			} else {
				fmt.Print(builder.FormatEvaluateMarkdown(rep))
			}
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERROR] upstream evaluate: %v\n", err)
			return 1
		}
		if rep == nil || !rep.OK {
			return 1
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "[ERROR] Unknown upstream subcommand: %s (expected check|diagnose|sync|watch|evaluate)\n", sub)
		return 2
	}
}
