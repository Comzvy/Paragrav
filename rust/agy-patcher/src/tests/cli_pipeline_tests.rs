//! CLI argument parsing and synthetic end-to-end 12-module pipeline tests.

use std::path::PathBuf;

use agy_common::json;

use crate::cli::{parse_args, CliAction};
use crate::engine::elf_scanner;
use crate::engine::pclntab_scanner;
use crate::engine::reporter::PipelineMode;
use crate::groups::failfast::{checkpoint_cap, crash_suppressor};
use crate::groups::gates::{cli_gate, enterprise_auth};
use crate::groups::pty_shell::{nosandbox, plugin_cli, pty_shell};
use crate::groups::resolv::resolv_redirect;
use crate::groups::sigill::sigill_handler;
use crate::groups::syscalls::{faccessat, fchmodat, pidfd};
use crate::pipeline::{run_pipeline, run_pipeline_on_bytes, PipelineConfig};
use crate::tests::groups_tests::encode_adrp_add;
use crate::tests::{
    find_bytes, put_i32, put_pcheader, put_rela, put_shdr, put_u16, put_u32, put_u64,
};

// --- CLI parsing tests ---

#[test]
fn cli_parse_minimal_and_all_flags() {
    let act = parse_args(["/path/to/ls"]).unwrap();
    assert_eq!(
        act,
        CliAction::Run(PipelineConfig {
            target: PathBuf::from("/path/to/ls"),
            verify: false,
            dry_run: false,
            allow_missing: false,
            manifest: None,
            skip_gates: false,
        })
    );

    let act = parse_args([
        "target.bin",
        "--verify",
        "--dry-run",
        "--allow-missing",
        "--manifest",
        "out/manifest.json",
        "--no-bypass",
    ])
    .unwrap();
    assert_eq!(
        act,
        CliAction::Run(PipelineConfig {
            target: PathBuf::from("target.bin"),
            verify: true,
            dry_run: true,
            allow_missing: true,
            manifest: Some(PathBuf::from("out/manifest.json")),
            skip_gates: true,
        })
    );

    // --skip-gates, --no-gates, and --manifest=path
    let act2 = parse_args(["--no-gates", "--manifest=rep.json", "core"]).unwrap();
    assert_eq!(
        act2,
        CliAction::Run(PipelineConfig {
            target: PathBuf::from("core"),
            verify: false,
            dry_run: false,
            allow_missing: false,
            manifest: Some(PathBuf::from("rep.json")),
            skip_gates: true,
        })
    );

    let act3 = parse_args(["--skip-gates", "--", "-weird-name"]).unwrap();
    assert_eq!(
        act3,
        CliAction::Run(PipelineConfig {
            target: PathBuf::from("-weird-name"),
            verify: false,
            dry_run: false,
            allow_missing: false,
            manifest: None,
            skip_gates: true,
        })
    );
}

#[test]
fn cli_parse_help_version_and_errors() {
    assert_eq!(parse_args(["-h"]).unwrap(), CliAction::Help);
    assert_eq!(parse_args(["--help"]).unwrap(), CliAction::Help);
    assert_eq!(parse_args(["-V"]).unwrap(), CliAction::Version);
    assert_eq!(parse_args(["--version"]).unwrap(), CliAction::Version);

    assert!(parse_args::<[&str; 0], &str>([]).is_err());
    assert!(parse_args(["target", "--unknown-flag"]).is_err());
    assert!(parse_args(["target", "--manifest"]).is_err());
    assert!(parse_args(["target", "--manifest="]).is_err());
    assert!(parse_args(["target1", "target2"]).is_err());
}

// --- Full synthetic 12-module pipeline test ---

fn build_full_synthetic_elf() -> Vec<u8> {
    let mut buf = vec![0u8; 0x8000];
    buf[0..4].copy_from_slice(elf_scanner::ELF_MAGIC);
    buf[4] = 2;
    buf[5] = 1;
    buf[6] = 1;
    put_u16(&mut buf, 16, 3);
    put_u16(&mut buf, 18, elf_scanner::EM_AARCH64);

    // Program header: PT_LOAD PF_R|PF_X covering .text at 0x2000..0x4000
    put_u64(&mut buf, 32, 64);
    put_u16(&mut buf, 54, 56);
    put_u16(&mut buf, 56, 1);
    put_u32(&mut buf, 64, 1);
    put_u32(&mut buf, 68, 5);
    put_u64(&mut buf, 64 + 8, 0x2000);
    put_u64(&mut buf, 64 + 32, 0x2000);

    let shstr = b"\x00.shstrtab\x00.rela.dyn\x00.lrodata\x00.rodata\x00.text\x00.go.module\x00";
    let shstr_off = 0x200usize;
    let rela_off = 0x300usize;
    let pcln_off = 0x500usize;
    let rodata_off = 0x1000usize;
    let text_off = 0x2000usize;
    let mod_off = 0x4500usize;

    let rodata_va = 0x4000u64;
    let text_va = 0x8000u64;
    let pcln_va = 0x2500u64;
    let mod_va = 0xC000u64;
    let crt_pad = 0xC0usize;

    buf[shstr_off..shstr_off + shstr.len()].copy_from_slice(shstr);

    // .rodata strings: resolv_redirect, pty_shell, plugin_cli (/proc/self/exe)
    buf[rodata_off + 0x10..rodata_off + 0x20].copy_from_slice(resolv_redirect::TARGET);
    buf[rodata_off + 0x40..rodata_off + 0x49].copy_from_slice(pty_shell::TARGET);
    let exec_str_off = rodata_off + 0x120;
    buf[exec_str_off..exec_str_off + 14].copy_from_slice(plugin_cli::EXEC_TARGET);
    let exec_str_va = rodata_va + (exec_str_off - rodata_off) as u64;

    // 5 Go functions in .text (after crt_pad):
    // 0: syscall.faccessat2 (entry 0x00, size 0x10)
    // 1: syscall.fchmodat2  (entry 0x10, size 0x10)
    // 2: internal/syscall/unix.PidFDOpen (entry 0x20, size 0x20)
    // 3: os.executable      (entry 0x40, size 0x20)
    // 4: ignoreCommandProxy (entry 0x60, size 0x10)
    let base_code = text_off + crt_pad;

    // faccessat2
    put_u32(&mut buf, base_code, 0xD503_201F);
    let m439 = pclntab_scanner::encode_movz_x0(faccessat::FACCESSAT2_IMM).unwrap();
    buf[base_code + 4..base_code + 8].copy_from_slice(&m439);
    put_u32(&mut buf, base_code + 8, 0xD65F_03C0);

    // fchmodat2
    put_u32(&mut buf, base_code + 0x10, 0xD503_201F);
    let m452 = pclntab_scanner::encode_movz_x0(fchmodat::FCHMODAT2_IMM).unwrap();
    buf[base_code + 0x14..base_code + 0x18].copy_from_slice(&m452);
    put_u32(&mut buf, base_code + 0x18, 0xD65F_03C0);

    // PidFDOpen
    put_u32(&mut buf, base_code + 0x20, 0xD280_3640);
    put_u32(&mut buf, base_code + 0x24, 0x97FE_C71A);
    put_u32(&mut buf, base_code + 0x28, 0xB400_0142);
    put_u32(&mut buf, base_code + 0x2C, 0xD65F_03C0);

    // os.executable
    let exec_pc_va = text_va + (crt_pad + 0x44) as u64;
    let (w_adrp, w_add) = encode_adrp_add(exec_pc_va, exec_str_va, 0);
    put_u32(&mut buf, base_code + 0x40, 0xF940_0B90);
    put_u32(&mut buf, base_code + 0x44, w_adrp);
    put_u32(&mut buf, base_code + 0x48, w_add);
    put_u32(&mut buf, base_code + 0x4C, 0xD65F_03C0);

    // ignoreCommandProxy
    put_u32(&mut buf, base_code + 0x60, plugin_cli::PROXY_CLEAN_INSN);
    put_u32(&mut buf, base_code + 0x64, 0xD65F_03C0);

    // Non-pclntab signatures inside .text (PF_X):
    // cli_gate (x2) at text_off + 0x300 and + 0x340
    for off in [text_off + 0x300, text_off + 0x340] {
        buf[off..off + 4].copy_from_slice(cli_gate::RAW_PREFIX);
        buf[off + 4..off + 8].copy_from_slice(&[0x12, 0x34, 0x56, 0x37]);
        buf[off + 8..off + 16].copy_from_slice(cli_gate::CLI_TAIL);
    }

    // enterprise_auth v240 at text_off + 0x380
    let ea = text_off + 0x380;
    buf[ea..ea + 4].copy_from_slice(enterprise_auth::RAW_LDRB_V240);
    buf[ea + 4..ea + 8].copy_from_slice(&[0x24, 0x00, 0x00, 0x36]);
    buf[ea + 8..ea + 12].copy_from_slice(&[0x1f, 0x20, 0x03, 0xd5]);
    buf[ea + 12..ea + 16].copy_from_slice(enterprise_auth::ANCHOR_V240);

    // sigill_handler at text_off + 0x400
    buf[text_off + 0x400..text_off + 0x420].copy_from_slice(&sigill_handler::TARGET);

    // crash_suppressor CPU + v236 atomic at text_off + 0x500 and + 0x600
    let cpu = text_off + 0x500;
    put_u32(&mut buf, cpu, 0x9000_0013);
    put_u32(&mut buf, cpu + 4, 0x5290_600A);
    put_u32(&mut buf, cpu + 8, 0xF940_0268);
    buf[cpu + 12..cpu + 32].copy_from_slice(&crash_suppressor::CPU_TAIL);
    buf[cpu + 0x64..cpu + 0x70].copy_from_slice(&crash_suppressor::CPU_EPILOGUE);

    let atom = text_off + 0x600;
    put_u32(&mut buf, atom, 0x9000_0008);
    put_u32(&mut buf, atom + 4, 0x9100_0108);
    buf[atom + 8..atom + 24].copy_from_slice(&crash_suppressor::ATOMIC_TAIL_RAW_V236);

    // nosandbox (v240 + v234) at text_off + 0x700 and + 0x740
    buf[text_off + 0x700..text_off + 0x700 + nosandbox::EXEBOX_CLEAN_V240.len()]
        .copy_from_slice(&nosandbox::EXEBOX_CLEAN_V240);
    buf[text_off + 0x740..text_off + 0x740 + nosandbox::SANDBOX_ENABLED_CLEAN_V234.len()]
        .copy_from_slice(&nosandbox::SANDBOX_ENABLED_CLEAN_V234);

    // checkpoint_cap at text_off + 0x780
    buf[text_off + 0x780..text_off + 0x780 + checkpoint_cap::RAW.len()]
        .copy_from_slice(&checkpoint_cap::RAW);

    // Build pclntab for the 5 functions + 1 sentinel
    let names: [&str; 5] = [
        faccessat::FUNC_NAME,
        fchmodat::FUNC_NAME,
        pidfd::FUNC_NAME,
        plugin_cli::EXEC_FUNC,
        plugin_cli::PROXY_FUNC,
    ];
    let entries: [u32; 6] = [0x00, 0x10, 0x20, 0x40, 0x60, 0x70];
    let funcname_rel = 72usize;
    let pcln_rel = 0x200usize;
    put_pcheader(&mut buf, pcln_off, 6, 1, 0, funcname_rel as u64, pcln_rel as u64);

    let mut name_offs = [0i32; 5];
    let mut cur = 0usize;
    for (idx, nm) in names.iter().enumerate() {
        name_offs[idx] = cur as i32;
        let dst = pcln_off + funcname_rel + cur;
        buf[dst..dst + nm.len()].copy_from_slice(nm.as_bytes());
        buf[dst + nm.len()] = 0;
        cur += nm.len() + 1;
    }

    let pt = pcln_off + pcln_rel;
    for i in 0..5 {
        let rec_off = 64 + i * 16;
        put_u32(&mut buf, pt + i * 8, entries[i]);
        put_u32(&mut buf, pt + i * 8 + 4, rec_off as u32);
        put_u32(&mut buf, pt + rec_off, entries[i]);
        put_i32(&mut buf, pt + rec_off + 4, name_offs[i]);
    }
    // Sentinel entry
    put_u32(&mut buf, pt + 5 * 8, entries[5]);
    put_u32(&mut buf, pt + 5 * 8 + 4, 0);

    // .rela.dyn
    put_rela(&mut buf, rela_off, mod_va, 1027, pcln_va as i64);
    put_rela(
        &mut buf,
        rela_off + 24,
        mod_va + 0xB0,
        1027,
        (text_va + crt_pad as u64) as i64,
    );

    // Section headers at 0x6000
    let shoff = 0x6000usize;
    let sections: [(u32, u32, u64, u64, u64, u64); 7] = [
        (0, 0, 0, 0, 0, 0),
        (find_bytes(shstr, b".shstrtab") as u32, 3, 0, 0, shstr_off as u64, shstr.len() as u64),
        (find_bytes(shstr, b".rela.dyn") as u32, 4, elf_scanner::SHF_ALLOC, 0x2300, rela_off as u64, 48),
        (find_bytes(shstr, b".lrodata") as u32, 1, elf_scanner::SHF_ALLOC, pcln_va, pcln_off as u64, 0x500),
        (find_bytes(shstr, b".rodata") as u32, 1, elf_scanner::SHF_ALLOC, rodata_va, rodata_off as u64, 0x400),
        (find_bytes(shstr, b".text") as u32, 1, elf_scanner::SHF_ALLOC | 4, text_va, text_off as u64, 0x2000),
        (find_bytes(shstr, b".go.module") as u32, 1, elf_scanner::SHF_ALLOC | 1, mod_va, mod_off as u64, 0x200),
    ];
    put_u64(&mut buf, 40, shoff as u64);
    put_u16(&mut buf, 58, 64);
    put_u16(&mut buf, 60, sections.len() as u16);
    put_u16(&mut buf, 62, 1);
    for (idx, &(nm, tp, fl, va, off, sz)) in sections.iter().enumerate() {
        put_shdr(&mut buf, shoff + idx * 64, nm, tp, fl, va, off, sz);
    }

    buf
}

#[test]
fn full_synthetic_11_module_pipeline_apply_verify_skip_gates_and_manifest() {
    let orig = build_full_synthetic_elf();

    // 1. Dry-run leaves buffer identical
    let mut dry_buf = orig.clone();
    let dry_res = run_pipeline_on_bytes(
        &mut dry_buf,
        "synthetic",
        PipelineMode {
            verify: false,
            dry_run: true,
            allow_missing: false,
            skip_gates: false,
        },
    );
    assert!(dry_res.ok);
    assert_eq!(dry_buf, orig);
    assert_eq!(dry_res.group_results.len(), 12);

    // 2. Live apply -> verify -> idempotent re-apply on disk + manifest JSON
    let tmp_dir = std::env::temp_dir().join(format!("agy_patcher_test_{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&tmp_dir);
    std::fs::create_dir_all(&tmp_dir).unwrap();
    let target_path = tmp_dir.join("language_server");
    let manifest_path = tmp_dir.join("sub").join("runtime.manifest.json");
    std::fs::write(&target_path, &orig).unwrap();

    let cfg_apply = PipelineConfig {
        target: target_path.clone(),
        verify: false,
        dry_run: false,
        allow_missing: false,
        manifest: Some(manifest_path.clone()),
        skip_gates: false,
    };
    assert!(run_pipeline(&cfg_apply));
    assert!(manifest_path.is_file());

    let manifest_txt = std::fs::read_to_string(&manifest_path).unwrap();
    let parsed = json::parse(&manifest_txt).expect("valid manifest json");
    assert_eq!(parsed.get_i64("schema"), Some(1));
    assert_eq!(parsed.get_bool("ok"), Some(true));
    assert_eq!(parsed.get_arr("groups").unwrap().len(), 12);

    // Verify succeeds
    let cfg_verify = PipelineConfig {
        target: target_path.clone(),
        verify: true,
        dry_run: false,
        allow_missing: false,
        manifest: None,
        skip_gates: false,
    };
    assert!(run_pipeline(&cfg_verify));

    // Re-apply is idempotent (no bytes changed)
    let after_first = std::fs::read(&target_path).unwrap();
    assert_ne!(after_first, orig);
    assert!(run_pipeline(&cfg_apply));
    let after_second = std::fs::read(&target_path).unwrap();
    assert_eq!(after_first, after_second);

    // 3. skip_gates leaves cli_gate & enterprise_auth untouched
    let mut skip_buf = orig.clone();
    let skip_res = run_pipeline_on_bytes(
        &mut skip_buf,
        "synthetic_no_gates",
        PipelineMode {
            verify: false,
            dry_run: false,
            allow_missing: false,
            skip_gates: true,
        },
    );
    assert!(skip_res.ok);
    assert_eq!(
        skip_res.group_results[0].get_str("status"),
        Some("skipped_no_bypass")
    );
    assert_eq!(
        skip_res.group_results[1].get_str("status"),
        Some("skipped_no_bypass")
    );
    assert_ne!(skip_buf, after_first);
    // cli_gate raw signature still intact
    assert_eq!(&skip_buf[0x2300..0x2304], cli_gate::RAW_PREFIX);

    let _ = std::fs::remove_dir_all(&tmp_dir);
}
