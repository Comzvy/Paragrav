use std::process::ExitCode;

use agy_patcher::cli::{parse_args, CliAction, USAGE, VERSION};
use agy_patcher::pipeline::run_pipeline;

fn main() -> ExitCode {
    let args: Vec<String> = std::env::args().skip(1).collect();
    match parse_args(args) {
        Ok(CliAction::Help) => {
            println!("{}", USAGE);
            ExitCode::SUCCESS
        }
        Ok(CliAction::Version) => {
            println!("agy-patcher {}", VERSION);
            ExitCode::SUCCESS
        }
        Ok(CliAction::Run(config)) => {
            if run_pipeline(&config) {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(1)
            }
        }
        Err(msg) => {
            eprintln!("error: {}\n\n{}", msg, USAGE);
            ExitCode::from(2)
        }
    }
}
