package notify

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	// Version matches the legacy Rust crate version.
	Version = "1.0.0"

	logoCacheDir  = "/data/local/tmp/.agy_notify_shell"
	logoCacheFile = "/data/local/tmp/.agy_notify_shell/agy_logo.png"

	usage = `agy-notify - Paragrav Android notification CLI
Usage: agy-notify [post|cancel|list] [options]
Commands:
  post    -t <title> [-s <subtitle>] [-m <message>] [--tag <tag>]
  cancel  [-t|--tag] <tag>
  list    Show active notifications
Options:
  -h, --help     Show this help message
  -V, --version  Show version information`
)

func validateTag(tag string) error {
	if tag == "" {
		return fmt.Errorf("agy-notify: tag cannot be empty")
	}
	if strings.HasPrefix(tag, "-") {
		return fmt.Errorf("agy-notify: invalid tag '%s' (cannot start with '-')", tag)
	}
	if strings.ContainsAny(tag, "\x00\r\n") {
		return fmt.Errorf("agy-notify: tag cannot contain NUL or newline characters")
	}
	return nil
}

func parseCancelTag(rest []string) (string, error) {
	switch len(rest) {
	case 2:
		if rest[0] == "-t" || rest[0] == "--tag" {
			if err := validateTag(rest[1]); err != nil {
				return "", err
			}
			return rest[1], nil
		}
	case 1:
		single := rest[0]
		if strings.HasPrefix(single, "--tag=") {
			val := strings.TrimPrefix(single, "--tag=")
			if err := validateTag(val); err != nil {
				return "", err
			}
			return val, nil
		}
		if single == "" || strings.HasPrefix(single, "-") {
			return "", fmt.Errorf("agy-notify: cancel requires a tag (use `cancel <tag>` or `cancel -t <tag>`)\n%s", usage)
		}
		if err := validateTag(single); err != nil {
			return "", err
		}
		return single, nil
	}
	return "", fmt.Errorf("agy-notify: cancel requires exactly one tag\n%s", usage)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func buildCancelCmd(targetTag string) string {
	return "cmd notification cancel " + shellQuote(targetTag)
}

func buildStageLogoCmd(srcLogo, cacheDir, cacheFile string) string {
	return fmt.Sprintf(
		`d=%s; dst=%s; src=%s; me="$(id -u)"; `+
			`if [ -L "$d" ] || { [ -e "$d" ] && [ ! -d "$d" ]; }; then exit 1; fi; `+
			`if [ ! -d "$d" ]; then mkdir -m 755 "$d" || exit 1; fi; `+
			`[ -d "$d" ] && [ ! -L "$d" ] && [ "$(stat -c %%u "$d")" = "$me" ] || exit 1; `+
			`case "$(stat -c %%a "$d")" in 755|0755|2755) ;; *) exit 1 ;; esac; `+
			`if [ -L "$dst" ]; then rm -f "$dst" || exit 1; fi; `+
			`if [ -e "$dst" ] && [ ! -f "$dst" ]; then exit 1; fi; `+
			`need_copy=0; `+
			`if [ ! -f "$dst" ] || [ "$(stat -c %%u "$dst")" != "$me" ]; then need_copy=1; fi; `+
			`if [ "$need_copy" = "0" ]; then case "$(stat -c %%a "$dst")" in 644|0644) ;; *) need_copy=1 ;; esac; fi; `+
			`if [ "$need_copy" = "1" ]; then `+
			`tmp="$(mktemp "$d/.agy_logo.XXXXXX")" || exit 1; `+
			`if cp -f -- "$src" "$tmp" && chmod 644 "$tmp" && mv -f "$tmp" "$dst"; then :; else rm -f "$tmp"; exit 1; fi; `+
			`fi; `+
			`[ -f "$dst" ] && [ ! -L "$dst" ] && [ "$(stat -c %%u "$dst")" = "$me" ]`,
		shellQuote(cacheDir),
		shellQuote(cacheFile),
		shellQuote(srcLogo),
	)
}

func buildPostCmd(title, tag, bodyText, iconFile string) string {
	if iconFile != "" {
		return fmt.Sprintf(
			"cmd notification post -S bigtext -I %s -t %s %s %s",
			shellQuote("file://"+iconFile),
			shellQuote(title),
			shellQuote(tag),
			shellQuote(bodyText),
		)
	}
	return fmt.Sprintf(
		"cmd notification post -S bigtext -t %s %s %s",
		shellQuote(title),
		shellQuote(tag),
		shellQuote(bodyText),
	)
}

func resolvePrefix() string {
	if p := os.Getenv("PREFIX"); p != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(filepath.Dir(exe))
		if dir != "" && dir != "." && dir != string(os.PathSeparator) {
			return dir
		}
	}
	return "/data/user/0/com.paragrav/files/usr"
}

func isRegularFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Run executes the agy-notify CLI and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	cmd := "post"
	var rest []string
	if len(args) > 0 {
		cmd = args[0]
		rest = args[1:]
	}

	switch cmd {
	case "--version", "-V":
		_, _ = fmt.Fprintf(stdout, "agy-notify %s\n", Version)
		return 0
	case "--help", "-h", "help":
		_, _ = fmt.Fprintln(stdout, usage)
		return 0
	}

	prefix := resolvePrefix()
	rishBin := filepath.Join(prefix, "bin", "rish")
	hasRish := isRegularFile(rishBin)

	nowSecs := time.Now().Unix()
	if nowSecs < 0 {
		nowSecs = 0
	}
	title := "Paragrav"
	subtitle := ""
	message := ""
	tag := fmt.Sprintf("agy_%d", nowSecs)

	if cmd == "cancel" {
		targetTag, err := parseCancelTag(rest)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 2
		}
		if hasRish {
			c := exec.Command(rishBin, "-c", buildCancelCmd(targetTag))
			_ = c.Run()
		}
		return 0
	}

	if cmd == "list" {
		if hasRish {
			out, err := exec.Command(rishBin, "-c", "dumpsys notification --noredact").Output()
			if err == nil {
				shown := 0
				for _, line := range strings.Split(string(out), "\n") {
					line = strings.TrimSuffix(line, "\r")
					if strings.Contains(line, "pkg=") ||
						strings.Contains(line, "android.title=") ||
						strings.Contains(line, "android.text=") {
						_, _ = fmt.Fprintln(stdout, line)
						shown++
						if shown >= 40 {
							break
						}
					}
				}
			}
		} else {
			_, _ = fmt.Fprintln(stdout, "[agy-notify] rish unavailable to inspect system notification tray")
		}
		return 0
	}

	if cmd != "post" {
		_, _ = fmt.Fprintln(stdout, usage)
		return 1
	}

	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "-t", "--title":
			i++
			if i >= len(rest) {
				_, _ = fmt.Fprintln(stderr, "agy-notify: missing value for -t")
				return 2
			}
			title = rest[i]
		case "-s", "--subtitle":
			i++
			if i >= len(rest) {
				_, _ = fmt.Fprintln(stderr, "agy-notify: missing value for -s")
				return 2
			}
			subtitle = rest[i]
		case "-m", "--message":
			i++
			if i >= len(rest) {
				_, _ = fmt.Fprintln(stderr, "agy-notify: missing value for -m")
				return 2
			}
			message = rest[i]
		case "--tag":
			i++
			if i >= len(rest) {
				_, _ = fmt.Fprintln(stderr, "agy-notify: missing value for --tag")
				return 2
			}
			if err := validateTag(rest[i]); err != nil {
				_, _ = fmt.Fprintln(stderr, err.Error())
				return 2
			}
			tag = rest[i]
		default:
			if message == "" {
				message = rest[i]
			}
		}
	}

	if message == "" && title != "" {
		message = title
		title = "Paragrav"
	}

	bodyText := message
	if subtitle != "" {
		bodyText = fmt.Sprintf("[%s] %s", subtitle, message)
	}

	if hasRish {
		candidates := []string{
			os.Getenv("AGY_LOGO"),
			filepath.Join(prefix, "share", "paragrav", "logo.png"),
			filepath.Join(prefix, "share", "pixmaps", "paragrav.png"),
		}
		srcLogo := ""
		for _, cand := range candidates {
			if isRegularFile(cand) {
				if f, err := os.Open(cand); err == nil {
					_ = f.Close()
					srcLogo = cand
					break
				}
			}
		}
		stagedIcon := ""
		if srcLogo != "" {
			absLogo, err := filepath.EvalSymlinks(srcLogo)
			if err != nil {
				absLogo = srcLogo
			}
			if abs, err := filepath.Abs(absLogo); err == nil {
				absLogo = abs
			}
			stageCmd := buildStageLogoCmd(absLogo, logoCacheDir, logoCacheFile)
			if err := exec.Command(rishBin, "-c", stageCmd).Run(); err == nil {
				stagedIcon = logoCacheFile
			}
		}
		postCmd := buildPostCmd(title, tag, bodyText, stagedIcon)
		if err := exec.Command(rishBin, "-c", postCmd).Run(); err == nil {
			return 0
		}
	}

	if _, err := os.Stat("/system/bin/cmd"); err == nil {
		if err := exec.Command("/system/bin/cmd", "notification", "post", "-S", "bigtext", "-t", title, tag, bodyText).Run(); err == nil {
			return 0
		}
	}

	_, _ = fmt.Fprintf(stderr, "[agy-notify] failed to post notification: %s - %s\n", title, message)
	return 1
}
