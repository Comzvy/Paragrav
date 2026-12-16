//! High-level orchestrator assembling the complete runtime directory and `manifest.json`.

use std::io;
use std::path::Path;

use crate::bundle::layout::create_layout;
use crate::bundle::pack_binaries::pack_binaries;
use crate::bundle::pack_certs::pack_certs;
use crate::bundle::pack_libraries::pack_libraries;
use crate::bundle::pack_seed::pack_seed;
use crate::manifest::manifest_builder::{build_manifest, Manifest};

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum AssembleResult {
    DryRun,
    Assembled(Manifest),
}

/// Assembles the full runtime asset bundle (or validates inputs when `dry_run` is `true`).
pub fn assemble_runtime(
    core_bin_path: &Path,
    module_root: &Path,
    out_dir: &Path,
    dry_run: bool,
) -> io::Result<AssembleResult> {
    let glibc_dir = module_root.join("glibc");
    let loader_path = glibc_dir.join("ld-linux-aarch64.so.1");
    let shims_dir = module_root.join("shims");
    let certs_dir = module_root.join("certs");
    let seed_dir = module_root.join("seed");

    println!("[*] Assembling runtime assets -> {}", out_dir.display());
    if dry_run {
        println!("[*] (Dry-run mode: verifying inputs only)");
        if !core_bin_path.is_file() {
            return Err(io::Error::new(
                io::ErrorKind::NotFound,
                format!("Missing core binary: {}", core_bin_path.display()),
            ));
        }
        if !loader_path.is_file() {
            return Err(io::Error::new(
                io::ErrorKind::NotFound,
                format!("Missing loader: {}", loader_path.display()),
            ));
        }
        if !shims_dir.is_dir() {
            return Err(io::Error::new(
                io::ErrorKind::NotFound,
                format!("Missing shims: {}", shims_dir.display()),
            ));
        }
        if !certs_dir.is_dir() {
            return Err(io::Error::new(
                io::ErrorKind::NotFound,
                format!("Missing certs: {}", certs_dir.display()),
            ));
        }
        if !seed_dir.is_dir() {
            return Err(io::Error::new(
                io::ErrorKind::NotFound,
                format!("Missing seed: {}", seed_dir.display()),
            ));
        }
        println!("[OK] Dry-run passed. All inputs verified.");
        return Ok(AssembleResult::DryRun);
    }

    // 1. Create directory layout
    let dirs = create_layout(out_dir)?;

    // 2. Pack binaries and shims
    let bins = pack_binaries(core_bin_path, &loader_path, &shims_dir, &dirs.bin)?;
    println!("  + Packed {} binaries and shims", bins.len());

    // 3. Pack libraries and network configs
    let libs = pack_libraries(&glibc_dir, &dirs.lib)?;
    println!("  + Packed {} libraries and configs", libs.len());

    // 4. Pack certificates
    let certs = pack_certs(&certs_dir, &dirs.certs)?;
    println!("  + Packed {} cert files", certs.len());

    // 5. Pack seed
    let seeds = pack_seed(&seed_dir, &dirs.seed)?;
    println!("  + Packed {} seed files", seeds.len());

    // 6. Generate manifest.json
    let manifest_path = out_dir.join("manifest.json");
    let manifest = build_manifest(out_dir, Some(&manifest_path))?;
    println!(
        "[OK] Assembled successfully. Manifest files: {}",
        manifest.files.len()
    );

    Ok(AssembleResult::Assembled(manifest))
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::manifest::manifest_verifier::verify_manifest;
    use std::fs;
    use std::path::PathBuf;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    fn setup_synthetic_module_root(tag: &str) -> (PathBuf, PathBuf, PathBuf) {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let base = std::env::temp_dir().join(format!(
            "agy_core_kit_bundle_{}_{}_{}",
            std::process::id(),
            id,
            tag
        ));
        let _ = fs::remove_dir_all(&base);

        let mod_root = base.join("core");
        fs::create_dir_all(mod_root.join("glibc").join("etc")).unwrap();
        fs::create_dir_all(mod_root.join("shims").join("system")).unwrap();
        fs::create_dir_all(mod_root.join("shims").join("browser")).unwrap();
        fs::create_dir_all(mod_root.join("shims").join("privilege")).unwrap();
        fs::create_dir_all(mod_root.join("certs")).unwrap();
        fs::create_dir_all(mod_root.join("seed")).unwrap();

        let core_bin = base.join("staged_language_server");
        fs::write(&core_bin, b"\x7fELF_FAKE_CORE_BINARY").unwrap();

        fs::write(mod_root.join("glibc").join("ld-linux-aarch64.so.1"), b"LOADER").unwrap();
        fs::write(mod_root.join("glibc").join("libc.so.6"), b"LIBC").unwrap();
        fs::write(mod_root.join("glibc").join("liblse_compat.so"), b"LSE").unwrap();
        fs::write(mod_root.join("glibc").join("README.txt"), b"ignored_non_so").unwrap();
        fs::write(mod_root.join("glibc").join("etc").join("hosts"), b"127.0.0.1 localhost\n")
            .unwrap();
        fs::write(
            mod_root.join("glibc").join("etc").join("resolv.conf"),
            b"nameserver 8.8.8.8\n",
        )
        .unwrap();
        fs::write(
            mod_root.join("glibc").join("etc").join("nsswitch.conf"),
            b"hosts: files dns\n",
        )
        .unwrap();

        fs::write(
            mod_root.join("shims").join("system").join("xdg_open.sh"),
            b"#!/system/bin/sh\necho open\n",
        )
        .unwrap();
        fs::write(
            mod_root.join("shims").join("system").join("open_helper.sh"),
            b"#!/system/bin/sh\nexec \"$(dirname \"$0\")/xdg-open\" \"$@\"\n",
        )
        .unwrap();
        fs::write(
            mod_root.join("shims").join("browser").join("chrome.sh"),
            b"#!/system/bin/sh\nexec \"$(dirname \"$0\")/xdg-open\" \"$@\"\n",
        )
        .unwrap();
        fs::write(
            mod_root.join("shims").join("privilege").join("rish.sh"),
            b"#!/system/bin/sh\necho rish\n",
        )
        .unwrap();
        fs::write(
            mod_root.join("shims").join("privilege").join("rish_shizuku.dex"),
            b"dex\n035\0",
        )
        .unwrap();

        fs::write(mod_root.join("certs").join("ca-certificates.crt"), b"CA_CERT").unwrap();
        fs::write(mod_root.join("seed").join("AGENTS.md"), b"# AGENTS\n").unwrap();

        let out_dir = base.join("rt_out");
        (base, mod_root, out_dir)
    }

    #[test]
    fn dry_run_validates_inputs_without_creating_output_dir() {
        let (base, mod_root, out_dir) = setup_synthetic_module_root("dry");
        let core_bin = base.join("staged_language_server");

        let res = assemble_runtime(&core_bin, &mod_root, &out_dir, true).unwrap();
        assert_eq!(res, AssembleResult::DryRun);
        assert!(!out_dir.exists());

        // Missing core bin must fail dry-run
        assert!(assemble_runtime(&base.join("missing"), &mod_root, &out_dir, true).is_err());

        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn full_assembly_creates_complete_layout_and_verifiable_manifest() {
        let (base, mod_root, out_dir) = setup_synthetic_module_root("full");
        let core_bin = base.join("staged_language_server");

        let manifest = match assemble_runtime(&core_bin, &mod_root, &out_dir, false).unwrap() {
            AssembleResult::Assembled(m) => m,
            AssembleResult::DryRun => panic!("expected full assembly"),
        };

        // Key expected layout artifacts
        assert!(out_dir.join("bin").join("liblanguage_server.so").is_file());
        assert!(out_dir.join("bin").join("libloader.so").is_file());
        assert!(out_dir.join("bin").join("ld-linux-aarch64.so.1").is_file());
        assert!(out_dir.join("bin").join("xdg-open").is_file());
        assert!(out_dir.join("bin").join("chrome").is_file());
        assert!(out_dir.join("bin").join("chromium").is_file());
        assert!(out_dir.join("bin").join("gnome-open").is_file());
        assert!(out_dir.join("bin").join("google-chrome").is_file());
        assert!(out_dir.join("bin").join("open").is_file());
        assert!(out_dir.join("bin").join("sensible-browser").is_file());
        assert!(out_dir.join("bin").join("x-www-browser").is_file());
        assert!(out_dir.join("bin").join("open_helper").is_file());
        assert!(out_dir.join("bin").join("rish").is_file());
        assert!(out_dir.join("bin").join("rish_shizuku.dex").is_file());
        assert!(out_dir.join("lib").join("libc.so.6").is_file());
        assert!(out_dir.join("lib").join("liblse_compat.so").is_file());
        assert!(!out_dir.join("lib").join("README.txt").exists());
        assert!(out_dir.join("etc").join("hosts").is_file());
        assert!(out_dir.join("etc").join("resolv.conf").is_file());
        assert!(out_dir.join("etc").join("nsswitch.conf").is_file());
        assert!(out_dir.join("certs").join("ca-certificates.crt").is_file());
        assert!(out_dir.join("seed").join("AGENTS.md").is_file());
        assert!(out_dir.join("manifest.json").is_file());

        // 14 in bin + 3 in lib + 3 in etc + 1 in certs + 1 in seed = 22 tracked files
        assert_eq!(manifest.files.len(), 22);
        assert!(verify_manifest(&out_dir.join("manifest.json"), &out_dir).unwrap());

        let _ = fs::remove_dir_all(&base);
    }
}
