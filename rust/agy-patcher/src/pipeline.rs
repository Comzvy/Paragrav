//! Orchestrator running all 12 core binary patch modules with a shared `ElfContext` cache.
//!
//! 1:1 port of `modules/patches/pipeline.py`.

use std::collections::BTreeMap;
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};

use agy_common::json::Json;
use agy_common::sha256::sha256_bytes;

static ATOMIC_TMP_SEQ: AtomicU64 = AtomicU64::new(0);

use crate::engine::reporter::{self, PipelineMode};
use crate::engine::{ElfContext, PatchOptions, PatchOutcome};
use crate::groups::failfast::{checkpoint_cap, crash_suppressor};
use crate::groups::gates::{cli_gate, enterprise_auth};
use crate::groups::pty_shell::{nosandbox, plugin_cli, pty_shell};
use crate::groups::resolv::resolv_redirect;
use crate::groups::sigill::sigill_handler;
use crate::groups::syscalls::{faccessat, fchmodat, pidfd};

pub const ACTIVE_MODULE_NAMES: [&str; 12] = [
    "cli_gate",
    "enterprise_auth",
    "faccessat",
    "fchmodat",
    "pidfd",
    "sigill_handler",
    "resolv_redirect",
    "crash_suppressor",
    "pty_shell",
    "nosandbox",
    "plugin_cli",
    "checkpoint_cap",
];

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct PipelineConfig {
    pub target: PathBuf,
    pub verify: bool,
    pub dry_run: bool,
    pub allow_missing: bool,
    pub manifest: Option<PathBuf>,
    pub skip_gates: bool,
}

#[derive(Clone, Debug)]
pub struct PipelineRunResult {
    pub ok: bool,
    pub sha256_initial: String,
    pub sha256_final: String,
    pub group_results: Vec<Json>,
    pub report: Option<Json>,
}

fn env_is_one(key: &str) -> bool {
    std::env::var(key).map(|v| v == "1").unwrap_or(false)
}

fn format_size_with_commas(n: usize) -> String {
    let s = n.to_string();
    let bytes = s.as_bytes();
    let mut out = String::with_capacity(bytes.len() + bytes.len() / 3);
    for (i, &b) in bytes.iter().enumerate() {
        if i > 0 && (bytes.len() - i).is_multiple_of(3) {
            out.push(',');
        }
        out.push(b as char);
    }
    out
}

/// Execute all 12 patch modules against an in-memory buffer with a single shared `ElfContext`.
pub fn run_pipeline_on_bytes(
    data: &mut [u8],
    target_label: &str,
    mode: PipelineMode,
) -> PipelineRunResult {
    let sha_init = sha256_bytes(data);
    let patch_opts = PatchOptions {
        verify: mode.verify,
        dry_run: mode.dry_run,
        allow_missing: mode.allow_missing,
    };

    println!(
        "[*] Core target: {} ({} bytes)",
        target_label,
        format_size_with_commas(data.len())
    );
    println!("[*] Initial SHA-256: {}", sha_init);
    if mode.skip_gates {
        println!(
            "[*] Gate bypass disabled (--no-bypass/--skip-gates): skipping cli_gate & enterprise_auth"
        );
    }

    let mut group_results: Vec<Json> = Vec::with_capacity(ACTIVE_MODULE_NAMES.len());
    let mut elf_ctx: Option<ElfContext> = None;
    let mut overall_ok = true;

    for &mod_name in &ACTIVE_MODULE_NAMES {
        if mode.skip_gates && (mod_name == "cli_gate" || mod_name == "enterprise_auth") {
            println!("  [SKIP] {:<20}: bypass disabled", mod_name);
            let mut skip_info = BTreeMap::new();
            skip_info.insert("name".to_string(), Json::Str(mod_name.to_string()));
            skip_info.insert(
                "status".to_string(),
                Json::Str("skipped_no_bypass".to_string()),
            );
            group_results.push(Json::Obj(skip_info));
            continue;
        }

        let outcome: PatchOutcome = match mod_name {
            "cli_gate" => cli_gate::apply(data, patch_opts),
            "enterprise_auth" => enterprise_auth::apply(data, patch_opts),
            "faccessat" => {
                let ctx = elf_ctx.get_or_insert_with(|| ElfContext::scan(data));
                faccessat::apply_with_context(data, ctx, patch_opts)
            }
            "fchmodat" => {
                let ctx = elf_ctx.get_or_insert_with(|| ElfContext::scan(data));
                fchmodat::apply_with_context(data, ctx, patch_opts)
            }
            "pidfd" => {
                let ctx = elf_ctx.get_or_insert_with(|| ElfContext::scan(data));
                pidfd::apply_with_context(data, ctx, patch_opts)
            }
            "sigill_handler" => sigill_handler::apply(data, patch_opts),
            "resolv_redirect" => resolv_redirect::apply(data, patch_opts),
            "crash_suppressor" => crash_suppressor::apply(data, patch_opts),
            "pty_shell" => pty_shell::apply(data, patch_opts),
            "nosandbox" => nosandbox::apply(data, patch_opts),
            "plugin_cli" => {
                let ctx = elf_ctx.get_or_insert_with(|| ElfContext::scan(data));
                plugin_cli::apply_with_context(data, ctx, patch_opts)
            }
            "checkpoint_cap" => checkpoint_cap::apply(data, patch_opts),
            _ => unreachable!("unknown module {}", mod_name),
        };

        let status = outcome.status().to_string();
        let tag = if outcome.ok { "OK" } else { "FAIL" };
        println!("  [{}] {:<20}: {}", tag, mod_name, status);
        group_results.push(outcome.info);

        if !outcome.ok {
            overall_ok = false;
            break;
        }
    }

    if !overall_ok {
        return PipelineRunResult {
            ok: false,
            sha256_initial: sha_init.clone(),
            sha256_final: sha_init,
            group_results,
            report: None,
        };
    }

    let sha_final = if mode.verify {
        sha_init.clone()
    } else {
        sha256_bytes(data)
    };

    let report = if mode.verify {
        None
    } else {
        Some(reporter::build_report(
            target_label,
            &sha_init,
            &sha_final,
            data.len(),
            group_results.clone(),
            mode,
            true,
        ))
    };

    PipelineRunResult {
        ok: true,
        sha256_initial: sha_init,
        sha256_final: sha_final,
        group_results,
        report,
    }
}

/// Run the full patch/verify pipeline against a target binary on disk.
pub fn run_pipeline(config: &PipelineConfig) -> bool {
    let skip_gates = config.skip_gates || env_is_one("NO_BYPASS") || env_is_one("SKIP_GATES");

    if !config.target.is_file() {
        eprintln!(
            "[FATAL] Target binary not found: {}",
            config.target.display()
        );
        return false;
    }

    let mut data = match fs::read(&config.target) {
        Ok(bytes) => bytes,
        Err(err) => {
            eprintln!(
                "[FATAL] Failed to read {}: {}",
                config.target.display(),
                err
            );
            return false;
        }
    };

    let mode = PipelineMode {
        verify: config.verify,
        dry_run: config.dry_run,
        allow_missing: config.allow_missing,
        skip_gates,
    };

    let target_str = config.target.to_string_lossy().into_owned();
    let res = run_pipeline_on_bytes(&mut data, &target_str, mode);

    if !res.ok {
        eprintln!("[FATAL] One or more patch modules failed! Aborting without write.");
        return false;
    }

    if mode.verify {
        println!(
            "\n[OK] Verification PASSED: Core binary contains all required patch signatures."
        );
        return true;
    }

    println!("[*] Final SHA-256:   {}", res.sha256_final);

    if !mode.dry_run {
        if res.sha256_initial != res.sha256_final {
            if let Err(err) = write_atomic(&config.target, &data, Some(&config.target)) {
                eprintln!(
                    "[FATAL] Failed to commit patches to {}: {}",
                    config.target.display(),
                    err
                );
                return false;
            }
            println!("[OK] Patches committed to: {}", config.target.display());
        } else {
            println!("[OK] Binary was already patched. No bytes changed.");
        }
    }

    if let (Some(ref manifest_path), Some(ref rep)) = (&config.manifest, &res.report) {
        if let Err(err) = write_manifest(manifest_path, rep) {
            eprintln!(
                "[FATAL] Failed to write manifest {}: {}",
                manifest_path.display(),
                err
            );
            return false;
        }
        println!("[*] Report saved to: {}", manifest_path.display());
    }

    true
}

#[cfg_attr(not(unix), allow(unused_variables))]
fn write_atomic(
    path: &Path,
    bytes: &[u8],
    preserve_mode_from: Option<&Path>,
) -> std::io::Result<()> {
    let pid = std::process::id();
    let mut created: Option<(PathBuf, fs::File)> = None;
    for _ in 0..64 {
        let seq = ATOMIC_TMP_SEQ.fetch_add(1, Ordering::Relaxed);
        let tmp_path = path.with_file_name(format!(".agy_patch.{}.{}.tmp", pid, seq));
        match OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(&tmp_path)
        {
            Ok(f) => {
                created = Some((tmp_path, f));
                break;
            }
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(e) => return Err(e),
        }
    }
    let Some((tmp_path, mut out)) = created else {
        return Err(std::io::Error::new(
            std::io::ErrorKind::AlreadyExists,
            "Failed to allocate unique atomic temp file",
        ));
    };

    let res = (|| -> std::io::Result<()> {
        out.write_all(bytes)?;
        #[cfg(unix)]
        if let Some(src) = preserve_mode_from {
            if let Ok(meta) = fs::metadata(src) {
                out.set_permissions(meta.permissions())?;
            }
        }
        out.sync_all()?;
        Ok(())
    })();
    drop(out);

    if let Err(e) = res {
        let _ = fs::remove_file(&tmp_path);
        return Err(e);
    }
    if let Err(e) = fs::rename(&tmp_path, path) {
        let _ = fs::remove_file(&tmp_path);
        return Err(e);
    }
    Ok(())
}

fn write_manifest(path: &Path, report: &Json) -> std::io::Result<()> {
    if let Some(parent) = path.parent().filter(|p| !p.as_os_str().is_empty()) {
        fs::create_dir_all(parent)?;
    }
    let mut serialized = report.to_pretty_string();
    serialized.push('\n');
    write_atomic(path, serialized.as_bytes(), None)
}
