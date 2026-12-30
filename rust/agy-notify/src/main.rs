use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::{SystemTime, UNIX_EPOCH};

const LOGO_CACHE_DIR: &str = "/data/local/tmp/.agy_notify_shell";
const LOGO_CACHE_FILE: &str = "/data/local/tmp/.agy_notify_shell/agy_logo.png";

const USAGE: &str = "\
agy-notify - Paragrav Android notification CLI
Usage: agy-notify [post|cancel|list] [options]
Commands:
  post    -t <title> [-s <subtitle>] [-m <message>] [--tag <tag>]
  cancel  [-t|--tag] <tag>
  list    Show active notifications
Options:
  -h, --help     Show this help message
  -V, --version  Show version information";

fn validate_tag(tag: &str) -> Result<(), String> {
    if tag.is_empty() {
        return Err("agy-notify: tag cannot be empty".to_string());
    }
    if tag.starts_with('-') {
        return Err(format!("agy-notify: invalid tag '{}' (cannot start with '-')", tag));
    }
    if tag.bytes().any(|b| b == 0 || b == b'\r' || b == b'\n') {
        return Err("agy-notify: tag cannot contain NUL or newline characters".to_string());
    }
    Ok(())
}

fn parse_cancel_tag(rest: &[String]) -> Result<String, String> {
    match rest {
        [flag, val] if flag == "-t" || flag == "--tag" => {
            validate_tag(val)?;
            Ok(val.clone())
        }
        [single] => {
            if let Some(val) = single.strip_prefix("--tag=") {
                validate_tag(val)?;
                Ok(val.to_string())
            } else if single.is_empty() || single.starts_with('-') {
                Err(format!(
                    "agy-notify: cancel requires a tag (use `cancel <tag>` or `cancel -t <tag>`)\n{}",
                    USAGE
                ))
            } else {
                validate_tag(single)?;
                Ok(single.clone())
            }
        }
        _ => Err(format!(
            "agy-notify: cancel requires exactly one tag\n{}",
            USAGE
        )),
    }
}

fn shell_quote(s: &str) -> String {
    let mut out = String::with_capacity(s.len() + 2);
    out.push('\'');
    for ch in s.chars() {
        if ch == '\'' {
            out.push_str("'\\''");
        } else {
            out.push(ch);
        }
    }
    out.push('\'');
    out
}

fn build_cancel_cmd(target_tag: &str) -> String {
    format!("cmd notification cancel {}", shell_quote(target_tag))
}

fn build_stage_logo_cmd(src_logo: &Path, cache_dir: &str, cache_file: &str) -> String {
    format!(
        "d={dir}; dst={dst}; src={src}; me=\"$(id -u)\"; \
         if [ -L \"$d\" ] || {{ [ -e \"$d\" ] && [ ! -d \"$d\" ]; }}; then exit 1; fi; \
         if [ ! -d \"$d\" ]; then mkdir -m 755 \"$d\" || exit 1; fi; \
         [ -d \"$d\" ] && [ ! -L \"$d\" ] && [ \"$(stat -c %u \"$d\")\" = \"$me\" ] || exit 1; \
         case \"$(stat -c %a \"$d\")\" in 755|0755|2755) ;; *) exit 1 ;; esac; \
         if [ -L \"$dst\" ]; then rm -f \"$dst\" || exit 1; fi; \
         if [ -e \"$dst\" ] && [ ! -f \"$dst\" ]; then exit 1; fi; \
         need_copy=0; \
         if [ ! -f \"$dst\" ] || [ \"$(stat -c %u \"$dst\")\" != \"$me\" ]; then need_copy=1; fi; \
         if [ \"$need_copy\" = \"0\" ]; then case \"$(stat -c %a \"$dst\")\" in 644|0644) ;; *) need_copy=1 ;; esac; fi; \
         if [ \"$need_copy\" = \"1\" ]; then \
           tmp=\"$(mktemp \"$d/.agy_logo.XXXXXX\")\" || exit 1; \
           if cp -f -- \"$src\" \"$tmp\" && chmod 644 \"$tmp\" && mv -f \"$tmp\" \"$dst\"; then :; else rm -f \"$tmp\"; exit 1; fi; \
         fi; \
         [ -f \"$dst\" ] && [ ! -L \"$dst\" ] && [ \"$(stat -c %u \"$dst\")\" = \"$me\" ]",
        dir = shell_quote(cache_dir),
        dst = shell_quote(cache_file),
        src = shell_quote(&src_logo.to_string_lossy()),
    )
}

fn build_post_cmd(title: &str, tag: &str, body_text: &str, icon_file: Option<&str>) -> String {
    match icon_file {
        Some(path) => format!(
            "cmd notification post -S bigtext -I {} -t {} {} {}",
            shell_quote(&format!("file://{}", path)),
            shell_quote(title),
            shell_quote(tag),
            shell_quote(body_text),
        ),
        None => format!(
            "cmd notification post -S bigtext -t {} {} {}",
            shell_quote(title),
            shell_quote(tag),
            shell_quote(body_text),
        ),
    }
}

fn resolve_prefix() -> PathBuf {
    if let Ok(p) = env::var("PREFIX") {
        if !p.is_empty() {
            return PathBuf::from(p);
        }
    }
    if let Some(prefix) = env::current_exe()
        .ok()
        .and_then(|exe| exe.parent().and_then(|d| d.parent()).map(Path::to_path_buf))
    {
        return prefix;
    }
    PathBuf::from("/data/user/0/com.paragrav/files/usr")
}

fn main() {
    let args: Vec<String> = env::args().skip(1).collect();
    let cmd = args.first().map(|s| s.as_str()).unwrap_or("post");
    let rest = if args.is_empty() { &[][..] } else { &args[1..] };

    if matches!(cmd, "--version" | "-V") {
        println!("agy-notify {}", env!("CARGO_PKG_VERSION"));
        return;
    }
    if matches!(cmd, "--help" | "-h" | "help") {
        println!("{}", USAGE);
        return;
    }

    let prefix = resolve_prefix();
    let rish_bin = prefix.join("bin").join("rish");
    let has_rish = rish_bin.is_file();

    let now_secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);

    let mut title = String::from("Paragrav");
    let mut subtitle = String::new();
    let mut message = String::new();
    let mut tag = format!("agy_{}", now_secs);

    if cmd == "cancel" {
        let target_tag = match parse_cancel_tag(rest) {
            Ok(t) => t,
            Err(msg) => {
                eprintln!("{}", msg);
                std::process::exit(2);
            }
        };
        if has_rish {
            let _ = Command::new(&rish_bin)
                .arg("-c")
                .arg(build_cancel_cmd(&target_tag))
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status();
        }
        return;
    }

    if cmd == "list" {
        if has_rish {
            if let Ok(out) = Command::new(&rish_bin)
                .arg("-c")
                .arg("dumpsys notification --noredact")
                .output()
            {
                let text = String::from_utf8_lossy(&out.stdout);
                let mut shown = 0usize;
                for line in text.lines() {
                    if line.contains("pkg=")
                        || line.contains("android.title=")
                        || line.contains("android.text=")
                    {
                        println!("{}", line);
                        shown += 1;
                        if shown >= 40 {
                            break;
                        }
                    }
                }
            }
        } else {
            println!("[agy-notify] rish unavailable to inspect system notification tray");
        }
        return;
    }

    if cmd != "post" {
        println!("{}", USAGE);
        std::process::exit(1);
    }

    let mut i = 0;
    while i < rest.len() {
        match rest[i].as_str() {
            "-t" | "--title" => {
                i += 1;
                if i >= rest.len() {
                    eprintln!("agy-notify: missing value for -t");
                    std::process::exit(2);
                }
                title = rest[i].clone();
            }
            "-s" | "--subtitle" => {
                i += 1;
                if i >= rest.len() {
                    eprintln!("agy-notify: missing value for -s");
                    std::process::exit(2);
                }
                subtitle = rest[i].clone();
            }
            "-m" | "--message" => {
                i += 1;
                if i >= rest.len() {
                    eprintln!("agy-notify: missing value for -m");
                    std::process::exit(2);
                }
                message = rest[i].clone();
            }
            "--tag" => {
                i += 1;
                if i >= rest.len() {
                    eprintln!("agy-notify: missing value for --tag");
                    std::process::exit(2);
                }
                if let Err(msg) = validate_tag(&rest[i]) {
                    eprintln!("{}", msg);
                    std::process::exit(2);
                }
                tag = rest[i].clone();
            }
            other => {
                if message.is_empty() {
                    message = other.to_string();
                }
            }
        }
        i += 1;
    }

    if message.is_empty() && !title.is_empty() {
        message = title;
        title = String::from("Paragrav");
    }

    let body_text = if subtitle.is_empty() {
        message.clone()
    } else {
        format!("[{}] {}", subtitle, message)
    };

    if has_rish {
        let env_logo = env::var("AGY_LOGO").unwrap_or_default();
        let candidates = [
            PathBuf::from(env_logo),
            prefix.join("share/paragrav/logo.png"),
            prefix.join("share/pixmaps/paragrav.png"),
        ];
        let src_logo = candidates
            .iter()
            .find(|p| !p.as_os_str().is_empty() && p.is_file() && fs::File::open(p).is_ok());

        let mut staged_icon: Option<&str> = None;
        if let Some(logo) = src_logo {
            let abs_logo = fs::canonicalize(logo).unwrap_or_else(|_| logo.to_path_buf());
            let stage_cmd = build_stage_logo_cmd(&abs_logo, LOGO_CACHE_DIR, LOGO_CACHE_FILE);
            let staged = Command::new(&rish_bin)
                .arg("-c")
                .arg(&stage_cmd)
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status()
                .map(|s| s.success())
                .unwrap_or(false);
            if staged {
                staged_icon = Some(LOGO_CACHE_FILE);
            }
        }

        let cmd_str = build_post_cmd(&title, &tag, &body_text, staged_icon);
        if Command::new(&rish_bin)
            .arg("-c")
            .arg(&cmd_str)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status()
            .map(|s| s.success())
            .unwrap_or(false)
        {
            return;
        }
    }

    if Path::new("/system/bin/cmd").exists()
        && Command::new("/system/bin/cmd")
            .args([
                "notification",
                "post",
                "-S",
                "bigtext",
                "-t",
                &title,
                &tag,
                &body_text,
            ])
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status()
            .map(|s| s.success())
            .unwrap_or(false)
    {
        return;
    }

    eprintln!("[agy-notify] failed to post notification: {} - {}", title, message);
    std::process::exit(1);
}

#[cfg(test)]
mod tests {
    use super::*;
    #[cfg(unix)]
    use std::os::unix::fs::{symlink, PermissionsExt};

    #[cfg(unix)]
    fn unique_test_dir(label: &str) -> PathBuf {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        let dir = env::temp_dir().join(format!(
            "agy_notify_test_{}_{}_{}",
            label,
            std::process::id(),
            nanos
        ));
        fs::create_dir_all(&dir).expect("create test root");
        dir
    }

    #[test]
    fn quotes_single_quotes_and_metacharacters() {
        assert_eq!(shell_quote("a'b"), "'a'\\''b'");
        assert_eq!(shell_quote("hello"), "'hello'");
        assert_eq!(shell_quote("$(id)`id`\"; \n"), "'$(id)`id`\"; \n'");
    }

    #[test]
    fn builds_quoted_post_and_cancel_commands() {
        assert_eq!(
            build_cancel_cmd("tag; $(id)"),
            "cmd notification cancel 'tag; $(id)'"
        );
        assert_eq!(
            build_post_cmd("T'1", "tag$(id)", "msg`id`", None),
            "cmd notification post -S bigtext -t 'T'\\''1' 'tag$(id)' 'msg`id`'"
        );
        assert_eq!(
            build_post_cmd(
                "Title",
                "tag1",
                "body",
                Some("/data/local/tmp/.agy_notify_shell/agy_logo.png"),
            ),
            "cmd notification post -S bigtext -I 'file:///data/local/tmp/.agy_notify_shell/agy_logo.png' -t 'Title' 'tag1' 'body'"
        );
        assert_eq!(
            build_post_cmd("T", "tag", "m", Some("/tmp/bad'$(id).png")),
            "cmd notification post -S bigtext -I 'file:///tmp/bad'\\''$(id).png' -t 'T' 'tag' 'm'"
        );
    }

    #[cfg(unix)]
    #[test]
    fn stage_logo_handles_special_chars_without_shell_injection() {
        let root = unique_test_dir("inject");
        let pwn_marker = root.join("pwned");
        let src = root.join("logo 'q' $(touch pwned) `touch pwned` \";.png");
        fs::write(&src, b"PNG_BYTES").expect("write src logo");

        let cache_dir = root.join("cache_dir");
        let cache_file = cache_dir.join("agy_logo.png");
        let script = build_stage_logo_cmd(
            &src,
            &cache_dir.to_string_lossy(),
            &cache_file.to_string_lossy(),
        );
        let status = Command::new("sh")
            .current_dir(&root)
            .args(["-c", &script])
            .status()
            .expect("run sh");
        assert!(status.success(), "staging should succeed for valid path");
        assert!(!pwn_marker.exists(), "command substitution must not execute");
        assert_eq!(fs::read(&cache_file).expect("read staged"), b"PNG_BYTES");
        let meta = fs::symlink_metadata(&cache_file).expect("stat staged");
        assert!(!meta.file_type().is_symlink());
        assert_eq!(meta.permissions().mode() & 0o777, 0o644);

        let _ = fs::remove_dir_all(&root);
    }

    #[cfg(unix)]
    #[test]
    fn stage_logo_rejects_symlink_cache_dir() {
        let root = unique_test_dir("symdir");
        let src = root.join("src.png");
        fs::write(&src, b"PNG_BYTES").expect("write src");

        let victim_dir = root.join("victim_dir");
        fs::create_dir(&victim_dir).expect("create victim dir");
        fs::set_permissions(&victim_dir, fs::Permissions::from_mode(0o700)).expect("chmod 700");

        let cache_dir = root.join("cache_dir");
        symlink(&victim_dir, &cache_dir).expect("create dir symlink");
        let cache_file = cache_dir.join("agy_logo.png");

        let script = build_stage_logo_cmd(
            &src,
            &cache_dir.to_string_lossy(),
            &cache_file.to_string_lossy(),
        );
        let status = Command::new("sh")
            .args(["-c", &script])
            .status()
            .expect("run sh");
        assert!(!status.success(), "symlink cache dir must be rejected");
        assert!(
            !victim_dir.join("agy_logo.png").exists(),
            "victim dir must remain untouched"
        );
        let vmode = fs::symlink_metadata(&victim_dir)
            .expect("stat victim dir")
            .permissions()
            .mode()
            & 0o777;
        assert_eq!(vmode, 0o700, "victim dir permissions must not be broadened");

        let _ = fs::remove_dir_all(&root);
    }

    #[cfg(unix)]
    #[test]
    fn stage_logo_replaces_symlink_file_without_touching_victim() {
        let root = unique_test_dir("symfile");
        let src = root.join("src.png");
        fs::write(&src, b"NEW_LOGO").expect("write src");

        let victim_file = root.join("victim_secret");
        fs::write(&victim_file, b"TOP_SECRET").expect("write victim");
        fs::set_permissions(&victim_file, fs::Permissions::from_mode(0o600)).expect("chmod 600");

        let cache_dir = root.join("cache_dir");
        fs::create_dir(&cache_dir).expect("create cache dir");
        fs::set_permissions(&cache_dir, fs::Permissions::from_mode(0o755)).expect("chmod 755");
        let cache_file = cache_dir.join("agy_logo.png");
        symlink(&victim_file, &cache_file).expect("create file symlink");

        let script = build_stage_logo_cmd(
            &src,
            &cache_dir.to_string_lossy(),
            &cache_file.to_string_lossy(),
        );
        let status = Command::new("sh")
            .args(["-c", &script])
            .status()
            .expect("run sh");
        assert!(
            status.success(),
            "stale symlink inside owned dir should be replaced safely"
        );

        assert_eq!(
            fs::read(&victim_file).expect("read victim"),
            b"TOP_SECRET",
            "victim file contents must not be overwritten"
        );
        let vmode = fs::symlink_metadata(&victim_file)
            .expect("stat victim")
            .permissions()
            .mode()
            & 0o777;
        assert_eq!(vmode, 0o600, "victim file mode must remain 0600");

        let staged_meta = fs::symlink_metadata(&cache_file).expect("stat staged");
        assert!(!staged_meta.file_type().is_symlink());
        assert_eq!(staged_meta.permissions().mode() & 0o777, 0o644);
        assert_eq!(fs::read(&cache_file).expect("read staged"), b"NEW_LOGO");

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn parse_cancel_tag_supports_positional_and_flag_forms() {
        let s = |v: &[&str]| v.iter().map(|x| x.to_string()).collect::<Vec<_>>();
        assert_eq!(parse_cancel_tag(&s(&["task_123"])).unwrap(), "task_123");
        assert_eq!(
            parse_cancel_tag(&s(&["-t", "Build Finished"])).unwrap(),
            "Build Finished"
        );
        assert_eq!(
            parse_cancel_tag(&s(&["--tag", "post_456"])).unwrap(),
            "post_456"
        );
        assert_eq!(
            parse_cancel_tag(&s(&["--tag=post_789"])).unwrap(),
            "post_789"
        );
        assert!(parse_cancel_tag(&s(&[])).is_err());
        assert!(parse_cancel_tag(&s(&["-t"])).is_err());
        assert!(parse_cancel_tag(&s(&["-t", ""])).is_err());
        assert!(parse_cancel_tag(&s(&["--tag="])).is_err());
        assert!(parse_cancel_tag(&s(&["--unknown", "x"])).is_err());
        assert!(parse_cancel_tag(&s(&["a", "b"])).is_err());
    }
}
