//! Command-line parser and executor matching the locked `agy-core-kit` CLI contract.

use std::fs;
use std::path::{Path, PathBuf};

use crate::bundle::assemble::assemble_runtime;
use crate::manifest::manifest_builder::build_manifest;
use crate::manifest::manifest_verifier::verify_manifest;
use crate::unpack::archive_detector::{detect_type, TYPE_ELF, TYPE_TAR_GZ};
use crate::unpack::extractor::{extract_core, DEFAULT_BINARY_NAME};
use crate::unpack::permissions::{make_executable, make_readable};
use crate::validate::checksum_checker::{calculate_sha256, verify_checksum};
use crate::validate::verify_pipeline::{run_pipeline, validate_binary_with_spec};

pub const PKG_VERSION: &str = env!("CARGO_PKG_VERSION");

const MAIN_HELP: &str = "\
agy-core-kit - Paragrav ARM64 Core archive, ELF validator, bundle assembler & manifest CLI

USAGE:
  agy-core-kit <SUBCOMMAND> [OPTIONS]

SUBCOMMANDS:
  detect <file>
      Detect artifact format: tar_gz | elf | unknown | not_found (exit 0 for tar_gz/elf, 1 else)

  unpack | extract <src> <dest> [binary_name=language_server]
      Extract target binary from a .tar.gz archive or copy a raw ELF binary

  chmod [--exec|--read] <path>
      Set POSIX executable (| 0o555) or readable (| 0o444) permissions (default: --exec)

  validate | validate-elf <binary> [--checksums <checksums.json>] [--archive <tar.gz>]
      Validate ELF64 LE + AArch64 + ET_EXEC|ET_DYN, plus optional checksums/size verification

  checksum <file> [expected_sha256]
      Print 1 MiB streaming SHA-256 (1 arg) or verify against expected digest (2 args)

  assemble --core-bin <bin> [--module-root <dir>] --out-dir <dir> [--dry-run]
      Assemble full runtime asset bundle and manifest.json (or dry-run input validation)

  manifest-build <runtime_dir> [out_manifest]
      Generate schema-1 manifest.json (defaults to <runtime_dir>/manifest.json)

  verify | manifest-verify <manifest_json> <target_dir>
      Verify every file in target_dir against manifest.json SHA-256 digests

  verify-pipeline [--core-dir <dir>]
      Run full 5-step Core module verification pipeline

OPTIONS:
  -h, --help, help    Print this help message
  -V, --version       Print version information";

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum ChmodMode {
    Exec,
    Read,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Command {
    Detect {
        file: PathBuf,
    },
    Unpack {
        src: PathBuf,
        dest: PathBuf,
        binary_name: String,
    },
    Chmod {
        mode: ChmodMode,
        path: PathBuf,
    },
    Validate {
        binary: PathBuf,
        checksums: Option<PathBuf>,
        archive: Option<PathBuf>,
    },
    Checksum {
        file: PathBuf,
        expected: Option<String>,
    },
    Assemble {
        core_bin: PathBuf,
        module_root: Option<PathBuf>,
        out_dir: PathBuf,
        dry_run: bool,
    },
    ManifestBuild {
        runtime_dir: PathBuf,
        out_manifest: Option<PathBuf>,
    },
    ManifestVerify {
        manifest_json: PathBuf,
        target_dir: PathBuf,
    },
    VerifyPipeline {
        core_dir: Option<PathBuf>,
    },
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum CliParseOutcome {
    Command(Command),
    Help(&'static str),
    Version,
    UsageError(String),
}

fn default_core_dir() -> PathBuf {
    let candidate = Path::new("modules").join("core");
    if candidate.is_dir() {
        candidate
    } else {
        PathBuf::from(".")
    }
}

fn split_flag_value<'a>(arg: &'a str, flag: &str) -> Option<&'a str> {
    arg.strip_prefix(flag)?.strip_prefix('=')
}

/// Parses CLI arguments (excluding `argv[0]`) into a structured [`CliParseOutcome`].
pub fn parse_args<I, S>(args_iter: I) -> CliParseOutcome
where
    I: IntoIterator<Item = S>,
    S: AsRef<str>,
{
    let args: Vec<String> = args_iter.into_iter().map(|s| s.as_ref().to_string()).collect();
    if args.is_empty() {
        return CliParseOutcome::UsageError(
            "Missing subcommand. Run 'agy-core-kit --help' for usage.".to_string(),
        );
    }

    let sub = args[0].as_str();
    let rest = &args[1..];

    match sub {
        "-h" | "--help" | "help" => CliParseOutcome::Help(MAIN_HELP),
        "-V" | "--version" => CliParseOutcome::Version,
        "detect" => parse_detect(rest),
        "unpack" | "extract" => parse_unpack(rest),
        "chmod" => parse_chmod(rest),
        "validate" | "validate-elf" => parse_validate(rest),
        "checksum" => parse_checksum(rest),
        "assemble" => parse_assemble(rest),
        "manifest-build" => parse_manifest_build(rest),
        "verify" | "manifest-verify" => parse_manifest_verify(rest),
        "verify-pipeline" => parse_verify_pipeline(rest),
        other => CliParseOutcome::UsageError(format!(
            "Unknown subcommand '{}'. Run 'agy-core-kit --help' for usage.",
            other
        )),
    }
}

fn has_help_flag(rest: &[String]) -> bool {
    for a in rest {
        if a == "--" {
            break;
        }
        if a == "-h" || a == "--help" {
            return true;
        }
    }
    false
}

fn parse_positional_only(
    rest: &[String],
    min: usize,
    max: usize,
    usage: &str,
) -> Result<Vec<String>, CliParseOutcome> {
    if has_help_flag(rest) {
        return Err(CliParseOutcome::Help(MAIN_HELP));
    }
    let mut pos = Vec::new();
    let mut after_ddash = false;
    for a in rest {
        if !after_ddash && a == "--" {
            after_ddash = true;
            continue;
        }
        if !after_ddash && a.starts_with('-') {
            return Err(CliParseOutcome::UsageError(format!(
                "Unexpected option '{}'. Usage: {}",
                a, usage
            )));
        }
        pos.push(a.clone());
    }
    if pos.len() < min || pos.len() > max {
        return Err(CliParseOutcome::UsageError(format!("Usage: {}", usage)));
    }
    Ok(pos)
}

fn parse_detect(rest: &[String]) -> CliParseOutcome {
    match parse_positional_only(rest, 1, 1, "agy-core-kit detect <file>") {
        Ok(pos) => CliParseOutcome::Command(Command::Detect {
            file: PathBuf::from(&pos[0]),
        }),
        Err(outcome) => outcome,
    }
}

fn parse_unpack(rest: &[String]) -> CliParseOutcome {
    match parse_positional_only(
        rest,
        2,
        3,
        "agy-core-kit unpack <src> <dest> [binary_name=language_server]",
    ) {
        Ok(pos) => CliParseOutcome::Command(Command::Unpack {
            src: PathBuf::from(&pos[0]),
            dest: PathBuf::from(&pos[1]),
            binary_name: pos
                .get(2)
                .cloned()
                .unwrap_or_else(|| DEFAULT_BINARY_NAME.to_string()),
        }),
        Err(outcome) => outcome,
    }
}

fn parse_chmod(rest: &[String]) -> CliParseOutcome {
    if has_help_flag(rest) {
        return CliParseOutcome::Help(MAIN_HELP);
    }
    let usage = "agy-core-kit chmod [--exec|--read] <path>";
    let mut mode: Option<ChmodMode> = None;
    let mut target: Option<PathBuf> = None;
    let mut after_ddash = false;

    for a in rest {
        if !after_ddash && a == "--" {
            after_ddash = true;
            continue;
        }
        if !after_ddash {
            if a == "--exec" {
                if mode == Some(ChmodMode::Read) {
                    return CliParseOutcome::UsageError(format!(
                        "Conflicting flags --exec and --read. Usage: {}",
                        usage
                    ));
                }
                mode = Some(ChmodMode::Exec);
                continue;
            }
            if a == "--read" {
                if mode == Some(ChmodMode::Exec) {
                    return CliParseOutcome::UsageError(format!(
                        "Conflicting flags --exec and --read. Usage: {}",
                        usage
                    ));
                }
                mode = Some(ChmodMode::Read);
                continue;
            }
            if a.starts_with('-') {
                return CliParseOutcome::UsageError(format!(
                    "Unknown option '{}'. Usage: {}",
                    a, usage
                ));
            }
        }
        if target.is_some() {
            return CliParseOutcome::UsageError(format!(
                "Unexpected extra argument '{}'. Usage: {}",
                a, usage
            ));
        }
        target = Some(PathBuf::from(a));
    }

    match target {
        Some(path) => CliParseOutcome::Command(Command::Chmod {
            mode: mode.unwrap_or(ChmodMode::Exec),
            path,
        }),
        None => CliParseOutcome::UsageError(format!("Missing <path>. Usage: {}", usage)),
    }
}

fn parse_validate(rest: &[String]) -> CliParseOutcome {
    if has_help_flag(rest) {
        return CliParseOutcome::Help(MAIN_HELP);
    }
    let usage = "agy-core-kit validate <binary> [--checksums <checksums.json>] [--archive <tar.gz>]";
    let mut binary: Option<PathBuf> = None;
    let mut checksums: Option<PathBuf> = None;
    let mut archive: Option<PathBuf> = None;

    let mut i = 0usize;
    let mut after_ddash = false;
    while i < rest.len() {
        let a = &rest[i];
        if !after_ddash && a == "--" {
            after_ddash = true;
            i += 1;
            continue;
        }
        if !after_ddash {
            if a == "--checksums" {
                i += 1;
                if i >= rest.len() {
                    return CliParseOutcome::UsageError(format!(
                        "Missing value for --checksums. Usage: {}",
                        usage
                    ));
                }
                checksums = Some(PathBuf::from(&rest[i]));
                i += 1;
                continue;
            }
            if let Some(val) = split_flag_value(a, "--checksums") {
                if val.is_empty() {
                    return CliParseOutcome::UsageError(format!(
                        "Empty value for --checksums. Usage: {}",
                        usage
                    ));
                }
                checksums = Some(PathBuf::from(val));
                i += 1;
                continue;
            }
            if a == "--archive" {
                i += 1;
                if i >= rest.len() {
                    return CliParseOutcome::UsageError(format!(
                        "Missing value for --archive. Usage: {}",
                        usage
                    ));
                }
                archive = Some(PathBuf::from(&rest[i]));
                i += 1;
                continue;
            }
            if let Some(val) = split_flag_value(a, "--archive") {
                if val.is_empty() {
                    return CliParseOutcome::UsageError(format!(
                        "Empty value for --archive. Usage: {}",
                        usage
                    ));
                }
                archive = Some(PathBuf::from(val));
                i += 1;
                continue;
            }
            if a.starts_with('-') {
                return CliParseOutcome::UsageError(format!(
                    "Unknown option '{}'. Usage: {}",
                    a, usage
                ));
            }
        }
        if binary.is_some() {
            return CliParseOutcome::UsageError(format!(
                "Unexpected extra argument '{}'. Usage: {}",
                a, usage
            ));
        }
        binary = Some(PathBuf::from(a));
        i += 1;
    }

    match binary {
        Some(bin) => CliParseOutcome::Command(Command::Validate {
            binary: bin,
            checksums,
            archive,
        }),
        None => CliParseOutcome::UsageError(format!("Missing <binary>. Usage: {}", usage)),
    }
}

fn parse_checksum(rest: &[String]) -> CliParseOutcome {
    match parse_positional_only(
        rest,
        1,
        2,
        "agy-core-kit checksum <file> [expected_sha256]",
    ) {
        Ok(pos) => CliParseOutcome::Command(Command::Checksum {
            file: PathBuf::from(&pos[0]),
            expected: pos.get(1).cloned(),
        }),
        Err(outcome) => outcome,
    }
}

fn parse_assemble(rest: &[String]) -> CliParseOutcome {
    if has_help_flag(rest) {
        return CliParseOutcome::Help(MAIN_HELP);
    }
    let usage =
        "agy-core-kit assemble --core-bin <bin> [--module-root <dir>] --out-dir <dir> [--dry-run]";
    let mut core_bin: Option<PathBuf> = None;
    let mut module_root: Option<PathBuf> = None;
    let mut out_dir: Option<PathBuf> = None;
    let mut dry_run = false;

    let mut i = 0usize;
    while i < rest.len() {
        let a = &rest[i];
        if a == "--dry-run" {
            dry_run = true;
            i += 1;
        } else if a == "--core-bin" {
            i += 1;
            if i >= rest.len() {
                return CliParseOutcome::UsageError(format!(
                    "Missing value for --core-bin. Usage: {}",
                    usage
                ));
            }
            core_bin = Some(PathBuf::from(&rest[i]));
            i += 1;
        } else if let Some(val) = split_flag_value(a, "--core-bin") {
            if val.is_empty() {
                return CliParseOutcome::UsageError(format!(
                    "Empty value for --core-bin. Usage: {}",
                    usage
                ));
            }
            core_bin = Some(PathBuf::from(val));
            i += 1;
        } else if a == "--module-root" {
            i += 1;
            if i >= rest.len() {
                return CliParseOutcome::UsageError(format!(
                    "Missing value for --module-root. Usage: {}",
                    usage
                ));
            }
            module_root = Some(PathBuf::from(&rest[i]));
            i += 1;
        } else if let Some(val) = split_flag_value(a, "--module-root") {
            if val.is_empty() {
                return CliParseOutcome::UsageError(format!(
                    "Empty value for --module-root. Usage: {}",
                    usage
                ));
            }
            module_root = Some(PathBuf::from(val));
            i += 1;
        } else if a == "--out-dir" {
            i += 1;
            if i >= rest.len() {
                return CliParseOutcome::UsageError(format!(
                    "Missing value for --out-dir. Usage: {}",
                    usage
                ));
            }
            out_dir = Some(PathBuf::from(&rest[i]));
            i += 1;
        } else if let Some(val) = split_flag_value(a, "--out-dir") {
            if val.is_empty() {
                return CliParseOutcome::UsageError(format!(
                    "Empty value for --out-dir. Usage: {}",
                    usage
                ));
            }
            out_dir = Some(PathBuf::from(val));
            i += 1;
        } else {
            return CliParseOutcome::UsageError(format!(
                "Unexpected argument '{}'. Usage: {}",
                a, usage
            ));
        }
    }

    let core_bin = match core_bin {
        Some(p) => p,
        None => {
            return CliParseOutcome::UsageError(format!("Missing --core-bin. Usage: {}", usage))
        }
    };
    let out_dir = match out_dir {
        Some(p) => p,
        None => return CliParseOutcome::UsageError(format!("Missing --out-dir. Usage: {}", usage)),
    };

    CliParseOutcome::Command(Command::Assemble {
        core_bin,
        module_root,
        out_dir,
        dry_run,
    })
}

fn parse_manifest_build(rest: &[String]) -> CliParseOutcome {
    match parse_positional_only(
        rest,
        1,
        2,
        "agy-core-kit manifest-build <runtime_dir> [out_manifest]",
    ) {
        Ok(pos) => CliParseOutcome::Command(Command::ManifestBuild {
            runtime_dir: PathBuf::from(&pos[0]),
            out_manifest: pos.get(1).map(|s| PathBuf::from(s.as_str())),
        }),
        Err(outcome) => outcome,
    }
}

fn parse_manifest_verify(rest: &[String]) -> CliParseOutcome {
    match parse_positional_only(
        rest,
        2,
        2,
        "agy-core-kit verify <manifest_json> <target_dir>",
    ) {
        Ok(pos) => CliParseOutcome::Command(Command::ManifestVerify {
            manifest_json: PathBuf::from(&pos[0]),
            target_dir: PathBuf::from(&pos[1]),
        }),
        Err(outcome) => outcome,
    }
}

fn parse_verify_pipeline(rest: &[String]) -> CliParseOutcome {
    if has_help_flag(rest) {
        return CliParseOutcome::Help(MAIN_HELP);
    }
    let usage = "agy-core-kit verify-pipeline [--core-dir <dir>]";
    let mut core_dir: Option<PathBuf> = None;

    let mut i = 0usize;
    while i < rest.len() {
        let a = &rest[i];
        if a == "--core-dir" {
            i += 1;
            if i >= rest.len() {
                return CliParseOutcome::UsageError(format!(
                    "Missing value for --core-dir. Usage: {}",
                    usage
                ));
            }
            core_dir = Some(PathBuf::from(&rest[i]));
            i += 1;
        } else if let Some(val) = split_flag_value(a, "--core-dir") {
            if val.is_empty() {
                return CliParseOutcome::UsageError(format!(
                    "Empty value for --core-dir. Usage: {}",
                    usage
                ));
            }
            core_dir = Some(PathBuf::from(val));
            i += 1;
        } else {
            return CliParseOutcome::UsageError(format!(
                "Unexpected argument '{}'. Usage: {}",
                a, usage
            ));
        }
    }

    CliParseOutcome::Command(Command::VerifyPipeline { core_dir })
}

/// Executes a parsed [`Command`] and returns the POSIX process exit code (`0` or `1`).
pub fn execute_command(cmd: Command) -> i32 {
    match cmd {
        Command::Detect { file } => {
            let kind = detect_type(&file);
            println!("{}", kind);
            if kind == TYPE_TAR_GZ || kind == TYPE_ELF {
                0
            } else {
                1
            }
        }
        Command::Unpack {
            src,
            dest,
            binary_name,
        } => match extract_core(&src, &dest, &binary_name) {
            Ok(true) => {
                let sz = fs::metadata(&dest).map(|m| m.len()).unwrap_or(0);
                println!(
                    "[OK] Extracted {} -> {} ({} bytes)",
                    binary_name,
                    dest.display(),
                    sz
                );
                0
            }
            Ok(false) => {
                eprintln!(
                    "[ERROR] Extraction failed: output file is empty ({})",
                    dest.display()
                );
                1
            }
            Err(e) => {
                eprintln!("[ERROR] Extraction failed: {}", e);
                1
            }
        },
        Command::Chmod { mode, path } => match mode {
            ChmodMode::Exec => match make_executable(&path) {
                Ok(()) => {
                    println!("[OK] Executable permissions set: {}", path.display());
                    0
                }
                Err(e) => {
                    eprintln!("[ERROR] Failed to set permissions: {}", e);
                    1
                }
            },
            ChmodMode::Read => match make_readable(&path) {
                Ok(()) => {
                    println!("[OK] Readable permissions set: {}", path.display());
                    0
                }
                Err(e) => {
                    eprintln!("[ERROR] Failed to set permissions: {}", e);
                    1
                }
            },
        },
        Command::Validate {
            binary,
            checksums,
            archive,
        } => match validate_binary_with_spec(&binary, checksums.as_deref(), archive.as_deref()) {
            Ok(elf_type) => {
                println!(
                    "[OK] Valid ELF64 Little-Endian AArch64 ({}): {}",
                    elf_type,
                    binary.display()
                );
                0
            }
            Err(e) => {
                eprintln!("[FAIL] {}", e);
                1
            }
        },
        Command::Checksum { file, expected } => match expected {
            None => match calculate_sha256(&file) {
                Ok(digest) => {
                    println!("{}", digest);
                    0
                }
                Err(e) => {
                    eprintln!("[FAIL] {}", e);
                    1
                }
            },
            Some(exp) => match verify_checksum(&file, &exp) {
                Ok(true) => {
                    println!("[OK] Checksum verified: {}", exp.trim().to_ascii_lowercase());
                    0
                }
                Ok(false) => {
                    eprintln!("[FAIL] Checksum mismatch");
                    1
                }
                Err(e) => {
                    eprintln!("[FAIL] {}", e);
                    1
                }
            },
        },
        Command::Assemble {
            core_bin,
            module_root,
            out_dir,
            dry_run,
        } => {
            let root = module_root.unwrap_or_else(default_core_dir);
            match assemble_runtime(&core_bin, &root, &out_dir, dry_run) {
                Ok(_) => 0,
                Err(e) => {
                    eprintln!("[FATAL] Assembly failed: {}", e);
                    1
                }
            }
        }
        Command::ManifestBuild {
            runtime_dir,
            out_manifest,
        } => {
            let out_path = out_manifest.unwrap_or_else(|| runtime_dir.join("manifest.json"));
            match build_manifest(&runtime_dir, Some(&out_path)) {
                Ok(manifest) => {
                    println!(
                        "[OK] Manifest generated: {} files hashed -> {}",
                        manifest.files.len(),
                        out_path.display()
                    );
                    0
                }
                Err(e) => {
                    eprintln!("[ERROR] Manifest generation failed: {}", e);
                    1
                }
            }
        }
        Command::ManifestVerify {
            manifest_json,
            target_dir,
        } => match verify_manifest(&manifest_json, &target_dir) {
            Ok(true) => {
                println!(
                    "[OK] All files in {} strictly match {}",
                    target_dir.display(),
                    manifest_json.display()
                );
                0
            }
            Ok(false) => 1,
            Err(e) => {
                eprintln!("[ERROR] Verification failed: {}", e);
                1
            }
        },
        Command::VerifyPipeline { core_dir } => {
            let dir = core_dir.unwrap_or_else(default_core_dir);
            match run_pipeline(&dir) {
                Ok(()) => 0,
                Err(e) => {
                    eprintln!("\n[FATAL] Pipeline failed: {}", e);
                    1
                }
            }
        }
    }
}

/// Runs the CLI against an arbitrary argument iterator (excluding `argv[0]`).
pub fn run<I, S>(args: I) -> i32
where
    I: IntoIterator<Item = S>,
    S: AsRef<str>,
{
    match parse_args(args) {
        CliParseOutcome::Help(text) => {
            println!("{}", text);
            0
        }
        CliParseOutcome::Version => {
            println!("agy-core-kit {}", PKG_VERSION);
            0
        }
        CliParseOutcome::UsageError(msg) => {
            eprintln!("[USAGE] {}", msg);
            2
        }
        CliParseOutcome::Command(cmd) => execute_command(cmd),
    }
}

/// Entrypoint invoked by `src/main.rs`.
pub fn main_entry() -> i32 {
    run(std::env::args().skip(1))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_global_help_version_and_bad_args() {
        assert!(matches!(parse_args(["-h"]), CliParseOutcome::Help(_)));
        assert!(matches!(parse_args(["--help"]), CliParseOutcome::Help(_)));
        assert!(matches!(parse_args(["help"]), CliParseOutcome::Help(_)));
        assert_eq!(parse_args(["-V"]), CliParseOutcome::Version);
        assert_eq!(parse_args(["--version"]), CliParseOutcome::Version);
        assert!(matches!(
            parse_args(Vec::<&str>::new()),
            CliParseOutcome::UsageError(_)
        ));
        assert!(matches!(
            parse_args(["nonexistent"]),
            CliParseOutcome::UsageError(_)
        ));
    }

    #[test]
    fn parses_all_subcommands_and_aliases() {
        assert_eq!(
            parse_args(["detect", "foo.tar.gz"]),
            CliParseOutcome::Command(Command::Detect {
                file: PathBuf::from("foo.tar.gz")
            })
        );

        // unpack + extract alias + default/custom binary_name
        assert_eq!(
            parse_args(["unpack", "in.tar.gz", "out/bin"]),
            CliParseOutcome::Command(Command::Unpack {
                src: PathBuf::from("in.tar.gz"),
                dest: PathBuf::from("out/bin"),
                binary_name: "language_server".to_string(),
            })
        );
        assert_eq!(
            parse_args(["extract", "in.tar.gz", "out/bin", "custom_srv"]),
            CliParseOutcome::Command(Command::Unpack {
                src: PathBuf::from("in.tar.gz"),
                dest: PathBuf::from("out/bin"),
                binary_name: "custom_srv".to_string(),
            })
        );

        // chmod default/exec/read/conflict
        assert_eq!(
            parse_args(["chmod", "bin/foo"]),
            CliParseOutcome::Command(Command::Chmod {
                mode: ChmodMode::Exec,
                path: PathBuf::from("bin/foo"),
            })
        );
        assert_eq!(
            parse_args(["chmod", "--read", "etc/hosts"]),
            CliParseOutcome::Command(Command::Chmod {
                mode: ChmodMode::Read,
                path: PathBuf::from("etc/hosts"),
            })
        );
        assert!(matches!(
            parse_args(["chmod", "--exec", "--read", "bin/foo"]),
            CliParseOutcome::UsageError(_)
        ));

        // validate + validate-elf alias + flags in both forms
        assert_eq!(
            parse_args([
                "validate",
                "ls_bin",
                "--checksums",
                "checksums.json",
                "--archive=ls.tar.gz",
            ]),
            CliParseOutcome::Command(Command::Validate {
                binary: PathBuf::from("ls_bin"),
                checksums: Some(PathBuf::from("checksums.json")),
                archive: Some(PathBuf::from("ls.tar.gz")),
            })
        );
        assert_eq!(
            parse_args(["validate-elf", "--checksums=cs.json", "ls_bin"]),
            CliParseOutcome::Command(Command::Validate {
                binary: PathBuf::from("ls_bin"),
                checksums: Some(PathBuf::from("cs.json")),
                archive: None,
            })
        );
        assert!(matches!(
            parse_args(["validate", "--checksums"]),
            CliParseOutcome::UsageError(_)
        ));

        // checksum 1-arg and 2-arg
        assert_eq!(
            parse_args(["checksum", "a.bin"]),
            CliParseOutcome::Command(Command::Checksum {
                file: PathBuf::from("a.bin"),
                expected: None,
            })
        );
        assert_eq!(
            parse_args(["checksum", "a.bin", "deadbeef"]),
            CliParseOutcome::Command(Command::Checksum {
                file: PathBuf::from("a.bin"),
                expected: Some("deadbeef".to_string()),
            })
        );

        // assemble required + optional flags
        assert_eq!(
            parse_args([
                "assemble",
                "--core-bin",
                "staged/ls",
                "--module-root=modules/core",
                "--out-dir",
                "build/rt",
                "--dry-run",
            ]),
            CliParseOutcome::Command(Command::Assemble {
                core_bin: PathBuf::from("staged/ls"),
                module_root: Some(PathBuf::from("modules/core")),
                out_dir: PathBuf::from("build/rt"),
                dry_run: true,
            })
        );
        assert!(matches!(
            parse_args(["assemble", "--core-bin", "staged/ls"]),
            CliParseOutcome::UsageError(_)
        ));

        // manifest-build
        assert_eq!(
            parse_args(["manifest-build", "rt_dir"]),
            CliParseOutcome::Command(Command::ManifestBuild {
                runtime_dir: PathBuf::from("rt_dir"),
                out_manifest: None,
            })
        );
        assert_eq!(
            parse_args(["manifest-build", "rt_dir", "out/manifest.json"]),
            CliParseOutcome::Command(Command::ManifestBuild {
                runtime_dir: PathBuf::from("rt_dir"),
                out_manifest: Some(PathBuf::from("out/manifest.json")),
            })
        );

        // verify + manifest-verify alias
        assert_eq!(
            parse_args(["verify", "rt/manifest.json", "rt"]),
            CliParseOutcome::Command(Command::ManifestVerify {
                manifest_json: PathBuf::from("rt/manifest.json"),
                target_dir: PathBuf::from("rt"),
            })
        );
        assert_eq!(
            parse_args(["manifest-verify", "rt/manifest.json", "rt"]),
            CliParseOutcome::Command(Command::ManifestVerify {
                manifest_json: PathBuf::from("rt/manifest.json"),
                target_dir: PathBuf::from("rt"),
            })
        );

        // verify-pipeline
        assert_eq!(
            parse_args(["verify-pipeline"]),
            CliParseOutcome::Command(Command::VerifyPipeline { core_dir: None })
        );
        assert_eq!(
            parse_args(["verify-pipeline", "--core-dir", "modules/core"]),
            CliParseOutcome::Command(Command::VerifyPipeline {
                core_dir: Some(PathBuf::from("modules/core")),
            })
        );
        assert!(matches!(
            parse_args(["verify-pipeline", "--unknown"]),
            CliParseOutcome::UsageError(_)
        ));
    }

    #[test]
    fn exit_codes_match_contract() {
        assert_eq!(run(["--help"]), 0);
        assert_eq!(run(["--version"]), 0);
        assert_eq!(run(Vec::<&str>::new()), 2);
        assert_eq!(run(["detect"]), 2);
        assert_eq!(run(["detect", "nonexistent_path_xyz_12345"]), 1);
    }

    #[test]
    fn executes_cli_subcommands_end_to_end() {
        use agy_common::sha256::sha256_bytes;
        use std::sync::atomic::{AtomicU64, Ordering};

        static CLI_SEQ: AtomicU64 = AtomicU64::new(0);
        let id = CLI_SEQ.fetch_add(1, Ordering::Relaxed);
        let tmp = std::env::temp_dir().join(format!(
            "agy_core_kit_cli_e2e_{}_{}",
            std::process::id(),
            id
        ));
        let _ = fs::remove_dir_all(&tmp);
        fs::create_dir_all(&tmp).unwrap();

        let mut elf = vec![0u8; 64];
        elf[0..4].copy_from_slice(b"\x7fELF");
        elf[4] = 2;
        elf[5] = 1;
        elf[16..18].copy_from_slice(&3u16.to_le_bytes());
        elf[18..20].copy_from_slice(&183u16.to_le_bytes());

        let elf_path = tmp.join("language_server");
        fs::write(&elf_path, &elf).unwrap();
        let elf_str = elf_path.to_str().unwrap();
        let sha = sha256_bytes(&elf);

        assert_eq!(run(["detect", elf_str]), 0);
        assert_eq!(run(["chmod", "--exec", elf_str]), 0);
        assert_eq!(run(["validate-elf", elf_str]), 0);
        assert_eq!(run(["checksum", elf_str]), 0);
        let bad_sha = "0".repeat(64);
        assert_eq!(run(["checksum", elf_str, sha.as_str()]), 0);
        assert_eq!(run(["checksum", elf_str, bad_sha.as_str()]), 1);

        let manifest_path = tmp.join("manifest.json");
        let tmp_str = tmp.to_str().unwrap();
        let man_str = manifest_path.to_str().unwrap();
        assert_eq!(run(["manifest-build", tmp_str, man_str]), 0);
        assert_eq!(run(["verify", man_str, tmp_str]), 0);

        let _ = fs::remove_dir_all(&tmp);
    }
}
