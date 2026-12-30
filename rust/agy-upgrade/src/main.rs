use std::collections::HashSet;
use std::env;
use std::fs::{self, File, OpenOptions};
use std::io::{self, BufRead, BufReader, Read, Seek, SeekFrom, Write};
use std::path::{Path, PathBuf};
use std::process::{self, Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::thread;
use std::time::{SystemTime, UNIX_EPOCH};

const MAX_DIR_DEPTH: usize = 64;
const MAX_CAPTURED_STDERR_BYTES: usize = 256 * 1024;
const MAX_GZIP_ERR_BYTES: usize = 16 * 1024;
static TMP_ARCHIVE_SEQ: AtomicU64 = AtomicU64::new(0);

/// Backup archives are written under `$HOME` (app-private, mode 0700) rather
/// than world-readable shared storage, because they contain the agent brain,
/// conversation history and package manifests.
const BACKUP_DIR_NAME: &str = "agy-backups";
/// Legacy shared-storage location, kept only for reading old backups on
/// `restore`/`list` so existing archives stay reachable.
const LEGACY_BACKUP_ROOT: &str = "/storage/emulated/0/Documents/antigravity-backup";

const SECRET_EXCLUDE_PATTERNS: &[&str] = &[
    "*oauth*",
    "*OAuth*",
    "*OAUTH*",
    // Token-like secret files (preserve harmless names like tokenizer.json).
    "token",
    "token.*",
    "*.token",
    "*Token.*",
    "*TOKEN.*",
    "*access_token*",
    "*refresh_token*",
    "*id_token*",
    "*auth_token*",
    "*oauth_token*",
    "*session_token*",
    "*api_token*",
    "*bearer_token*",
    "*csrf_token*",
    "*secret_token*",
    "*ACCESS_TOKEN*",
    "*REFRESH_TOKEN*",
    "*AUTH_TOKEN*",
    "*OAUTH_TOKEN*",
    "*credential*",
    "*Credential*",
    "*credentials*",
    "*Credentials*",
    "*secret*",
    "*Secret*",
    "*SECRET*",
    "*api_key*",
    "*api-key*",
    "*apikey*",
    "*byok*",
    "*BYOK*",
    "*cookies*",
    "*Cookies*",
    "agy-google-accounts.json",
    "agy-google-accounts.json.*",
    "mcp_config.json",
    "mcp_config.json.*",
    "local_llm_config.json",
    "local_llm_config.json.*",
    "tasks.json",
    "tasks.json.*",
    "daemon.log",
    "daemon.log.*",
    "*.pem",
    "*.key",
    "*.p12",
    "*.pfx",
    "*.jks",
    "*.keystore",
    "id_rsa*",
    "id_ed25519*",
    ".bash_history",
    ".bash_history.*",
    ".git-credentials",
    ".netrc",
    ".npmrc",
    ".env",
    ".env.*",
    "agent_browser.state",
    "agent_browser.state.*",
    "DevToolsActivePort",
    "DevToolsActivePort.*",
];

const MAX_RESTORE_ENTRIES: usize = 200_000;
const MAX_RESTORE_TOTAL_BYTES: u64 = 4 * 1024 * 1024 * 1024; // 4 GiB
const MAX_TAR_TRAILER_DRAIN_BYTES: u64 = 1024 * 1024; // 1 MiB

fn is_allowed_restore_top_level(first_component: &str) -> bool {
    matches!(
        first_component,
        ".gemini" | "backup_meta" | ".bashrc" | ".profile" | ".gitconfig" | ".bash_history"
    )
}

fn is_shared_storage_path(path: &Path) -> bool {
    let s = path.to_string_lossy();
    s.starts_with("/storage/emulated/") || s.starts_with("/sdcard") || s.starts_with("/mnt/sdcard")
}

fn parse_backup_args(args: &[String]) -> Result<(Option<String>, bool), String> {
    let mut dest: Option<String> = None;
    let mut exclude_secrets = true;
    for arg in args {
        match arg.as_str() {
            "--exclude-secrets" => exclude_secrets = true,
            "--include-secrets" => exclude_secrets = false,
            s if s.starts_with('-') => {
                return Err(format!("Unknown backup option: {}", s));
            }
            _ => {
                if dest.is_some() {
                    return Err(format!("Unexpected extra backup argument: {}", arg));
                }
                dest = Some(arg.clone());
            }
        }
    }
    Ok((dest, exclude_secrets))
}

fn parse_restore_args(args: &[String]) -> Result<Option<String>, String> {
    let mut src: Option<String> = None;
    for arg in args {
        match arg.as_str() {
            s if s.starts_with('-') => {
                return Err(format!("Unknown restore option: {}", s));
            }
            _ => {
                if src.is_some() {
                    return Err(format!("Unexpected extra restore argument: {}", arg));
                }
                src = Some(arg.clone());
            }
        }
    }
    Ok(src)
}

fn parse_apply_args(args: &[String]) -> Result<(String, bool), String> {
    let mut apk: Option<String> = None;
    let mut exclude_secrets = true;
    for arg in args {
        match arg.as_str() {
            "--exclude-secrets" => exclude_secrets = true,
            "--include-secrets" => exclude_secrets = false,
            s if s.starts_with('-') => {
                return Err(format!("Unknown apply option: {}", s));
            }
            _ => {
                if apk.is_some() {
                    return Err(format!("Unexpected extra apply argument: {}", arg));
                }
                apk = Some(arg.clone());
            }
        }
    }
    let apk_path = apk.ok_or_else(|| {
        "Missing APK path. Usage: agy-upgrade apply [--include-secrets] <path_to_apk>".to_string()
    })?;
    Ok((apk_path, exclude_secrets))
}

/// Default backup location: `$HOME/agy-backups`, app-private.
fn default_backup_root() -> PathBuf {
    let (home, _) = resolve_home_and_prefix();
    home.join(BACKUP_DIR_NAME)
}

/// Creates `dir` (recursively) and restricts it to the owner (0700), because
/// archives hold the agent brain and conversation history.
fn ensure_private_dir(dir: &Path) -> io::Result<()> {
    fs::create_dir_all(dir)?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(dir, fs::Permissions::from_mode(0o700))?;
    }
    Ok(())
}

/// Archives are created 0600 so they are not group/world readable.
#[cfg_attr(not(unix), allow(unused_variables))]
fn restrict_file(path: &Path) {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(path, fs::Permissions::from_mode(0o600));
    }
}

fn build_backup_tar_args(
    home: &Path,
    tar_items: &[String],
    exclude_secrets: bool,
) -> Vec<String> {
    let mut args = Vec::new();
    if exclude_secrets {
        for pat in SECRET_EXCLUDE_PATTERNS {
            args.push(format!("--exclude={}", pat));
        }
    }
    args.push("-cf".to_string());
    args.push("-".to_string());
    args.push("-C".to_string());
    args.push(home.to_string_lossy().into_owned());
    args.extend(tar_items.iter().cloned());
    args
}

/// Returns true only when every non-empty stderr line from `tar` is a benign
/// live-directory/file-change warning (GNU tar exits 1 on these while still
/// producing a valid archive).
fn is_live_file_change_tar_stderr(stderr: &str) -> bool {
    let mut saw_warning = false;
    for raw_line in stderr.lines() {
        let line = raw_line.trim();
        if line.is_empty() {
            continue;
        }
        let lower = line.to_ascii_lowercase();
        let benign = lower.ends_with(": file changed as we read it")
            || lower.ends_with(": file removed before we read it")
            || lower.contains(": file shrank by ")
            || lower.contains(": file shrunk by ")
            || lower == "tar: exiting with failure status due to previous errors";
        if !benign {
            return false;
        }
        if lower != "tar: exiting with failure status due to previous errors" {
            saw_warning = true;
        }
    }
    saw_warning
}

fn create_private_temp_file(dest: &Path, tag: &str) -> io::Result<(PathBuf, fs::File)> {
    let seq = TMP_ARCHIVE_SEQ.fetch_add(1, Ordering::Relaxed);
    let tmp_name = format!(".agy_{}.{}.{}.tmp", tag, process::id(), seq);
    let tmp_path = dest.with_file_name(tmp_name);
    let mut opts = OpenOptions::new();
    opts.write(true).create_new(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        opts.mode(0o600);
    }
    let file = opts.open(&tmp_path)?;
    Ok((tmp_path, file))
}

fn copy_file_private_atomic(src: &Path, dest: &Path) -> io::Result<()> {
    let mut reader = fs::File::open(src)?;
    let (tmp_path, mut writer) = create_private_temp_file(dest, "latest")?;
    let copy_res = io::copy(&mut reader, &mut writer).and_then(|_| writer.flush());
    drop(writer);
    if let Err(e) = copy_res {
        let _ = fs::remove_file(&tmp_path);
        return Err(e);
    }
    if let Err(e) = fs::rename(&tmp_path, dest) {
        let _ = fs::remove_file(&tmp_path);
        return Err(e);
    }
    Ok(())
}

/// Creates a `.tar.gz` archive by piping `tar -cf -` directly into `gzip -c`
/// (avoids GNU tar's internal `/data/data/com.termux/.../sh` compressor spawn).
/// Writes to a private `0600` temp file and atomically renames to `dest` on success.
fn create_tar_gz(
    dest: &Path,
    home: &Path,
    tar_items: &[String],
    exclude_secrets: bool,
) -> Result<(), String> {
    let tar_args = build_backup_tar_args(home, tar_items, exclude_secrets);
    let (tmp_path, out_file) = create_private_temp_file(dest, "backup")
        .map_err(|e| format!("Failed to create temp archive for {}: {}", dest.display(), e))?;

    let mut tar_child = match Command::new("tar")
        .args(&tar_args)
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
    {
        Ok(c) => c,
        Err(e) => {
            drop(out_file);
            let _ = fs::remove_file(&tmp_path);
            return Err(format!("Failed to execute tar: {}", e));
        }
    };

    let Some(tar_stdout) = tar_child.stdout.take() else {
        let _ = tar_child.kill();
        let _ = tar_child.wait();
        drop(out_file);
        let _ = fs::remove_file(&tmp_path);
        return Err("Failed to capture tar stdout".to_string());
    };
    let Some(tar_stderr_pipe) = tar_child.stderr.take() else {
        let _ = tar_child.kill();
        let _ = tar_child.wait();
        drop(out_file);
        let _ = fs::remove_file(&tmp_path);
        return Err("Failed to capture tar stderr".to_string());
    };

    let stderr_handle = thread::spawn(move || {
        let mut captured = String::new();
        let mut truncated = false;
        let reader = BufReader::new(tar_stderr_pipe);
        for line in reader.lines().map_while(Result::ok) {
            eprintln!("{}", line);
            if captured.len().saturating_add(line.len()).saturating_add(1)
                <= MAX_CAPTURED_STDERR_BYTES
            {
                captured.push_str(&line);
                captured.push('\n');
            } else {
                truncated = true;
            }
        }
        (captured, truncated)
    });

    let mut gzip_child = match Command::new("gzip")
        .arg("-c")
        .stdin(Stdio::from(tar_stdout))
        .stdout(Stdio::from(out_file))
        .spawn()
    {
        Ok(c) => c,
        Err(e) => {
            let _ = tar_child.kill();
            let _ = tar_child.wait();
            let _ = stderr_handle.join();
            let _ = fs::remove_file(&tmp_path);
            return Err(format!("Failed to execute gzip: {}", e));
        }
    };

    let gzip_status = match gzip_child.wait() {
        Ok(s) => s,
        Err(e) => {
            let _ = tar_child.kill();
            let _ = tar_child.wait();
            let _ = stderr_handle.join();
            let _ = fs::remove_file(&tmp_path);
            return Err(format!("Failed waiting for gzip: {}", e));
        }
    };
    let tar_status = match tar_child.wait() {
        Ok(s) => s,
        Err(e) => {
            let _ = stderr_handle.join();
            let _ = fs::remove_file(&tmp_path);
            return Err(format!("Failed waiting for tar: {}", e));
        }
    };
    let (tar_stderr, stderr_truncated) = stderr_handle.join().unwrap_or((String::new(), true));

    if !gzip_status.success() {
        let _ = fs::remove_file(&tmp_path);
        return Err(format!("gzip failed with exit code {:?}", gzip_status.code()));
    }
    if !tar_status.success() {
        if tar_status.code() == Some(1)
            && !stderr_truncated
            && is_live_file_change_tar_stderr(&tar_stderr)
        {
            if let Err(err) = validate_tar_gz_for_home(&tmp_path, Some(home)) {
                let _ = fs::remove_file(&tmp_path);
                return Err(format!(
                    "tar reported live file changes and archive validation failed: {}",
                    err
                ));
            }
            eprintln!(
                "[WARN] Some live files under ~/.gemini changed during backup (normal while Paragrav is running); archive verified intact."
            );
        } else {
            let _ = fs::remove_file(&tmp_path);
            return Err(format!("tar failed with exit code {:?}", tar_status.code()));
        }
    }
    if let Err(e) = fs::rename(&tmp_path, dest) {
        let _ = fs::remove_file(&tmp_path);
        return Err(format!(
            "Failed to finalize archive {}: {}",
            dest.display(),
            e
        ));
    }
    Ok(())
}

/// Extracts a `.tar.gz` archive from an already-open file descriptor by piping
/// `gzip -dc` directly into `tar -xf -` (prevents shared-storage TOCTOU file swaps).
fn extract_tar_gz_from_file(src_file: File, dest_dir: &Path) -> Result<(), String> {
    let mut gzip_child = Command::new("gzip")
        .args(["-dc"])
        .stdin(Stdio::from(src_file))
        .stdout(Stdio::piped())
        .spawn()
        .map_err(|e| format!("Failed to execute gzip: {}", e))?;

    let gzip_stdout = gzip_child
        .stdout
        .take()
        .ok_or_else(|| "Failed to capture gzip stdout".to_string())?;

    let mut tar_child = match Command::new("tar")
        .args(["-xf", "-", "-C"])
        .arg(dest_dir)
        .stdin(Stdio::from(gzip_stdout))
        .spawn()
    {
        Ok(c) => c,
        Err(e) => {
            let _ = gzip_child.kill();
            let _ = gzip_child.wait();
            return Err(format!("Failed to execute tar: {}", e));
        }
    };

    let tar_status = tar_child
        .wait()
        .map_err(|e| format!("Failed waiting for tar: {}", e))?;
    let gzip_status = gzip_child
        .wait()
        .map_err(|e| format!("Failed waiting for gzip: {}", e))?;

    if !gzip_status.success() {
        return Err(format!("gzip failed (exit {:?})", gzip_status.code()));
    }
    if !tar_status.success() {
        return Err(format!("tar extraction failed (exit {:?})", tar_status.code()));
    }
    Ok(())
}

/// Extracts a `.tar.gz` archive by piping `gzip -dc` directly into `tar -xf -`.
#[allow(dead_code)]
fn extract_tar_gz(src: &Path, dest_dir: &Path) -> Result<(), String> {
    let f = File::open(src).map_err(|e| format!("Failed to open archive {}: {}", src.display(), e))?;
    extract_tar_gz_from_file(f, dest_dir)
}

fn run_rish_pm_install(runner: &str, apk_path: &Path) -> Result<(), i32> {
    let cmd_str = build_pm_install_cmd(apk_path);
    match Command::new(runner).args(["-c", &cmd_str]).status() {
        Ok(s) if s.success() => Ok(()),
        Ok(s) => Err(s.code().unwrap_or(1)),
        Err(_) => Err(1),
    }
}

fn env_or_default(key: &str, default_val: &str) -> String {
    env::var(key)
        .ok()
        .filter(|v| !v.trim().is_empty())
        .unwrap_or_else(|| default_val.to_string())
}

fn resolve_home_and_prefix() -> (PathBuf, PathBuf) {
    let exe_dir = env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(|d| d.to_path_buf()));
    let inferred_prefix = exe_dir
        .as_ref()
        .and_then(|d| d.parent().map(|p| p.to_path_buf()))
        .unwrap_or_else(|| PathBuf::from("/data/user/0/com.paragrav/files/usr"));
    let prefix = PathBuf::from(env_or_default(
        "PREFIX",
        &inferred_prefix.to_string_lossy(),
    ));
    let inferred_home = prefix
        .parent()
        .map(|p| p.to_path_buf())
        .unwrap_or_else(|| PathBuf::from("/data/user/0/com.paragrav/files"));
    let home = PathBuf::from(env_or_default("HOME", &inferred_home.to_string_lossy()));
    (home, prefix)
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

fn build_pm_install_cmd(apk_path: &Path) -> String {
    format!("pm install -r {}", shell_quote(&apk_path.to_string_lossy()))
}

fn json_escape(s: &str) -> String {
    agy_common::json::escape_str(s)
}

fn json_string_array(items: &[String]) -> String {
    let mut out = String::from("[");
    for (i, item) in items.iter().enumerate() {
        if i > 0 {
            out.push(',');
        }
        out.push_str(&json_escape(item));
    }
    out.push(']');
    out
}

fn now_unix_secs() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0)
}

fn format_timestamp_tag() -> String {
    let (y, m, d, hh, mm, ss) = agy_common::time::unix_secs_to_utc(now_unix_secs());
    format!("{:04}{:02}{:02}_{:02}{:02}{:02}", y, m, d, hh, mm, ss)
}

fn format_human_size(bytes: u64) -> String {
    const KB: f64 = 1024.0;
    const MB: f64 = KB * 1024.0;
    const GB: f64 = MB * 1024.0;
    let b = bytes as f64;
    if b >= GB {
        format!("{:.2} GB", b / GB)
    } else if b >= MB {
        format!("{:.2} MB", b / MB)
    } else if b >= KB {
        format!("{:.1} KB", b / KB)
    } else {
        format!("{} B", bytes)
    }
}

fn dir_size_bytes(path: &Path) -> u64 {
    dir_size_bytes_depth(path, 0)
}

fn dir_size_bytes_depth(path: &Path, depth: usize) -> u64 {
    if depth > MAX_DIR_DEPTH {
        return 0;
    }
    let Ok(entries) = fs::read_dir(path) else {
        return 0;
    };
    let mut total = 0u64;
    for entry in entries.flatten() {
        let p = entry.path();
        let Ok(meta) = fs::symlink_metadata(&p) else {
            continue;
        };
        if meta.is_file() {
            total = total.saturating_add(meta.len());
        } else if meta.is_dir() {
            total = total.saturating_add(dir_size_bytes_depth(&p, depth + 1));
        }
    }
    total
}

fn count_subdirs(path: &Path) -> usize {
    let Ok(entries) = fs::read_dir(path) else {
        return 0;
    };
    entries
        .flatten()
        .filter(|e| e.file_type().map(|t| t.is_dir()).unwrap_or(false))
        .count()
}

fn run_capture(program: &str, args: &[&str]) -> Option<String> {
    let out = Command::new(program).args(args).output().ok()?;
    if out.status.success() {
        Some(String::from_utf8_lossy(&out.stdout).to_string())
    } else {
        None
    }
}

#[cfg(test)]
fn is_safe_tar_entry(entry: &str) -> bool {
    let trimmed = entry.trim();
    if trimmed.is_empty() {
        return true;
    }
    normalize_relative_tar_path(trimmed, true).is_ok()
}

const MAX_TAR_META_BYTES: u64 = 1024 * 1024;

#[derive(Default)]
struct PaxOverrides {
    path: Option<String>,
    linkpath: Option<String>,
    size: Option<u64>,
}

fn normalize_relative_tar_path(raw: &str, allow_empty_dir: bool) -> Result<Vec<String>, String> {
    if raw.contains('\0') {
        return Err("NUL byte in tar entry path".to_string());
    }
    if raw.starts_with('/') {
        return Err(format!("Absolute path not permitted in archive: {}", raw));
    }
    let mut comps = Vec::new();
    for seg in raw.split('/') {
        match seg {
            "" | "." => continue,
            ".." => {
                return Err(format!("Path traversal '..' in archive entry: {}", raw));
            }
            other => comps.push(other.to_string()),
        }
    }
    if !allow_empty_dir && comps.is_empty() {
        return Err(format!("Empty or root-only archive entry path: {}", raw));
    }
    Ok(comps)
}

fn split_clean_abs_components(path: &str) -> Result<Vec<&str>, String> {
    if !path.starts_with('/') {
        return Err(format!("Expected absolute path: {}", path));
    }
    let mut segs = Vec::new();
    for seg in path.split('/') {
        match seg {
            "" | "." => continue,
            ".." => {
                return Err(format!(
                    "Path traversal '..' not permitted in absolute symlink target: {}",
                    path
                ));
            }
            other => segs.push(other),
        }
    }
    if segs.is_empty() {
        return Err(format!("Root-only absolute symlink target not permitted: {}", path));
    }
    Ok(segs)
}

fn validate_symlink_target_with_root(
    entry_comps: &[String],
    target: &str,
    allowed_abs_gemini_root: Option<&Path>,
) -> Result<Vec<String>, String> {
    if target.is_empty() {
        return Err("Empty symlink target in archive".to_string());
    }
    if target.contains('\0') {
        return Err("NUL byte in symlink target".to_string());
    }
    if target.starts_with('/') {
        // Official plugins (e.g. gdrive) create absolute symlinks inside ~/.gemini/ pointing
        // to scripts strictly inside the same <home>/.gemini/ tree. Allow only those; reject
        // everything else (including <home>/usr, shared_prefs, /etc, or any '..' segment).
        if let Some(gemini_root) = allowed_abs_gemini_root {
            if entry_comps.first().map(|s| s.as_str()) == Some(".gemini") {
                let root_str = gemini_root.to_string_lossy();
                let root_segs = split_clean_abs_components(&root_str)?;
                let target_segs = split_clean_abs_components(target)?;
                if target_segs.len() > root_segs.len()
                    && target_segs[..root_segs.len()] == root_segs[..]
                {
                    let mut rel = Vec::with_capacity(1 + target_segs.len() - root_segs.len());
                    rel.push(".gemini".to_string());
                    for seg in &target_segs[root_segs.len()..] {
                        rel.push((*seg).to_string());
                    }
                    return Ok(rel);
                }
            }
        }
        return Err(format!("Absolute symlink target not permitted: {}", target));
    }
    let mut resolved: Vec<String> = entry_comps[..entry_comps.len().saturating_sub(1)].to_vec();
    let mut descended = false;
    for seg in target.split('/') {
        match seg {
            "" | "." => continue,
            ".." => {
                if descended {
                    return Err(format!(
                        "Non-canonical '..' after path segment in symlink target: {}",
                        target
                    ));
                }
                if resolved.pop().is_none() {
                    return Err(format!("Symlink target escapes extraction root: {}", target));
                }
            }
            other => {
                descended = true;
                resolved.push(other.to_string());
            }
        }
    }
    Ok(resolved)
}

fn parse_tar_number(field: &[u8]) -> Result<u64, String> {
    if field.is_empty() {
        return Ok(0);
    }
    if field[0] & 0x80 != 0 {
        // GNU base-256 encoding: bit 7 set, bit 6 is two's-complement sign bit.
        if field[0] & 0x40 != 0 {
            return Err("Negative base-256 number in tar header".to_string());
        }
        let mut val: u64 = (field[0] & 0x3f) as u64;
        for &b in &field[1..] {
            val = val
                .checked_mul(256)
                .and_then(|v| v.checked_add(b as u64))
                .ok_or_else(|| "Tar base-256 number overflow".to_string())?;
        }
        return Ok(val);
    }
    let nul_end = field.iter().position(|&b| b == 0).unwrap_or(field.len());
    let s = std::str::from_utf8(&field[..nul_end])
        .map_err(|_| "Invalid UTF-8 in tar numeric field".to_string())?
        .trim();
    if s.is_empty() {
        return Ok(0);
    }
    let mut val = 0u64;
    for ch in s.bytes() {
        if !(b'0'..=b'7').contains(&ch) {
            return Err(format!("Invalid octal digit in tar header field: {:?}", s));
        }
        val = val
            .checked_mul(8)
            .and_then(|v| v.checked_add((ch - b'0') as u64))
            .ok_or_else(|| "Tar octal number overflow".to_string())?;
    }
    Ok(val)
}

fn verify_tar_checksum(block: &[u8; 512]) -> Result<(), String> {
    let stored = parse_tar_number(&block[148..156])?;
    let mut unsigned_sum = 0u64;
    let mut signed_sum = 0i64;
    for (idx, &b) in block.iter().enumerate() {
        let eff = if (148..156).contains(&idx) { b' ' } else { b };
        unsigned_sum += eff as u64;
        signed_sum += (eff as i8) as i64;
    }
    if stored == unsigned_sum || (signed_sum >= 0 && stored == signed_sum as u64) {
        Ok(())
    } else {
        Err("Invalid tar header checksum".to_string())
    }
}

fn cstr_field(bytes: &[u8]) -> String {
    let end = bytes.iter().position(|&b| b == 0).unwrap_or(bytes.len());
    String::from_utf8_lossy(&bytes[..end]).into_owned()
}

fn read_block_or_eof<R: Read>(reader: &mut R, block: &mut [u8; 512]) -> Result<bool, String> {
    let mut filled = 0usize;
    while filled < 512 {
        match reader.read(&mut block[filled..]) {
            Ok(0) => {
                if filled == 0 {
                    return Ok(false);
                }
                return Err("Truncated tar header block".to_string());
            }
            Ok(n) => filled += n,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) => return Err(format!("Failed reading tar stream: {}", e)),
        }
    }
    Ok(true)
}

fn read_exact_bytes<R: Read>(reader: &mut R, buf: &mut [u8]) -> Result<(), String> {
    let mut filled = 0usize;
    while filled < buf.len() {
        match reader.read(&mut buf[filled..]) {
            Ok(0) => return Err("Unexpected EOF while reading tar entry".to_string()),
            Ok(n) => filled += n,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) => return Err(format!("Failed reading tar entry: {}", e)),
        }
    }
    Ok(())
}

fn skip_exact_bytes<R: Read>(reader: &mut R, mut remaining: u64) -> Result<(), String> {
    let mut scratch = [0u8; 8192];
    while remaining > 0 {
        let to_read = remaining.min(scratch.len() as u64) as usize;
        match reader.read(&mut scratch[..to_read]) {
            Ok(0) => return Err("Unexpected EOF while skipping tar entry data".to_string()),
            Ok(n) => remaining -= n as u64,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) => return Err(format!("Failed skipping tar entry data: {}", e)),
        }
    }
    Ok(())
}

fn parse_pax_records(data: &[u8], out: &mut PaxOverrides) -> Result<(), String> {
    let mut pos = 0usize;
    while pos < data.len() {
        let Some(rel_sp) = data[pos..].iter().position(|&b| b == b' ') else {
            return Err("Malformed PAX header record (missing length delimiter)".to_string());
        };
        let len_str = std::str::from_utf8(&data[pos..pos + rel_sp])
            .map_err(|_| "Invalid UTF-8 in PAX record length".to_string())?;
        if len_str.is_empty() || !len_str.bytes().all(|b| b.is_ascii_digit()) {
            return Err(format!("Invalid PAX record length: {:?}", len_str));
        }
        let rec_len: usize = len_str
            .parse()
            .map_err(|_| format!("Invalid PAX record length: {:?}", len_str))?;
        let Some(rec_end) = pos.checked_add(rec_len) else {
            return Err("Invalid PAX record length bounds".to_string());
        };
        if rec_len <= rel_sp + 2 || rec_end > data.len() {
            return Err("Invalid PAX record length bounds".to_string());
        }
        if data[rec_end - 1] != b'\n' {
            return Err("PAX record missing trailing newline".to_string());
        }
        let body = &data[pos + rel_sp + 1..rec_end - 1];
        let Some(eq_idx) = body.iter().position(|&b| b == b'=') else {
            return Err("Malformed PAX record (missing '=')".to_string());
        };
        let key = &body[..eq_idx];
        let val = &body[eq_idx + 1..];
        match key {
            b"path" => {
                out.path = Some(String::from_utf8_lossy(val).into_owned());
            }
            b"linkpath" => {
                out.linkpath = Some(String::from_utf8_lossy(val).into_owned());
            }
            b"size" => {
                let s = std::str::from_utf8(val)
                    .map_err(|_| "Invalid UTF-8 in PAX size".to_string())?;
                if s.is_empty() || !s.bytes().all(|b| b.is_ascii_digit()) {
                    return Err(format!("Invalid PAX size: {:?}", s));
                }
                let sz = s
                    .parse::<u64>()
                    .map_err(|_| format!("Invalid PAX size: {:?}", s))?;
                out.size = Some(sz);
            }
            k if k.starts_with(b"GNU.sparse.") => {
                return Err("Sparse PAX entries are not permitted in backup archives".to_string());
            }
            _ => {}
        }
        pos = rec_end;
    }
    Ok(())
}

#[cfg(test)]
fn validate_tar_stream<R: Read>(reader: R) -> Result<(), String> {
    validate_tar_stream_with_root(reader, None)
}

fn validate_tar_stream_with_root<R: Read>(
    mut reader: R,
    allowed_abs_gemini_root: Option<&Path>,
) -> Result<(), String> {
    let mut symlinks: HashSet<Vec<String>> = HashSet::new();
    let mut seen_parents: HashSet<Vec<String>> = HashSet::new();
    let mut pending_gnu_name: Option<String> = None;
    let mut pending_gnu_link: Option<String> = None;
    let mut pending_pax: Option<PaxOverrides> = None;
    let mut global_pax = PaxOverrides::default();
    let mut zero_blocks = 0usize;
    let mut entry_count = 0usize;
    let mut total_bytes = 0u64;
    let mut block = [0u8; 512];

    while read_block_or_eof(&mut reader, &mut block)? {
        if block.iter().all(|&b| b == 0) {
            zero_blocks += 1;
            if zero_blocks >= 2 {
                let drained = io::copy(&mut reader.by_ref().take(MAX_TAR_TRAILER_DRAIN_BYTES + 1), &mut io::sink())
                    .map_err(|e| format!("Failed draining tar trailer: {}", e))?;
                if drained > MAX_TAR_TRAILER_DRAIN_BYTES {
                    return Err("Oversized tar trailer exceeds safety limit".to_string());
                }
                break;
            }
            continue;
        }
        zero_blocks = 0;
        entry_count += 1;
        if entry_count > MAX_RESTORE_ENTRIES {
            return Err(format!(
                "Archive entry count exceeds safety limit ({})",
                MAX_RESTORE_ENTRIES
            ));
        }

        verify_tar_checksum(&block)?;
        let typeflag = block[156];
        let hdr_size = parse_tar_number(&block[124..136])?;

        match typeflag {
            b'L' | b'K' | b'x' | b'g' => {
                if hdr_size > MAX_TAR_META_BYTES {
                    return Err(format!(
                        "Oversized tar metadata header ({} bytes)",
                        hdr_size
                    ));
                }
                let padded = hdr_size
                    .checked_add(511)
                    .map(|v| (v / 512) * 512)
                    .ok_or_else(|| "Tar metadata size overflow".to_string())?;
                let mut meta = vec![0u8; hdr_size as usize];
                read_exact_bytes(&mut reader, &mut meta)?;
                skip_exact_bytes(&mut reader, padded - hdr_size)?;
                match typeflag {
                    b'L' => {
                        while meta.last() == Some(&0) {
                            meta.pop();
                        }
                        pending_gnu_name = Some(String::from_utf8_lossy(&meta).into_owned());
                    }
                    b'K' => {
                        while meta.last() == Some(&0) {
                            meta.pop();
                        }
                        pending_gnu_link = Some(String::from_utf8_lossy(&meta).into_owned());
                    }
                    b'x' => {
                        let pax = pending_pax.get_or_insert_with(PaxOverrides::default);
                        parse_pax_records(&meta, pax)?;
                    }
                    b'g' => {
                        parse_pax_records(&meta, &mut global_pax)?;
                    }
                    _ => unreachable!(),
                }
                continue;
            }
            _ => {}
        }

        let pax = pending_pax.take();
        let gnu_name = pending_gnu_name.take();
        let gnu_link = pending_gnu_link.take();

        let raw_name = pax
            .as_ref()
            .and_then(|p| p.path.clone())
            .or(gnu_name)
            .or_else(|| global_pax.path.clone())
            .unwrap_or_else(|| {
                let name = cstr_field(&block[0..100]);
                if &block[257..263] == b"ustar\0" {
                    let prefix = cstr_field(&block[345..500]);
                    if !prefix.is_empty() {
                        return format!("{}/{}", prefix, name);
                    }
                }
                name
            });

        let raw_link = pax
            .as_ref()
            .and_then(|p| p.linkpath.clone())
            .or(gnu_link)
            .or_else(|| global_pax.linkpath.clone())
            .unwrap_or_else(|| cstr_field(&block[157..257]));

        let entry_size = pax
            .as_ref()
            .and_then(|p| p.size)
            .or(global_pax.size)
            .unwrap_or(hdr_size);

        total_bytes = total_bytes.saturating_add(entry_size);
        if total_bytes > MAX_RESTORE_TOTAL_BYTES {
            return Err(format!(
                "Archive decompressed size exceeds safety limit ({} bytes)",
                MAX_RESTORE_TOTAL_BYTES
            ));
        }

        match typeflag {
            b'0' | b'\0' | b'7' => {
                let is_legacy_dir = raw_name.ends_with('/');
                if is_legacy_dir && (entry_size != 0 || hdr_size != 0) {
                    return Err(format!(
                        "Non-zero size on legacy directory tar entry not permitted: {}",
                        raw_name
                    ));
                }
                let comps = normalize_relative_tar_path(&raw_name, is_legacy_dir)?;
                if allowed_abs_gemini_root.is_some()
                    && !comps.is_empty()
                    && !is_allowed_restore_top_level(&comps[0])
                {
                    return Err(format!(
                        "Archive entry targets disallowed top-level path outside restore allowlist: {}",
                        raw_name
                    ));
                }
                for k in 1..=comps.len() {
                    if symlinks.contains(&comps[..k]) {
                        return Err(format!(
                            "Archive entry traverses or overwrites symlinked path: {}",
                            raw_name
                        ));
                    }
                }
                let parent_limit = if is_legacy_dir {
                    comps.len()
                } else {
                    comps.len().saturating_sub(1)
                };
                for k in 1..=parent_limit {
                    seen_parents.insert(comps[..k].to_vec());
                }
            }
            b'5' => {
                if entry_size != 0 || hdr_size != 0 {
                    return Err(format!(
                        "Non-zero size on directory tar entry not permitted: {}",
                        raw_name
                    ));
                }
                let comps = normalize_relative_tar_path(&raw_name, true)?;
                if allowed_abs_gemini_root.is_some()
                    && !comps.is_empty()
                    && !is_allowed_restore_top_level(&comps[0])
                {
                    return Err(format!(
                        "Archive directory targets disallowed top-level path outside restore allowlist: {}",
                        raw_name
                    ));
                }
                for k in 1..=comps.len() {
                    if symlinks.contains(&comps[..k]) {
                        return Err(format!(
                            "Archive directory traverses or overwrites symlinked path: {}",
                            raw_name
                        ));
                    }
                }
                for k in 1..=comps.len() {
                    seen_parents.insert(comps[..k].to_vec());
                }
            }
            b'2' => {
                if entry_size != 0 || hdr_size != 0 {
                    return Err(format!(
                        "Non-zero size on symlink tar entry not permitted: {}",
                        raw_name
                    ));
                }
                let comps = normalize_relative_tar_path(&raw_name, false)?;
                if allowed_abs_gemini_root.is_some()
                    && !comps.is_empty()
                    && !is_allowed_restore_top_level(&comps[0])
                {
                    return Err(format!(
                        "Symlink entry targets disallowed top-level path outside restore allowlist: {}",
                        raw_name
                    ));
                }
                for k in 1..=comps.len() {
                    if symlinks.contains(&comps[..k]) {
                        return Err(format!(
                            "Symlink entry traverses or duplicates symlinked path: {}",
                            raw_name
                        ));
                    }
                }
                if seen_parents.contains(&comps) {
                    return Err(format!(
                        "Symlink entry collides with existing parent directory: {}",
                        raw_name
                    ));
                }
                let _resolved_target =
                    validate_symlink_target_with_root(&comps, &raw_link, allowed_abs_gemini_root)?;
                for k in 1..comps.len() {
                    seen_parents.insert(comps[..k].to_vec());
                }
                symlinks.insert(comps);
            }
            b'1' => {
                return Err(format!(
                    "Hardlink entry not permitted in backup archive: {} -> {}",
                    raw_name, raw_link
                ));
            }
            b'3' => {
                return Err(format!(
                    "Character device entry not permitted in backup archive: {}",
                    raw_name
                ));
            }
            b'4' => {
                return Err(format!(
                    "Block device entry not permitted in backup archive: {}",
                    raw_name
                ));
            }
            b'6' => {
                return Err(format!(
                    "FIFO entry not permitted in backup archive: {}",
                    raw_name
                ));
            }
            other => {
                return Err(format!(
                    "Unsupported tar entry type '{}' (0x{:02x}) for: {}",
                    other as char, other, raw_name
                ));
            }
        }

        let padded = entry_size
            .checked_add(511)
            .map(|v| (v / 512) * 512)
            .ok_or_else(|| "Tar entry size overflow".to_string())?;
        if padded > 0 {
            skip_exact_bytes(&mut reader, padded)?;
        }
    }

    if pending_gnu_name.is_some() || pending_gnu_link.is_some() || pending_pax.is_some() {
        return Err("Dangling tar metadata header at end of archive".to_string());
    }
    Ok(())
}

#[cfg(test)]
#[cfg_attr(not(unix), allow(dead_code))]
fn validate_tar_gz(archive: &Path) -> Result<(), String> {
    validate_tar_gz_for_home(archive, None)
}

fn validate_tar_gz_file_for_home(src_file: File, home: Option<&Path>) -> Result<(), String> {
    let mut child = Command::new("gzip")
        .args(["-dc"])
        .stdin(Stdio::from(src_file))
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| format!("Failed to run gzip for archive validation: {}", e))?;

    let Some(stdout) = child.stdout.take() else {
        let _ = child.kill();
        let _ = child.wait();
        return Err("Failed to capture gzip stdout".to_string());
    };
    let stderr_handle = child.stderr.take().map(|mut err_pipe| {
        thread::spawn(move || {
            let mut retained = Vec::new();
            let mut buf = [0u8; 4096];
            loop {
                match err_pipe.read(&mut buf) {
                    Ok(0) => break,
                    Ok(n) => {
                        let avail = MAX_GZIP_ERR_BYTES.saturating_sub(retained.len());
                        if avail > 0 {
                            retained.extend_from_slice(&buf[..n.min(avail)]);
                        }
                    }
                    Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
                    Err(_) => break,
                }
            }
            retained
        })
    });

    let gemini_root = home.map(|h| h.join(".gemini"));
    let validation = validate_tar_stream_with_root(BufReader::new(stdout), gemini_root.as_deref());
    if let Err(err) = validation {
        let _ = child.kill();
        let _ = child.wait();
        if let Some(h) = stderr_handle {
            let _ = h.join();
        }
        return Err(err);
    }

    let status = child
        .wait()
        .map_err(|e| format!("Failed waiting for gzip: {}", e))?;
    let stderr_bytes = stderr_handle
        .and_then(|h| h.join().ok())
        .unwrap_or_default();
    if !status.success() {
        let stderr = String::from_utf8_lossy(&stderr_bytes);
        return Err(format!(
            "Invalid gzip archive (exit {:?}): {}",
            status.code(),
            stderr.trim()
        ));
    }
    Ok(())
}

#[cfg_attr(not(test), allow(dead_code))]
fn validate_tar_gz_for_home(archive: &Path, home: Option<&Path>) -> Result<(), String> {
    let f = File::open(archive)
        .map_err(|e| format!("Failed to open archive {}: {}", archive.display(), e))?;
    validate_tar_gz_file_for_home(f, home)
}

fn is_valid_pkg_name(name: &str) -> bool {
    !name.is_empty()
        && !name.starts_with('-')
        && name
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'+' | b'.' | b'_' | b':' | b'-'))
}

fn parse_pkg_names_from_manifest_json(json_str: &str) -> Vec<String> {
    let Ok(root) = agy_common::json::parse(json_str) else {
        return Vec::new();
    };
    let Some(arr) = root.get("pkg").and_then(|v| v.as_arr()) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for item in arr {
        let Some(s) = item.as_str() else {
            continue;
        };
        if let Some(first_tok) = s.split_whitespace().next() {
            if !first_tok.starts_with("Listing") {
                let pkg_name = first_tok.split('/').next().unwrap_or(first_tok);
                if is_valid_pkg_name(pkg_name) {
                    out.push(pkg_name.to_string());
                }
            }
        }
    }
    out
}

fn usage() {
    println!(
        "\
Paragrav Safe Upgrade & State Preservation Manager (agy-upgrade)

Usage:
  agy-upgrade backup [--include-secrets] [destination.tar.gz]
                                            Create a backup of agent brain, skills, rules, and
                                            user package manifests. Credential/token files and
                                            shell history are excluded by default; pass
                                            --include-secrets to archive them anyway.
  agy-upgrade restore [backup.tar.gz]       Restore agent brain, skills, and reinstall user packages.
  agy-upgrade apply [--include-secrets] <path_to_apk>
                                            Safe 1-step upgrade: backs up current state, then
                                            installs new APK via pm install -r.
  agy-upgrade list                          List all available backups (default: $HOME/agy-backups).
  agy-upgrade status                        Display current agent memory, skills, and package stats.
  agy-upgrade --version | -V                Show version information."
    );
}

fn cmd_backup(dest_arg: Option<&str>, exclude_secrets: bool) -> i32 {
    let (home, prefix) = resolve_home_and_prefix();
    let backup_root = default_backup_root();
    let dest = dest_arg
        .map(PathBuf::from)
        .unwrap_or_else(|| backup_root.join(format!("backup_{}.tar.gz", format_timestamp_tag())));
    if dest_arg.is_none() {
        if let Err(e) = ensure_private_dir(&backup_root) {
            eprintln!(
                "[ERROR] Cannot create backup directory {}: {}",
                backup_root.display(),
                e
            );
            return 1;
        }
    }
    if let Some(parent) = dest.parent().filter(|p| !p.as_os_str().is_empty()) {
        if let Err(e) = fs::create_dir_all(parent) {
            eprintln!(
                "[ERROR] Cannot create destination directory {}: {}",
                parent.display(),
                e
            );
            return 1;
        }
    }

    println!("============================================================");
    println!("  AGY SAFE BACKUP: Preserving Agent Brain, Skills & Packages");
    println!("============================================================");
    println!("[*] Destination: {}", dest.display());
    println!("[*] Scanning Home: {}", home.display());
    println!("[*] Scanning Prefix: {}", prefix.display());

    let pkg_lines: Vec<String> = run_capture("pkg", &["installed"])
        .map(|s| s.lines().map(|l| l.trim().to_string()).filter(|l| !l.is_empty()).collect())
        .unwrap_or_default();
    let pip_lines: Vec<String> = run_capture("pip", &["list", "--format=freeze"])
        .map(|s| s.lines().map(|l| l.trim().to_string()).filter(|l| !l.is_empty()).collect())
        .unwrap_or_default();
    let npm_raw = run_capture("npm", &["list", "-g", "--depth=0", "--json"])
        .map(|s| s.trim().to_string())
        .filter(|s| s.starts_with('{') && agy_common::json::parse(s).is_ok())
        .unwrap_or_else(|| "{}".to_string());

    let tmp_meta_dir = home.join("backup_meta");
    let _ = fs::remove_dir_all(&tmp_meta_dir);
    if let Err(e) = fs::create_dir_all(&tmp_meta_dir) {
        eprintln!("[ERROR] Cannot create metadata staging dir: {}", e);
        return 1;
    }

    let manifests_json = format!(
        "{{\n  \"pkg\": {},\n  \"pip\": {},\n  \"npm\": {}\n}}\n",
        json_string_array(&pkg_lines),
        json_string_array(&pip_lines),
        npm_raw
    );
    if let Err(e) = fs::write(tmp_meta_dir.join("manifests.json"), manifests_json) {
        let _ = fs::remove_dir_all(&tmp_meta_dir);
        eprintln!("[ERROR] Failed to write manifests.json: {}", e);
        return 1;
    }

    let metadata_json = format!(
        "{{\n  \"timestamp\": {},\n  \"home\": {},\n  \"prefix\": {},\n  \"packages_count\": {},\n  \"pip_count\": {},\n  \"exclude_secrets\": {}\n}}\n",
        now_unix_secs(),
        json_escape(&home.to_string_lossy()),
        json_escape(&prefix.to_string_lossy()),
        pkg_lines.len(),
        pip_lines.len(),
        exclude_secrets
    );
    if let Err(e) = fs::write(tmp_meta_dir.join("metadata.json"), metadata_json) {
        let _ = fs::remove_dir_all(&tmp_meta_dir);
        eprintln!("[ERROR] Failed to write metadata.json: {}", e);
        return 1;
    }

    println!("[*] Packaging Agent State (.gemini, brain, skills, configs)...");
    let mut tar_items: Vec<String> = Vec::new();
    let has_gemini = home.join(".gemini").is_dir();
    if has_gemini {
        if exclude_secrets {
            println!("  + Adding ~/.gemini (excluding OAuth tokens, account credentials, and key files)");
        } else {
            println!("  + Adding ~/.gemini (conversations, brain, skills, rules, config)");
            eprintln!(
                "[SECURITY WARNING] Backing up ~/.gemini in plaintext to {}{}.\n\
                 This archive may contain OAuth tokens, Google account credentials, and API keys.\n\
                 Protect or delete the archive after migration, or drop --include-secrets to omit credential files.",
                dest.display(),
                if is_shared_storage_path(&dest) {
                    " (world-accessible shared storage)"
                } else {
                    ""
                }
            );
        }
        tar_items.push(".gemini".to_string());
    }
    let shell_confs: &[&str] = if exclude_secrets {
        &[".bashrc", ".profile", ".gitconfig"]
    } else {
        &[".bashrc", ".profile", ".gitconfig", ".bash_history"]
    };
    for conf in shell_confs {
        if home.join(conf).is_file() {
            println!("  + Adding {}", conf);
            tar_items.push(conf.to_string());
        }
    }
    tar_items.push("backup_meta".to_string());

    let tar_res = create_tar_gz(&dest, &home, &tar_items, exclude_secrets);
    let _ = fs::remove_dir_all(&tmp_meta_dir);

    if let Err(e) = tar_res {
        eprintln!("[ERROR] {}", e);
        return 1;
    }
    restrict_file(&dest);

    let latest = backup_root.join("latest.tar.gz");
    if dest != latest && backup_root.is_dir() {
        let _ = copy_file_private_atomic(&dest, &latest);
    }
    let size_bytes = fs::metadata(&dest).map(|m| m.len()).unwrap_or(0);
    println!(
        "[SUCCESS] Backup created successfully: {} ({:.2} MB)",
        dest.display(),
        size_bytes as f64 / (1024.0 * 1024.0)
    );
    if latest.is_file() {
        println!("[SUCCESS] Updated latest pointer: {}", latest.display());
    }
    if dest_arg.is_none() {
        println!(
            "[NOTE] Saved in app-private storage ({}). Uninstalling the app deletes $HOME; \
             before a clean-install uninstall, pass a shared-storage path (e.g. agy-upgrade backup {}/latest.tar.gz).",
            backup_root.display(),
            LEGACY_BACKUP_ROOT
        );
    }
    0
}

fn cmd_restore(src_arg: Option<&str>) -> i32 {
    let (home, _) = resolve_home_and_prefix();
    let src = src_arg
        .map(PathBuf::from)
        .unwrap_or_else(|| {
            let primary = default_backup_root().join("latest.tar.gz");
            if primary.is_file() {
                primary
            } else {
                PathBuf::from(LEGACY_BACKUP_ROOT).join("latest.tar.gz")
            }
        });
    if !src.is_file() {
        eprintln!("[ERROR] Backup archive not found: {}", src.display());
        return 1;
    }

    println!("============================================================");
    println!("  AGY SAFE RESTORE: Restoring Agent State & Dependencies");
    println!("============================================================");
    println!("[*] Source: {}", src.display());
    println!("[*] Restoring to: {}", home.display());

    // Open the archive ONCE and validate + extract from the exact same file descriptor
    // to eliminate shared-storage TOCTOU file swaps between validation and extraction.
    let mut src_file = match File::open(&src) {
        Ok(f) => f,
        Err(e) => {
            eprintln!("[ERROR] Failed to open backup archive {}: {}", src.display(), e);
            return 1;
        }
    };
    let validate_fd = match src_file.try_clone() {
        Ok(f) => f,
        Err(e) => {
            eprintln!("[ERROR] Failed to duplicate archive descriptor: {}", e);
            return 1;
        }
    };
    if let Err(reason) = validate_tar_gz_file_for_home(validate_fd, Some(&home)) {
        eprintln!("[SECURITY ERROR] Unsafe or invalid backup archive: {}", reason);
        return 1;
    }
    if let Err(e) = src_file.seek(SeekFrom::Start(0)) {
        eprintln!("[ERROR] Failed to rewind archive descriptor: {}", e);
        return 1;
    }
    if let Err(e) = extract_tar_gz_from_file(src_file, &home) {
        eprintln!("[ERROR] Restore extraction failed: {}", e);
        return 1;
    }
    println!("[OK] Agent state, brain, and configs restored.");

    let meta_dir = home.join("backup_meta");
    let manifests_file = meta_dir.join("manifests.json");
    let mut pkg_rc = 0i32;
    if let Ok(content) = fs::read_to_string(&manifests_file) {
        let pkgs = parse_pkg_names_from_manifest_json(&content);
        if !pkgs.is_empty() {
            println!("[*] Found {} saved user packages.", pkgs.len());
            println!("[*] Reinstalling missing user dependencies...");
            let mut pkg_cmd = Command::new("pkg");
            pkg_cmd.arg("install").args(&pkgs);
            match pkg_cmd.status() {
                Ok(s) if s.success() => {}
                Ok(s) => {
                    pkg_rc = s.code().unwrap_or(1);
                    eprintln!("[ERROR] pkg install failed with exit code {}", pkg_rc);
                }
                Err(e) => {
                    pkg_rc = 1;
                    eprintln!("[ERROR] Failed to execute pkg install: {}", e);
                }
            }
        }
    }
    let _ = fs::remove_dir_all(&meta_dir);

    println!("[*] Aligning paths and symlinks with agy-fix-paths...");
    let _ = Command::new("agy-fix-paths").status();
    if pkg_rc != 0 {
        return pkg_rc;
    }
    println!("[SUCCESS] All agent memory, skills, and dependencies fully restored!");
    0
}

fn cmd_apply(apk_arg: &str, exclude_secrets: bool) -> i32 {
    let apk_path = Path::new(apk_arg);
    if !apk_path.is_file() {
        eprintln!("[ERROR] APK file not found: {}", apk_arg);
        return 1;
    }
    let abs_apk = fs::canonicalize(apk_path).unwrap_or_else(|_| {
        if apk_path.is_absolute() {
            apk_path.to_path_buf()
        } else {
            env::current_dir()
                .map(|cwd| cwd.join(apk_path))
                .unwrap_or_else(|_| apk_path.to_path_buf())
        }
    });

    println!("============================================================");
    println!("  AGY IN-PLACE SAFE UPGRADE");
    println!("============================================================");
    println!(">>> Step 1/3: Creating pre-update safeguard backup...");
    let pre_backup = default_backup_root()
        .join(format!("pre_update_{}.tar.gz", format_timestamp_tag()));
    if let Some(parent) = pre_backup.parent() {
        if let Err(e) = ensure_private_dir(parent) {
            eprintln!("[ERROR] Cannot create backup directory: {}", e);
            return 1;
        }
    }
    let backup_rc = cmd_backup(Some(&pre_backup.to_string_lossy()), exclude_secrets);
    if backup_rc != 0 {
        return backup_rc;
    }

    println!("\n>>> Step 2/3: Installing updated APK: {}", abs_apk.display());
    let rish_ok = run_capture("rish", &["-c", "id"])
        .map(|s| s.contains("uid="))
        .unwrap_or(false);

    if rish_ok {
        println!("[*] Shizuku is active! Performing silent in-place upgrade via pm install -r...");
        match run_rish_pm_install("rish", &abs_apk) {
            Ok(()) => println!("[OK] APK installed successfully via Shizuku!"),
            Err(code) => {
                eprintln!("[ERROR] Shizuku pm install -r failed with exit code {}.", code);
                return code;
            }
        }
    } else {
        println!("[*] Shizuku is not available or server is not running.");
        let shared_dir = PathBuf::from("/storage/emulated/0/Download");
        let shared_apk = shared_dir.join("agy_update.apk");
        let _ = fs::create_dir_all(&shared_dir);
        if let Err(e) = fs::copy(&abs_apk, &shared_apk) {
            eprintln!("[ERROR] Cannot copy APK to {}: {}", shared_apk.display(), e);
            return 1;
        }
        println!("[*] APK prepared at shared location: {}", shared_apk.display());

        let shared_str = shared_apk.to_string_lossy().to_string();
        let opened = Command::new("termux-open")
            .args([
                "--view",
                "--content-type",
                "application/vnd.android.package-archive",
                &shared_str,
            ])
            .status()
            .map(|s| s.success())
            .unwrap_or(false)
            || Command::new("xdg-open")
                .arg(&shared_str)
                .status()
                .map(|s| s.success())
                .unwrap_or(false);

        if !opened {
            println!("\n============================================================");
            println!("  MANUAL / SYSTEM INSTALL INSTRUCTION");
            println!("============================================================");
            println!("1. Open your Android File Manager.");
            println!("2. Go to 'Downloads' folder.");
            println!("3. Tap on 'agy_update.apk' to install the update.");
            println!("============================================================");
        }
    }

    println!("\n>>> Step 3/3: Upgrade completed!");
    println!("All conversation histories, brain artifacts, and custom skills are preserved.");
    0
}

fn cmd_list() -> i32 {
    let roots: Vec<PathBuf> = vec![default_backup_root(), PathBuf::from(LEGACY_BACKUP_ROOT)];
    let mut any = false;
    for root in &roots {
        let mut items: Vec<(String, u64)> = Vec::new();
        if let Ok(entries) = fs::read_dir(root) {
            for entry in entries.flatten() {
                let p = entry.path();
                if p.is_file() && p.extension().and_then(|e| e.to_str()) == Some("gz") {
                    let name = p
                        .file_name()
                        .and_then(|n| n.to_str())
                        .unwrap_or("")
                        .to_string();
                    let size = fs::metadata(&p).map(|m| m.len()).unwrap_or(0);
                    items.push((name, size));
                }
            }
        }
        items.sort_by(|a, b| b.0.cmp(&a.0));
        println!("Available Backups in {}:", root.display());
        println!("------------------------------------------------------------");
        if items.is_empty() {
            println!("No backups found yet.");
        } else {
            any = true;
            for (name, size) in items {
                println!("  {:<38} {}", name, format_human_size(size));
            }
        }
    }
    if !any {
        println!("No backups found yet.");
    }
    println!("------------------------------------------------------------");
    0
}

fn cmd_status() -> i32 {
    let (home, prefix) = resolve_home_and_prefix();
    let gemini = home.join(".gemini");
    let brain = gemini.join("antigravity-app/brain");
    let skills_cfg = gemini.join("config/skills");
    let skills_legacy = gemini.join("antigravity-app/skills");

    println!("============================================================");
    println!("  AGY AGENT & ENVIRONMENT STATUS");
    println!("============================================================");
    println!("App Root (HOME):    {}", home.display());
    println!("Prefix (PREFIX):    {}", prefix.display());

    if brain.is_dir() {
        let conv_count = count_subdirs(&brain);
        let brain_size = format_human_size(dir_size_bytes(&brain));
        println!("Conversations:      {} active conversations ({})", conv_count, brain_size);
    } else {
        println!("Conversations:      0 (clean state)");
    }

    let skill_count = count_subdirs(&skills_cfg) + count_subdirs(&skills_legacy);
    println!("Custom Skills:      {} installed", skill_count);

    let pkg_count = run_capture("pkg", &["installed"])
        .map(|s| s.lines().filter(|l| !l.trim().is_empty()).count())
        .unwrap_or(0);
    println!("Installed Packages: {} packages", pkg_count);
    println!("============================================================");
    let _ = std::io::stdout().flush();
    0
}

fn main() {
    let args: Vec<String> = env::args().collect();
    let action = args.get(1).map(|s| s.as_str()).unwrap_or("help");
    let rest = if args.len() > 2 { &args[2..] } else { &[][..] };
    let code = if matches!(action, "backup" | "restore" | "apply" | "install" | "list" | "status")
        && rest.iter().any(|a| a == "--help" || a == "-h")
    {
        usage();
        0
    } else {
        match action {
            "backup" => match parse_backup_args(rest) {
                Ok((dest, exclude_secrets)) => cmd_backup(dest.as_deref(), exclude_secrets),
                Err(e) => {
                    eprintln!("[ERROR] {}", e);
                    2
                }
            },
            "restore" => match parse_restore_args(rest) {
                Ok(src) => cmd_restore(src.as_deref()),
                Err(e) => {
                    eprintln!("[ERROR] {}", e);
                    2
                }
            },
            "apply" | "install" => match parse_apply_args(rest) {
                Ok((apk, exclude_secrets)) => cmd_apply(&apk, exclude_secrets),
                Err(e) => {
                    eprintln!("[ERROR] {}", e);
                    2
                }
            },
            "list" => cmd_list(),
            "status" => cmd_status(),
            "--version" | "-V" | "version" => {
                println!("agy-upgrade {}", env!("CARGO_PKG_VERSION"));
                0
            }
            "help" | "--help" | "-h" => {
                usage();
                0
            }
            other => {
                eprintln!("Unknown command: {}", other);
                usage();
                1
            }
        }
    };
    process::exit(code);
}

#[cfg(test)]
mod tests {
    use super::*;

    fn build_tar_header(name: &str, typeflag: u8, linkname: &str, size: u64) -> [u8; 512] {
        let mut hdr = [0u8; 512];
        let nb = name.as_bytes();
        hdr[..nb.len().min(100)].copy_from_slice(&nb[..nb.len().min(100)]);
        hdr[100..108].copy_from_slice(b"0000644\0");
        hdr[108..116].copy_from_slice(b"0000000\0");
        hdr[116..124].copy_from_slice(b"0000000\0");
        let sz_str = format!("{:011o}\0", size);
        hdr[124..136].copy_from_slice(sz_str.as_bytes());
        hdr[136..148].copy_from_slice(b"00000000000\0");
        hdr[148..156].copy_from_slice(b"        ");
        hdr[156] = typeflag;
        let lb = linkname.as_bytes();
        hdr[157..157 + lb.len().min(100)].copy_from_slice(&lb[..lb.len().min(100)]);
        hdr[257..263].copy_from_slice(b"ustar\0");
        hdr[263..265].copy_from_slice(b"00");
        let sum: u64 = hdr.iter().map(|&b| b as u64).sum();
        let chk_str = format!("{:06o}\0 ", sum);
        hdr[148..156].copy_from_slice(chk_str.as_bytes());
        hdr
    }

    fn append_tar_entry(buf: &mut Vec<u8>, name: &str, typeflag: u8, linkname: &str, data: &[u8]) {
        buf.extend_from_slice(&build_tar_header(name, typeflag, linkname, data.len() as u64));
        buf.extend_from_slice(data);
        let rem = data.len() % 512;
        if rem != 0 {
            buf.extend(std::iter::repeat_n(0u8, 512 - rem));
        }
    }

    fn finalize_tar(mut buf: Vec<u8>) -> Vec<u8> {
        buf.extend_from_slice(&[0u8; 1024]);
        buf
    }

    #[test]
    fn tar_validator_accepts_normal_files_and_safe_relative_symlink() {
        let mut tar = Vec::new();
        append_tar_entry(&mut tar, "./", b'5', "", &[]);
        append_tar_entry(&mut tar, ".gemini/", b'5', "", &[]);
        append_tar_entry(&mut tar, ".gemini/config/settings.json", b'0', "", b"{}");
        append_tar_entry(&mut tar, ".gemini/skills/shared/", b'5', "", &[]);
        append_tar_entry(&mut tar, ".gemini/skills/shared/SKILL.md", b'0', "", b"# Skill");
        append_tar_entry(
            &mut tar,
            ".gemini/skills/link_skill",
            b'2',
            "../skills/shared",
            &[],
        );
        append_tar_entry(&mut tar, ".bashrc", b'0', "", b"export PATH=$PATH\n");
        let tar = finalize_tar(tar);
        assert!(validate_tar_stream(&tar[..]).is_ok());
    }

    #[test]
    fn tar_validator_rejects_absolute_symlink_escape_and_symlink_parent_traversal() {
        // Classic two-stage escape: evil -> /data/user/0/com.paragrav/files, then evil/.bashrc
        let mut tar = Vec::new();
        append_tar_entry(&mut tar, "evil", b'2', "/data/user/0/com.paragrav/files", &[]);
        append_tar_entry(&mut tar, "evil/.bashrc", b'0', "", b"pwned");
        let tar = finalize_tar(tar);
        let err = validate_tar_stream(&tar[..]).unwrap_err();
        assert!(err.contains("Absolute symlink target"), "unexpected err: {}", err);

        // Even with a safe relative symlink, later entries must NOT traverse through the symlinked parent.
        let mut tar2 = Vec::new();
        append_tar_entry(&mut tar2, "safe_link", b'2', "real_dir", &[]);
        append_tar_entry(&mut tar2, "safe_link/.bashrc", b'0', "", b"sneaky");
        let tar2 = finalize_tar(tar2);
        let err2 = validate_tar_stream(&tar2[..]).unwrap_err();
        assert!(
            err2.contains("traverses or overwrites symlinked path"),
            "unexpected err: {}",
            err2
        );
    }

    #[test]
    fn tar_validator_rejects_relative_symlink_escaping_root() {
        let mut tar = Vec::new();
        append_tar_entry(&mut tar, "sub/escape", b'2', "../../etc/passwd", &[]);
        let tar = finalize_tar(tar);
        let err = validate_tar_stream(&tar[..]).unwrap_err();
        assert!(err.contains("escapes extraction root"), "unexpected err: {}", err);

        // Also reject non-canonical '..' after a path segment (symlink-chain escape vector).
        let mut tar2 = Vec::new();
        append_tar_entry(&mut tar2, "a/up", b'2', "..", &[]);
        append_tar_entry(&mut tar2, "chain", b'2', "a/up/..", &[]);
        let tar2 = finalize_tar(tar2);
        assert!(validate_tar_stream(&tar2[..]).is_err());
    }

    #[test]
    fn tar_validator_rejects_hardlinks_devices_and_fifos() {
        // Hardlink ('1')
        let mut hardlink_tar = Vec::new();
        append_tar_entry(&mut hardlink_tar, "hl", b'1', ".bashrc", &[]);
        assert!(validate_tar_stream(&finalize_tar(hardlink_tar)[..])
            .unwrap_err()
            .contains("Hardlink"));

        // Char device ('3')
        let mut char_dev = Vec::new();
        append_tar_entry(&mut char_dev, "dev/null", b'3', "", &[]);
        assert!(validate_tar_stream(&finalize_tar(char_dev)[..])
            .unwrap_err()
            .contains("Character device"));

        // Block device ('4')
        let mut blk_dev = Vec::new();
        append_tar_entry(&mut blk_dev, "dev/sda", b'4', "", &[]);
        assert!(validate_tar_stream(&finalize_tar(blk_dev)[..])
            .unwrap_err()
            .contains("Block device"));

        // FIFO ('6')
        let mut fifo_tar = Vec::new();
        append_tar_entry(&mut fifo_tar, "my_pipe", b'6', "", &[]);
        assert!(validate_tar_stream(&finalize_tar(fifo_tar)[..])
            .unwrap_err()
            .contains("FIFO"));
    }

    #[test]
    fn tar_validator_handles_gnu_longlink_and_pax_escape() {
        // GNU LongLink ('K') hiding an absolute symlink target
        let mut tar = Vec::new();
        let long_target = b"/data/user/0/com.paragrav/files\0";
        append_tar_entry(&mut tar, "././@LongLink", b'K', "", long_target);
        append_tar_entry(&mut tar, "sneaky_link", b'2', "harmless", &[]);
        assert!(validate_tar_stream(&finalize_tar(tar)[..]).is_err());

        // PAX extended header ('x') hiding a traversal path
        let mut pax_tar = Vec::new();
        let body = " path=../../etc/evil\n";
        let pax_rec = format!("{}{}", body.len() + 2, body);
        assert_eq!(pax_rec.len(), body.len() + 2);
        append_tar_entry(&mut pax_tar, "PaxHeader/a", b'x', "", pax_rec.as_bytes());
        append_tar_entry(&mut pax_tar, "safe_name.txt", b'0', "", b"hi");
        let err = validate_tar_stream(&finalize_tar(pax_tar)[..]).unwrap_err();
        assert!(err.contains("Path traversal"), "unexpected err: {}", err);
    }

    #[cfg(unix)]
    #[test]
    fn validate_tar_gz_end_to_end() {
        let tmp_dir = env::temp_dir().join(format!("agy_upgrade_test_{}", process::id()));
        let _ = fs::create_dir_all(&tmp_dir);
        let good_gz = tmp_dir.join("good.tar.gz");
        let bad_gz = tmp_dir.join("bad.tar.gz");

        let mut good_tar = Vec::new();
        append_tar_entry(&mut good_tar, ".gemini/ok.txt", b'0', "", b"hello");
        let good_tar = finalize_tar(good_tar);
        let mut gz = Command::new("gzip")
            .args(["-c"])
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .expect("spawn gzip");
        gz.stdin.as_mut().unwrap().write_all(&good_tar).unwrap();
        let gz_out = gz.wait_with_output().unwrap();
        assert!(gz_out.status.success());
        fs::write(&good_gz, &gz_out.stdout).unwrap();
        assert!(validate_tar_gz(&good_gz).is_ok());

        let mut bad_tar = Vec::new();
        append_tar_entry(&mut bad_tar, "evil", b'2', "../../etc/passwd", &[]);
        let bad_tar = finalize_tar(bad_tar);
        let mut gz2 = Command::new("gzip")
            .args(["-c"])
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .expect("spawn gzip");
        gz2.stdin.as_mut().unwrap().write_all(&bad_tar).unwrap();
        let gz2_out = gz2.wait_with_output().unwrap();
        assert!(gz2_out.status.success());
        fs::write(&bad_gz, &gz2_out.stdout).unwrap();
        assert!(validate_tar_gz(&bad_gz).is_err());

        let _ = fs::remove_dir_all(&tmp_dir);
    }

    #[test]
    fn tar_validator_rejects_nonzero_size_on_dir_symlink_and_v7_dir() {
        // Directory ('5') with size=512 hiding a malicious symlink header
        let mut dir_smuggle = Vec::new();
        dir_smuggle.extend_from_slice(&build_tar_header("dir1/", b'5', "", 512));
        dir_smuggle.extend_from_slice(&build_tar_header("evil_hidden", b'2', "/etc/passwd", 0));
        let err = validate_tar_stream(&finalize_tar(dir_smuggle)[..]).unwrap_err();
        assert!(
            err.contains("Non-zero size on directory"),
            "unexpected err: {}",
            err
        );

        // Symlink ('2') with size=512 hiding a malicious symlink header
        let mut sym_smuggle = Vec::new();
        sym_smuggle.extend_from_slice(&build_tar_header("link1", b'2', "target", 512));
        sym_smuggle.extend_from_slice(&build_tar_header("evil_hidden", b'2', "/etc/passwd", 0));
        let err2 = validate_tar_stream(&finalize_tar(sym_smuggle)[..]).unwrap_err();
        assert!(
            err2.contains("Non-zero size on symlink"),
            "unexpected err: {}",
            err2
        );

        // V7 legacy directory ('0' with trailing '/') with size=512 hiding a malicious header
        let mut v7_smuggle = Vec::new();
        v7_smuggle.extend_from_slice(&build_tar_header("legacy_dir/", b'0', "", 512));
        v7_smuggle.extend_from_slice(&build_tar_header("evil_hidden", b'2', "/etc/passwd", 0));
        let err3 = validate_tar_stream(&finalize_tar(v7_smuggle)[..]).unwrap_err();
        assert!(
            err3.contains("Non-zero size on legacy directory"),
            "unexpected err: {}",
            err3
        );

        // Valid zero-size V7 legacy directory should still be accepted
        let mut v7_ok = Vec::new();
        v7_ok.extend_from_slice(&build_tar_header("legacy_dir/", b'0', "", 0));
        assert!(validate_tar_stream(&finalize_tar(v7_ok)[..]).is_ok());
    }

    #[test]
    fn parse_tar_number_base256_detects_overflow_and_negative() {
        // Valid 256
        let mut ok_256 = [0u8; 12];
        ok_256[0] = 0x80;
        ok_256[10] = 0x01;
        assert_eq!(parse_tar_number(&ok_256).unwrap(), 256);

        // Valid u64::MAX
        let max_u64 = [
            0x80, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
        ];
        assert_eq!(parse_tar_number(&max_u64).unwrap(), u64::MAX);

        // Overflow (u64::MAX + 1): byte 3 non-zero shifts out of u64
        let overflow_1 = [
            0x80, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
        ];
        assert!(parse_tar_number(&overflow_1)
            .unwrap_err()
            .contains("overflow"));

        // Overflow in first byte
        let overflow_2 = [0x81, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0];
        assert!(parse_tar_number(&overflow_2)
            .unwrap_err()
            .contains("overflow"));

        // Negative base-256
        let neg = [0xff; 12];
        assert!(parse_tar_number(&neg).unwrap_err().contains("Negative"));
    }

    #[test]
    fn tar_traversal_guard() {
        assert!(is_safe_tar_entry(".gemini/config/settings.json"));
        assert!(is_safe_tar_entry(".bashrc"));
        assert!(!is_safe_tar_entry("/etc/passwd"));
        assert!(!is_safe_tar_entry("../escape"));
        assert!(!is_safe_tar_entry(".gemini/../../escape"));
    }

    #[test]
    fn json_escape_and_pkg_parse() {
        assert_eq!(json_escape("a\"b\\c\n"), "\"a\\\"b\\\\c\\n\"");
        let manifest = r#"{"pkg": ["git/stable 2.40", "Listing...", "python/stable 3.12"], "pip": []}"#;
        let parsed = parse_pkg_names_from_manifest_json(manifest);
        assert_eq!(parsed, vec!["git".to_string(), "python".to_string()]);
    }

    #[test]
    fn human_size_formatting() {
        assert_eq!(format_human_size(512), "512 B");
        assert_eq!(format_human_size(2048), "2.0 KB");
        assert_eq!(format_human_size(5 * 1024 * 1024), "5.00 MB");
    }

    #[test]
    fn shell_quote_neutralizes_injection_payloads() {
        assert_eq!(shell_quote(""), "''");
        assert_eq!(shell_quote("/sdcard/app.apk"), "'/sdcard/app.apk'");
        assert_eq!(shell_quote("/tmp/$(id).apk"), "'/tmp/$(id).apk'");
        assert_eq!(shell_quote("/tmp/`id`.apk"), "'/tmp/`id`.apk'");
        assert_eq!(shell_quote("/tmp/a\"b;id.apk"), "'/tmp/a\"b;id.apk'");
        assert_eq!(shell_quote("/tmp/a'b.apk"), "'/tmp/a'\\''b.apk'");
        assert_eq!(shell_quote("/tmp/a b\nid.apk"), "'/tmp/a b\nid.apk'");

        let cmd = build_pm_install_cmd(Path::new("/tmp/a'$(id)`id`\"; \n.apk"));
        assert_eq!(
            cmd,
            "pm install -r '/tmp/a'\\''$(id)`id`\"; \n.apk'"
        );
    }

    #[cfg(unix)]
    #[test]
    fn shell_quote_roundtrips_literally_in_posix_sh() {
        let payload = "/tmp/evil $(id) `uname` \"dq\" 'sq'; echo pwned\nsecond_line.apk";
        let script = format!("printf '%s' {}", shell_quote(payload));
        let out = Command::new("sh")
            .args(["-c", &script])
            .output()
            .expect("sh execution failed");
        assert!(out.status.success());
        assert_eq!(String::from_utf8_lossy(&out.stdout), payload);
    }

    #[test]
    fn parse_backup_and_apply_args_handle_exclude_secrets_and_reject_unknown() {
        let s = |v: &[&str]| v.iter().map(|x| x.to_string()).collect::<Vec<_>>();
        // Secrets are excluded by default (V23); --include-secrets opts back in.
        assert_eq!(parse_backup_args(&s(&[])), Ok((None, true)));
        assert_eq!(
            parse_backup_args(&s(&["/tmp/a.tar.gz"])),
            Ok((Some("/tmp/a.tar.gz".into()), true))
        );
        assert_eq!(
            parse_backup_args(&s(&["--exclude-secrets"])),
            Ok((None, true))
        );
        assert_eq!(
            parse_backup_args(&s(&["--include-secrets"])),
            Ok((None, false))
        );
        assert_eq!(
            parse_backup_args(&s(&["--include-secrets", "/tmp/a.tar.gz"])),
            Ok((Some("/tmp/a.tar.gz".into()), false))
        );
        assert_eq!(
            parse_backup_args(&s(&["--exclude-secrets", "/tmp/a.tar.gz"])),
            Ok((Some("/tmp/a.tar.gz".into()), true))
        );
        assert_eq!(
            parse_backup_args(&s(&["/tmp/a.tar.gz", "--exclude-secrets"])),
            Ok((Some("/tmp/a.tar.gz".into()), true))
        );
        assert!(parse_backup_args(&s(&["--bogus"])).is_err());
        assert!(parse_backup_args(&s(&["a", "b"])).is_err());

        assert_eq!(
            parse_apply_args(&s(&["--exclude-secrets", "/tmp/app.apk"])),
            Ok(("/tmp/app.apk".into(), true))
        );
        assert_eq!(
            parse_apply_args(&s(&["/tmp/app.apk"])),
            Ok(("/tmp/app.apk".into(), true))
        );
        assert_eq!(
            parse_apply_args(&s(&["--include-secrets", "/tmp/app.apk"])),
            Ok(("/tmp/app.apk".into(), false))
        );
        assert!(parse_apply_args(&s(&[])).is_err());
        assert!(parse_apply_args(&s(&["--bad-flag", "a.apk"])).is_err());

        assert_eq!(parse_restore_args(&s(&[])), Ok(None));
        assert_eq!(
            parse_restore_args(&s(&["/tmp/a.tar.gz"])),
            Ok(Some("/tmp/a.tar.gz".into()))
        );
        assert!(parse_restore_args(&s(&["--bogus"])).is_err());
        assert!(parse_restore_args(&s(&["a", "b"])).is_err());

        assert!(is_shared_storage_path(Path::new("/storage/emulated/0/Documents/x.tar.gz")));
        assert!(is_shared_storage_path(Path::new("/sdcard/Download/x.tar.gz")));
        assert!(!is_shared_storage_path(Path::new("/data/user/0/com.paragrav/files/x.tar.gz")));
    }

    #[test]
    fn default_backup_root_is_private_home_directory() {
        let root = default_backup_root();
        assert!(
            !is_shared_storage_path(&root),
            "backup root must not live on world-readable shared storage: {}",
            root.display()
        );
        assert!(root.ends_with(BACKUP_DIR_NAME));
        let (home, _) = resolve_home_and_prefix();
        assert_eq!(root, home.join(BACKUP_DIR_NAME));
    }

    #[test]
    fn ensure_private_dir_creates_0700_directory() {
        let root = env::temp_dir().join(format!("agy_upgrade_privdir_{}", process::id()));
        let _ = fs::remove_dir_all(&root);
        let nested = root.join("a").join("b");
        ensure_private_dir(&nested).unwrap();
        assert!(nested.is_dir());
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = fs::metadata(&nested).unwrap().permissions().mode() & 0o777;
            assert_eq!(mode, 0o700, "expected 0700, got {:o}", mode);
        }
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn restrict_file_sets_0600() {
        let dir = env::temp_dir().join(format!("agy_upgrade_privfile_{}", process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        let f = dir.join("backup.tar.gz");
        fs::write(&f, b"x").unwrap();
        restrict_file(&f);
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = fs::metadata(&f).unwrap().permissions().mode() & 0o777;
            assert_eq!(mode, 0o600, "expected 0600, got {:o}", mode);
        }
        let _ = fs::remove_dir_all(&dir);
    }

    #[cfg(unix)]
    #[test]
    fn backup_exclude_secrets_omits_credential_files_while_default_preserves_them() {
        let root = env::temp_dir().join(format!(
            "agy_upgrade_secrets_test_{}_{}",
            process::id(),
            now_unix_secs()
        ));
        let _ = fs::remove_dir_all(&root);
        let home = root.join("home");
        fs::create_dir_all(home.join(".gemini/config")).unwrap();
        fs::write(home.join(".gemini/agy-google-accounts.json"), b"{\"tok\":\"x\"}").unwrap();
        fs::write(home.join(".gemini/jetski-standalone-oauth-token"), b"oauth-secret").unwrap();
        fs::write(home.join(".gemini/config/.elevenlabs_api_key"), b"key-123").unwrap();
        fs::write(home.join(".gemini/config/mcp_config.json"), b"{\"mcpServers\":{}}").unwrap();
        fs::write(home.join(".gemini/config/local_llm_config.json"), b"{\"hfToken\":\"hf_secret\"}").unwrap();
        fs::write(home.join(".gemini/config/settings.json"), b"{\"theme\":\"dark\"}").unwrap();
        fs::write(home.join(".bashrc"), b"export FOO=1\n").unwrap();
        fs::write(home.join(".bash_history"), b"export SECRET=1\n").unwrap();

        let filtered_tar = root.join("filtered.tar.gz");
        let items_filtered = vec![".gemini".to_string(), ".bashrc".to_string()];
        create_tar_gz(&filtered_tar, &home, &items_filtered, true).unwrap();
        assert!(validate_tar_gz(&filtered_tar).is_ok());

        let list_tar_gz = |archive: &Path| -> String {
            let mut gz = Command::new("gzip")
                .args(["-dc", "--"])
                .arg(archive)
                .stdout(Stdio::piped())
                .spawn()
                .unwrap();
            let gz_out = gz.stdout.take().unwrap();
            let out = Command::new("tar")
                .args(["-tf", "-"])
                .stdin(Stdio::from(gz_out))
                .output()
                .unwrap();
            assert!(gz.wait().unwrap().success());
            assert!(out.status.success());
            String::from_utf8_lossy(&out.stdout).into_owned()
        };

        let listed = list_tar_gz(&filtered_tar);
        assert!(listed.contains(".gemini/config/settings.json"), "listed: {}", listed);
        assert!(listed.contains(".bashrc"), "listed: {}", listed);
        assert!(!listed.contains("agy-google-accounts.json"), "leaked accounts: {}", listed);
        assert!(!listed.contains("jetski-standalone-oauth-token"), "leaked oauth: {}", listed);
        assert!(!listed.contains(".elevenlabs_api_key"), "leaked api key: {}", listed);
        assert!(!listed.contains("mcp_config.json"), "leaked mcp_config.json: {}", listed);
        assert!(!listed.contains("local_llm_config.json"), "leaked local_llm_config.json: {}", listed);
        assert!(!listed.contains(".bash_history"), "leaked history: {}", listed);

        // Default (exclude_secrets = false) is opt-in via --include-secrets and keeps everything.
        let full_tar = root.join("full.tar.gz");
        let items_full = vec![
            ".gemini".to_string(),
            ".bashrc".to_string(),
            ".bash_history".to_string(),
        ];
        create_tar_gz(&full_tar, &home, &items_full, false).unwrap();
        assert!(validate_tar_gz(&full_tar).is_ok());
        let full_listed = list_tar_gz(&full_tar);
        assert!(full_listed.contains("agy-google-accounts.json"));
        assert!(full_listed.contains("jetski-standalone-oauth-token"));
        assert!(full_listed.contains("mcp_config.json"));
        assert!(full_listed.contains("local_llm_config.json"));
        assert!(full_listed.contains(".bash_history"));

        let _ = fs::remove_dir_all(&root);
    }

    #[cfg(unix)]
    #[test]
    fn run_rish_pm_install_propagates_nonzero_exit_code() {
        let root = env::temp_dir().join(format!("agy_upgrade_rc_test_{}", process::id()));
        let _ = fs::remove_dir_all(&root);
        fs::create_dir_all(&root).unwrap();
        let fake_rish = root.join("fake_rish.sh");
        let sh = if Path::new("/system/bin/sh").exists() {
            "/system/bin/sh"
        } else {
            "/bin/sh"
        };
        let fake_rish_str = fake_rish.to_string_lossy().into_owned();
        let created = Command::new(sh)
            .args([
                "-c",
                "printf '#!%s\\nexit 7\\n' \"$1\" > \"$2\" && chmod 0755 \"$2\"",
                "--",
                sh,
                &fake_rish_str,
            ])
            .status()
            .unwrap();
        assert!(created.success());

        let res = run_rish_pm_install(&fake_rish.to_string_lossy(), Path::new("/tmp/test.apk"));
        assert_eq!(res, Err(7));

        let missing = run_rish_pm_install(
            &root.join("does_not_exist").to_string_lossy(),
            Path::new("/tmp/test.apk"),
        );
        assert_eq!(missing, Err(1));

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn live_file_change_tar_stderr_accepts_only_benign_warnings() {
        assert!(is_live_file_change_tar_stderr(
            "tar: .gemini: file changed as we read it\n"
        ));
        assert!(is_live_file_change_tar_stderr(
            "tar: .gemini/antigravity-app/logs/a.log: file changed as we read it\n\
             tar: .gemini/tmp/x: File removed before we read it\n\
             tar: .gemini/wal: File shrank by 128 bytes; padding with zeros\n\
             tar: Exiting with failure status due to previous errors\n"
        ));
        assert!(!is_live_file_change_tar_stderr(""));
        assert!(!is_live_file_change_tar_stderr(
            "tar: Exiting with failure status due to previous errors\n"
        ));
        assert!(!is_live_file_change_tar_stderr(
            "tar: .gemini: file changed as we read it\n\
             tar: .gemini/secret: Cannot open: Permission denied\n"
        ));
        assert!(!is_live_file_change_tar_stderr(
            "tar: missing: Cannot stat: No such file or directory\n"
        ));
    }

    #[test]
    fn tar_validator_allows_absolute_symlink_inside_home_gemini_only() {
        let gemini_root = Path::new("/data/user/0/com.paragrav/files/.gemini");

        // Official plugin symlink inside ~/.gemini -> strictly inside <home>/.gemini/
        let mut good_buf = Vec::new();
        append_tar_entry(
            &mut good_buf,
            ".gemini/antigravity-app/bin/gdrive",
            b'2',
            "/data/user/0/com.paragrav/files/.gemini/config/plugins/gdrive/skills/gdrive/scripts/gdrive",
            b"",
        );
        let good = finalize_tar(good_buf);
        assert!(validate_tar_stream_with_root(good.as_slice(), Some(gemini_root)).is_ok());
        // Without home context, absolute symlinks remain rejected
        assert!(validate_tar_stream(good.as_slice()).is_err());

        // Escapes outside <home>/.gemini/ MUST remain rejected
        for (entry, target) in [
            (".gemini/antigravity-app/bin/evil", "/etc/passwd"),
            (
                ".gemini/antigravity-app/bin/usr_escape",
                "/data/user/0/com.paragrav/files/usr/bin/bash",
            ),
            (
                ".gemini/antigravity-app/bin/prefs_escape",
                "/data/user/0/com.paragrav/shared_prefs/agy_ai_models_prefs.xml",
            ),
            (
                ".gemini/antigravity-app/bin/dotdot_escape",
                "/data/user/0/com.paragrav/files/.gemini/../../shared_prefs/x.xml",
            ),
            (
                "outside_gemini_link",
                "/data/user/0/com.paragrav/files/.gemini/config/ok.txt",
            ),
        ] {
            let mut bad_buf = Vec::new();
            append_tar_entry(&mut bad_buf, entry, b'2', target, b"");
            let bad = finalize_tar(bad_buf);
        assert!(
            validate_tar_stream_with_root(bad.as_slice(), Some(gemini_root)).is_err(),
            "expected rejection for {} -> {}",
            entry,
            target
        );
        }
    }

    #[test]
    fn parse_pax_records_rejects_length_overflow_without_wrapping() {
        let mut pax = PaxOverrides::default();
        // Valid first record ("6 a=1\n" is 6 bytes) advances pos > 0; second uses usize::MAX to test checked_add.
        let payload = format!("6 a=1\n{} b=2\n", usize::MAX);
        let err = parse_pax_records(payload.as_bytes(), &mut pax).unwrap_err();
        assert!(err.contains("Invalid PAX record length bounds"), "got: {}", err);

        // Reject '+' prefixed lengths and sizes
        assert!(parse_pax_records(b"+7 a=1\n", &mut pax)
            .unwrap_err()
            .contains("Invalid PAX record length"));
        assert!(parse_pax_records(b"11 size=+5\n", &mut pax)
            .unwrap_err()
            .contains("Invalid PAX size"));

        // Reject all GNU.sparse.* PAX keys (including sparse 0.0/0.1/1.0 extensions)
        assert!(parse_pax_records(b"23 GNU.sparse.offset=0\n", &mut pax)
            .unwrap_err()
            .contains("Sparse PAX"));
        assert!(parse_pax_records(b"22 GNU.sparse.map=0,1\n", &mut pax)
            .unwrap_err()
            .contains("Sparse PAX"));
    }

    #[test]
    fn tar_validator_rejects_directory_then_symlink_collision() {
        let mut tar = Vec::new();
        append_tar_entry(&mut tar, "dir/", b'5', "", &[]);
        append_tar_entry(&mut tar, "dir", b'2', "other", &[]);
        let err = validate_tar_stream(&finalize_tar(tar)[..]).unwrap_err();
        assert!(err.contains("collides with existing parent directory"), "got: {}", err);
    }

    #[test]
    fn parse_pkg_names_rejects_option_injection_and_handles_json() {
        let manifest = r#"{
            "meta": {"pkg": ["ignored"]},
            "pkg": [
                "git/stable 2.40",
                "--option-inject",
                "-oAcquire::http::Proxy=evil",
                "bad;pkg",
                "c++-dev/stable 1.0",
                "python3.12/stable 3.12"
            ]
        }"#;
        let parsed = parse_pkg_names_from_manifest_json(manifest);
        assert_eq!(
            parsed,
            vec![
                "git".to_string(),
                "c++-dev".to_string(),
                "python3.12".to_string(),
            ]
        );
    }

    #[test]
    fn secret_exclude_patterns_match_app_file_provider_backups_and_state() {
        for pat in [
            "agy-google-accounts.json.bak",
            "mcp_config.json.tmp",
            "local_llm_config.json.bak",
            ".bash_history.1",
            "agent_browser.state",
            "agent_browser.state.tmp",
            "DevToolsActivePort",
            "DevToolsActivePort.bak",
        ] {
            assert!(
                SECRET_EXCLUDE_PATTERNS.iter().any(|p| {
                    if let Some(prefix) = p.strip_suffix(".*") {
                        pat.starts_with(prefix) && pat.as_bytes().get(prefix.len()) == Some(&b'.')
                    } else {
                        *p == pat
                    }
                }),
                "expected secret exclusion coverage for {}",
                pat
            );
        }
    }
}
