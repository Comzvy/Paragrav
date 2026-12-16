//! Command-line argument parser for `agy-patcher`.

use std::path::PathBuf;

use crate::pipeline::PipelineConfig;

pub const VERSION: &str = env!("CARGO_PKG_VERSION");

pub const USAGE: &str = "\
Paragrav modular core binary patcher.

Usage:
  agy-patcher <target> [OPTIONS]

Arguments:
  <target>                       Path to staged core binary

Options:
  --verify                       Verify presence of patches without modifying
  --dry-run                      Compute patches without writing
  --allow-missing                Tolerate missing signatures
  --manifest <path>              Optional path to output manifest JSON report
  --skip-gates, --no-bypass, --no-gates
                                 Disable region and auth gates bypass
  -h, --help                     Show this help message and exit
  -V, --version                  Show version information and exit";

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum CliAction {
    Run(PipelineConfig),
    Help,
    Version,
}

/// Parse CLI arguments (excluding `argv[0]`).
pub fn parse_args<I, S>(args: I) -> Result<CliAction, String>
where
    I: IntoIterator<Item = S>,
    S: AsRef<str>,
{
    let mut iter = args.into_iter();
    let mut target: Option<PathBuf> = None;
    let mut verify = false;
    let mut dry_run = false;
    let mut allow_missing = false;
    let mut manifest: Option<PathBuf> = None;
    let mut skip_gates = false;
    let mut end_of_opts = false;

    while let Some(raw_arg) = iter.next() {
        let arg = raw_arg.as_ref();
        if !end_of_opts {
            match arg {
                "-h" | "--help" => return Ok(CliAction::Help),
                "-V" | "--version" => return Ok(CliAction::Version),
                "--verify" => {
                    verify = true;
                    continue;
                }
                "--dry-run" => {
                    dry_run = true;
                    continue;
                }
                "--allow-missing" => {
                    allow_missing = true;
                    continue;
                }
                "--skip-gates" | "--no-bypass" | "--no-gates" => {
                    skip_gates = true;
                    continue;
                }
                "--manifest" => {
                    let val = iter
                        .next()
                        .ok_or_else(|| "Option --manifest requires a path argument".to_string())?;
                    let s = val.as_ref();
                    if s.is_empty() {
                        return Err("Option --manifest requires a non-empty path".to_string());
                    }
                    manifest = Some(PathBuf::from(s));
                    continue;
                }
                "--" => {
                    end_of_opts = true;
                    continue;
                }
                _ if arg.starts_with("--manifest=") => {
                    let val = &arg["--manifest=".len()..];
                    if val.is_empty() {
                        return Err("Option --manifest requires a non-empty path".to_string());
                    }
                    manifest = Some(PathBuf::from(val));
                    continue;
                }
                _ if arg.starts_with('-') => {
                    return Err(format!("Unknown argument: {}", arg));
                }
                _ => {}
            }
        }

        if target.is_some() {
            return Err(format!("Unexpected positional argument: {}", arg));
        }
        target = Some(PathBuf::from(arg));
    }

    let target = target.ok_or_else(|| "Missing required argument: <target>".to_string())?;

    Ok(CliAction::Run(PipelineConfig {
        target,
        verify,
        dry_run,
        allow_missing,
        manifest,
        skip_gates,
    }))
}
