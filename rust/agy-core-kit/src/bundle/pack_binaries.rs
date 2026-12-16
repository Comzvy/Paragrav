//! Copies the core binary, glibc dynamic loader, and system/browser/privilege shims into `bin/`.

use std::fs;
use std::io;
use std::path::Path;

use crate::unpack::permissions::make_executable;

pub const BROWSER_DELEGATES: [(&str, &str); 7] = [
    ("chrome.sh", "chrome"),
    ("chromium.sh", "chromium"),
    ("gnome_open.sh", "gnome-open"),
    ("google_chrome.sh", "google-chrome"),
    ("open.sh", "open"),
    ("sensible_browser.sh", "sensible-browser"),
    ("x_www_browser.sh", "x-www-browser"),
];

const XDG_DELEGATE_FALLBACK: &str = "#!/system/bin/sh\nexec \"$(dirname \"$0\")/xdg-open\" \"$@\"\n";

fn create_relative_symlink(target: &str, link_path: &Path) -> io::Result<()> {
    if fs::symlink_metadata(link_path).is_ok() {
        fs::remove_file(link_path)?;
    }

    #[cfg(unix)]
    {
        std::os::unix::fs::symlink(target, link_path)
    }
    #[cfg(windows)]
    {
        std::os::windows::fs::symlink_file(target, link_path)
    }
    #[cfg(not(any(unix, windows)))]
    {
        let _ = target;
        Err(io::Error::new(
            io::ErrorKind::Unsupported,
            "symbolic links are not supported on this platform",
        ))
    }
}

/// Packs `core_bin_path`, `loader_path`, and shims from `shims_dir` into `dest_bin_dir`.
///
/// Returns the ordered list of installed filenames inside `dest_bin_dir`.
pub fn pack_binaries(
    core_bin_path: &Path,
    loader_path: &Path,
    shims_dir: &Path,
    dest_bin_dir: &Path,
) -> io::Result<Vec<String>> {
    fs::create_dir_all(dest_bin_dir)?;
    let mut installed = Vec::new();

    // 1. Staged core binary -> bin/liblanguage_server.so
    if !core_bin_path.is_file() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Core binary not found: {}", core_bin_path.display()),
        ));
    }
    let dest_core = dest_bin_dir.join("liblanguage_server.so");
    fs::copy(core_bin_path, &dest_core)?;
    make_executable(&dest_core)?;
    installed.push("liblanguage_server.so".to_string());

    // 2. Glibc dynamic loader (libloader.so for Android app, ld-linux-aarch64.so.1 for Linux scripts)
    if !loader_path.is_file() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Loader not found: {}", loader_path.display()),
        ));
    }
    let dest_loader = dest_bin_dir.join("libloader.so");
    fs::copy(loader_path, &dest_loader)?;
    make_executable(&dest_loader)?;
    installed.push("libloader.so".to_string());

    let dest_ld = dest_bin_dir.join("ld-linux-aarch64.so.1");
    fs::copy(loader_path, &dest_ld)?;
    make_executable(&dest_ld)?;
    installed.push("ld-linux-aarch64.so.1".to_string());

    // 3. Canonical xdg-open from system shims
    let sys_dir = shims_dir.join("system");
    let xdg_src = sys_dir.join("xdg_open.sh");
    if xdg_src.is_file() {
        let dst_xdg = dest_bin_dir.join("xdg-open");
        fs::copy(&xdg_src, &dst_xdg)?;
        make_executable(&dst_xdg)?;
        installed.push("xdg-open".to_string());
    }

    // 4. Browser delegate shims (relative symlink to xdg-open with script fallback)
    let browser_dir = shims_dir.join("browser");
    if browser_dir.is_dir() {
        for (src_name, dst_name) in BROWSER_DELEGATES {
            let dst_f = dest_bin_dir.join(dst_name);
            if create_relative_symlink("xdg-open", &dst_f).is_err() {
                let src_f = browser_dir.join(src_name);
                if src_f.is_file() {
                    fs::copy(&src_f, &dst_f)?;
                } else {
                    fs::write(&dst_f, XDG_DELEGATE_FALLBACK)?;
                }
                make_executable(&dst_f)?;
            }
            installed.push(dst_name.to_string());
        }
    }

    // 5. System open_helper shim
    if sys_dir.is_dir() {
        let src_open_helper = sys_dir.join("open_helper.sh");
        if src_open_helper.is_file() {
            let dst_f = dest_bin_dir.join("open_helper");
            if create_relative_symlink("xdg-open", &dst_f).is_err() {
                fs::copy(&src_open_helper, &dst_f)?;
                make_executable(&dst_f)?;
            }
            installed.push("open_helper".to_string());
        }
    }

    // 6. Privilege shims (rish + optional rish_shizuku.dex)
    let priv_dir = shims_dir.join("privilege");
    if priv_dir.is_dir() {
        let src_rish = priv_dir.join("rish.sh");
        if src_rish.is_file() {
            let dst_f = dest_bin_dir.join("rish");
            fs::copy(&src_rish, &dst_f)?;
            make_executable(&dst_f)?;
            installed.push("rish".to_string());
        }

        let src_dex = priv_dir.join("rish_shizuku.dex");
        if src_dex.is_file() {
            let dst_dex = dest_bin_dir.join("rish_shizuku.dex");
            fs::copy(&src_dex, &dst_dex)?;
            installed.push("rish_shizuku.dex".to_string());
        }
    }

    Ok(installed)
}
