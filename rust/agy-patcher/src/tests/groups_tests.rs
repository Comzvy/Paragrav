//! Unit tests porting `test_plugin_cli.py`, `test_pty_shell.py`, plus full coverage
//! of `cli_gate`, `enterprise_auth`, `sigill_handler`, `resolv_redirect`,
//! `crash_suppressor`, and `nosandbox`.

use crate::engine::elf_scanner;
use crate::engine::PatchOptions;
use crate::groups::failfast::{checkpoint_cap, crash_suppressor};
use crate::groups::gates::{cli_gate, enterprise_auth};
use crate::groups::pty_shell::{nosandbox, plugin_cli, pty_shell};
use crate::groups::resolv::resolv_redirect;
use crate::groups::sigill::sigill_handler;
use crate::tests::{
    find_bytes, get_u32, put_i32, put_pcheader, put_rela, put_shdr, put_u16, put_u32, put_u64,
};

// --- test_plugin_cli.py ---

pub(crate) fn encode_adrp_add(pc_vaddr: u64, target_vaddr: u64, reg: u32) -> (u32, u32) {
    let target_page = (target_vaddr & !0xFFFu64) as i64;
    let pc_page = (pc_vaddr & !0xFFFu64) as i64;
    let delta_pages = (target_page - pc_page) >> 12;
    let imm21 = (delta_pages as u32) & 0x1F_FFFF;
    let immlo = imm21 & 0x3;
    let immhi = (imm21 >> 2) & 0x7_FFFF;
    let w_adrp = 0x9000_0000 | (immlo << 29) | (immhi << 5) | (reg & 0x1F);
    let imm12 = (target_vaddr & 0xFFF) as u32;
    let w_add = 0x9100_0000 | (imm12 << 10) | ((reg & 0x1F) << 5) | (reg & 0x1F);
    (w_adrp, w_add)
}

struct PluginCliFixture {
    buf: Vec<u8>,
    decoy_off: usize,
    target_off: usize,
    proxy_off: usize,
}

fn build_plugin_cli_elf(
    include_exec: bool,
    include_proxy: bool,
    proxy_w0: u32,
    text_before_rodata: bool,
) -> PluginCliFixture {
    let mut buf = vec![0u8; 0x6000];
    buf[0..4].copy_from_slice(elf_scanner::ELF_MAGIC);
    buf[4] = 2;
    buf[5] = 1;
    buf[6] = 1;
    put_u16(&mut buf, 16, 3);
    put_u16(&mut buf, 18, elf_scanner::EM_AARCH64);

    let shstr = b"\x00.shstrtab\x00.rela.dyn\x00.lrodata\x00.rodata\x00.text\x00.go.module\x00";
    let shstr_off = 0x200usize;
    let rela_off = 0x300usize;
    let pcln_off = 0x500usize;
    let rodata_off = 0x1000usize;
    let text_off = 0x2000usize;
    let mod_off = 0x3000usize;

    let (rodata_va, text_va) = if text_before_rodata {
        (0x8000u64, 0x4000u64)
    } else {
        (0x4000u64, 0x8000u64)
    };
    let pcln_va = 0x2500u64;
    let mod_va = 0xA000u64;
    let crt_pad = 0xC0usize;

    buf[shstr_off..shstr_off + shstr.len()].copy_from_slice(shstr);

    let decoy_off = rodata_off + 0x20;
    let target_off = rodata_off + 0x120;
    buf[decoy_off..decoy_off + 14].copy_from_slice(b"/proc/self/exe");
    buf[target_off..target_off + 14].copy_from_slice(b"/proc/self/exe");
    let target_va = rodata_va + (target_off - rodata_off) as u64;

    let exec_entry = 0x20usize;
    let proxy_entry = 0x80usize;
    let proxy_size = 16usize;

    let exec_start = text_off + crt_pad + exec_entry;
    let exec_pc_va = text_va + (crt_pad + exec_entry + 4) as u64;
    let (w_adrp, w_add) = encode_adrp_add(exec_pc_va, target_va, 0);
    put_u32(&mut buf, exec_start, 0xF940_0B90);
    put_u32(&mut buf, exec_start + 4, w_adrp);
    put_u32(&mut buf, exec_start + 8, w_add);
    put_u32(&mut buf, exec_start + 12, 0xD65F_03C0);

    let proxy_start = text_off + crt_pad + proxy_entry;
    put_u32(&mut buf, proxy_start, proxy_w0);
    put_u32(&mut buf, proxy_start + 4, 0xD65F_03C0);

    let exec_name = if include_exec {
        plugin_cli::EXEC_FUNC.as_bytes()
    } else {
        b"other.exec"
    };
    let proxy_name = if include_proxy {
        plugin_cli::PROXY_FUNC.as_bytes()
    } else {
        b"other.proxy"
    };
    let mut funcnames = Vec::new();
    funcnames.extend_from_slice(exec_name);
    funcnames.push(0);
    funcnames.extend_from_slice(proxy_name);
    funcnames.push(0);

    let funcname_rel = 72usize;
    let pcln_rel = 256usize;
    put_pcheader(
        &mut buf,
        pcln_off,
        3,
        1,
        0,
        funcname_rel as u64,
        pcln_rel as u64,
    );
    buf[pcln_off + funcname_rel..pcln_off + funcname_rel + funcnames.len()]
        .copy_from_slice(&funcnames);

    let pt = pcln_off + pcln_rel;
    put_u32(&mut buf, pt, exec_entry as u32);
    put_u32(&mut buf, pt + 4, 64);
    put_u32(&mut buf, pt + 8, proxy_entry as u32);
    put_u32(&mut buf, pt + 12, 80);
    put_u32(&mut buf, pt + 16, (proxy_entry + proxy_size) as u32);
    put_u32(&mut buf, pt + 20, 0);
    put_u32(&mut buf, pt + 64, exec_entry as u32);
    put_i32(&mut buf, pt + 68, 0);
    put_u32(&mut buf, pt + 80, proxy_entry as u32);
    put_i32(&mut buf, pt + 84, (exec_name.len() + 1) as i32);

    put_rela(&mut buf, rela_off, mod_va, 1027, pcln_va as i64);
    put_rela(
        &mut buf,
        rela_off + 24,
        mod_va + 0xB0,
        1027,
        (text_va + crt_pad as u64) as i64,
    );

    let shoff = 0x4000usize;
    let sections: [(u32, u32, u64, u64, u64, u64); 7] = [
        (0, 0, 0, 0, 0, 0),
        (find_bytes(shstr, b".shstrtab") as u32, 3, 0, 0, shstr_off as u64, shstr.len() as u64),
        (find_bytes(shstr, b".rela.dyn") as u32, 4, elf_scanner::SHF_ALLOC, 0x2300, rela_off as u64, 48),
        (find_bytes(shstr, b".lrodata") as u32, 1, elf_scanner::SHF_ALLOC, pcln_va, pcln_off as u64, 0x400),
        (find_bytes(shstr, b".rodata") as u32, 1, elf_scanner::SHF_ALLOC, rodata_va, rodata_off as u64, 0x400),
        (find_bytes(shstr, b".text") as u32, 1, elf_scanner::SHF_ALLOC | 4, text_va, text_off as u64, 0x400),
        (find_bytes(shstr, b".go.module") as u32, 1, elf_scanner::SHF_ALLOC | 1, mod_va, mod_off as u64, 0x200),
    ];
    put_u64(&mut buf, 40, shoff as u64);
    put_u16(&mut buf, 58, 64);
    put_u16(&mut buf, 60, sections.len() as u16);
    put_u16(&mut buf, 62, 1);
    for (idx, &(nm, tp, fl, va, off, sz)) in sections.iter().enumerate() {
        put_shdr(&mut buf, shoff + idx * 64, nm, tp, fl, va, off, sz);
    }

    PluginCliFixture {
        buf,
        decoy_off,
        target_off,
        proxy_off: proxy_start,
    }
}

#[test]
fn plugin_cli_01_clean_apply_verify_idempotent_negative_adrp() {
    let mut fx = build_plugin_cli_elf(true, true, plugin_cli::PROXY_CLEAN_INSN, false);

    let r = plugin_cli::apply(&mut fx.buf, PatchOptions { verify: true, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.status(), "unverified");

    let r = plugin_cli::apply(&mut fx.buf, PatchOptions { dry_run: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "dry_run");
    assert_eq!(&fx.buf[fx.target_off..fx.target_off + 14], b"/proc/self/exe");
    assert_eq!(get_u32(&fx.buf, fx.proxy_off), plugin_cli::PROXY_CLEAN_INSN);

    let r = plugin_cli::apply(&mut fx.buf, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(&fx.buf[fx.target_off..fx.target_off + 14], b"runtime/agy-ex");
    // Decoy must remain untouched
    assert_eq!(&fx.buf[fx.decoy_off..fx.decoy_off + 14], b"/proc/self/exe");
    assert_eq!(get_u32(&fx.buf, fx.proxy_off), plugin_cli::PROXY_RET_INSN);

    let r = plugin_cli::apply(&mut fx.buf, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");

    let r = plugin_cli::apply(&mut fx.buf, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "already_patched");
}

#[test]
fn plugin_cli_02_positive_adrp_and_partial_patch() {
    let mut fx = build_plugin_cli_elf(true, true, plugin_cli::PROXY_CLEAN_INSN, true);
    fx.buf[fx.target_off..fx.target_off + 14].copy_from_slice(b"runtime/agy-ex");

    let r = plugin_cli::apply(&mut fx.buf, PatchOptions { verify: true, ..Default::default() });
    assert!(!r.ok);

    let r = plugin_cli::apply(&mut fx.buf, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(get_u32(&fx.buf, fx.proxy_off), plugin_cli::PROXY_RET_INSN);

    let r = plugin_cli::apply(&mut fx.buf, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");
}

#[test]
fn plugin_cli_03_missing_subpatch_fails_closed() {
    for (inc_exec, inc_proxy, proxy_w0) in [
        (false, true, plugin_cli::PROXY_CLEAN_INSN),
        (true, false, plugin_cli::PROXY_CLEAN_INSN),
        (true, true, 0xD503_201F),
    ] {
        let mut fx = build_plugin_cli_elf(inc_exec, inc_proxy, proxy_w0, false);
        let r = plugin_cli::apply(&mut fx.buf, PatchOptions { allow_missing: false, ..Default::default() });
        assert!(!r.ok);
        assert_eq!(r.status(), "missing_signature");

        let r = plugin_cli::apply(&mut fx.buf, PatchOptions { allow_missing: true, ..Default::default() });
        assert!(r.ok);
        assert_eq!(r.status(), "skipped_missing");
    }
}

// --- test_pty_shell.py ---

#[test]
fn pty_shell_signatures_and_apply() {
    assert_eq!(pty_shell::TARGET.len(), 9);
    assert_eq!(pty_shell::REPLACEMENT.len(), 9);
    assert_eq!(pty_shell::EXPECTED_COUNT, 1);

    let mut raw = b"header\x00/bin/bash\x00trailer".to_vec();
    let (clean, repl) = pty_shell::scan(&raw);
    assert_eq!(clean.len(), 1);
    assert_eq!(repl.len(), 0);

    let r = pty_shell::apply(&mut raw, PatchOptions { dry_run: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "dry_run");
    assert!(raw.windows(9).any(|w| w == b"/bin/bash"));

    let r = pty_shell::apply(&mut raw, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert!(!raw.windows(9).any(|w| w == b"/bin/bash"));
    assert!(raw.windows(9).any(|w| w == b"/bin///sh"));

    let r = pty_shell::apply(&mut raw, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "already_patched");

    let r = pty_shell::apply(&mut raw, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");
}

// --- cli_gate ---

#[test]
fn cli_gate_anchored_matcher_apply_verify_and_fail_closed() {
    let mut data = Vec::new();
    // Site 1 with newline byte inside the 3 wildcard bytes (verifies re.S parity)
    data.extend_from_slice(cli_gate::RAW_PREFIX);
    data.extend_from_slice(&[0x0a, 0x11, 0x22, 0x37]);
    data.extend_from_slice(cli_gate::CLI_TAIL);
    data.extend_from_slice(&[0u8; 16]);
    // Site 2
    data.extend_from_slice(cli_gate::RAW_PREFIX);
    data.extend_from_slice(&[0xaa, 0xbb, 0xcc, 0x37]);
    data.extend_from_slice(cli_gate::CLI_TAIL);

    // Verify fails on raw
    let r = cli_gate::apply(&mut data, PatchOptions { verify: true, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.status(), "unverified");

    // Dry run
    let r = cli_gate::apply(&mut data, PatchOptions { dry_run: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "dry_run");
    assert_eq!(&data[0..4], cli_gate::RAW_PREFIX);

    // Patch
    let r = cli_gate::apply(&mut data, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(&data[0..4], cli_gate::REPL_CLI);
    assert_eq!(&data[32..36], cli_gate::REPL_CLI);

    // Verify passes & re-apply is idempotent
    let r = cli_gate::apply(&mut data, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");

    let r = cli_gate::apply(&mut data, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "already_patched");

    // Unexpected count (only 1 site) fails closed
    let mut single = data[..16].to_vec();
    let r = cli_gate::apply(&mut single, PatchOptions::default());
    assert!(!r.ok);
    assert_eq!(r.status(), "unexpected_count_1");
}

// --- enterprise_auth ---

#[test]
fn enterprise_auth_v240_and_v239_variants() {
    // v240 with 1-insn (4-byte) gap
    let mut v240_gap1 = Vec::new();
    v240_gap1.extend_from_slice(enterprise_auth::RAW_LDRB_V240);
    v240_gap1.extend_from_slice(&[0x64, 0x0a, 0x00, 0x36]); // tbz w4, #0, ... (newline byte!)
    v240_gap1.extend_from_slice(&[0x1f, 0x20, 0x03, 0xd5]); // 1-insn gap
    v240_gap1.extend_from_slice(enterprise_auth::ANCHOR_V240);

    let r = enterprise_auth::apply(&mut v240_gap1, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(&v240_gap1[..8], enterprise_auth::REPL_MGR_V240);

    let r = enterprise_auth::apply(&mut v240_gap1, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");

    // v239 with 2-insn (8-byte) gap
    let mut v239_gap2 = Vec::new();
    v239_gap2.extend_from_slice(enterprise_auth::RAW_LDRB_V239);
    v239_gap2.extend_from_slice(&[0xe3, 0x11, 0x22, 0x36]); // tbz w3, #0, ...
    v239_gap2.extend_from_slice(&[0x01; 8]); // 2-insn gap
    v239_gap2.extend_from_slice(enterprise_auth::ANCHOR_V239);

    let r = enterprise_auth::apply(&mut v239_gap2, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(&v239_gap2[..8], enterprise_auth::REPL_MGR_V239);

    let r = enterprise_auth::apply(&mut v239_gap2, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "already_patched");
}

// --- sigill_handler ---

#[test]
fn sigill_handler_apply_verify_and_missing() {
    let mut buf = Vec::new();
    buf.extend_from_slice(&[0u8; 8]);
    buf.extend_from_slice(&sigill_handler::TARGET);
    buf.extend_from_slice(&[0u8; 8]);

    let r = sigill_handler::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.status(), "unverified");

    let r = sigill_handler::apply(&mut buf, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(&buf[8..40], &sigill_handler::REPLACEMENT);

    let r = sigill_handler::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");

    let mut empty = vec![0u8; 64];
    let r = sigill_handler::apply(&mut empty, PatchOptions::default());
    assert!(!r.ok);
    assert_eq!(r.status(), "missing_signature");
}

// --- resolv_redirect ---

#[test]
fn resolv_redirect_rejects_adjacent_and_patches_clean() {
    let mut data = Vec::new();
    // 4 rejected adjacent occurrences + 1 clean occurrence
    data.extend_from_slice(b"//etc/resolv.conf\x00");
    data.extend_from_slice(b"./etc/resolv.conf\x00");
    data.extend_from_slice(b"\\/etc/resolv.conf\x00");
    data.extend_from_slice(b"/etc/resolv.conf/\x00");
    let clean_off = data.len() + 1;
    data.extend_from_slice(b"\x00/etc/resolv.conf\x00");

    let r = resolv_redirect::apply(&mut data, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(r.info.get_i64("rejected_count"), Some(4));
    assert_eq!(&data[clean_off..clean_off + 16], resolv_redirect::REPLACEMENT);
    // Adjacent rejected occurrences remain untouched
    assert_eq!(&data[0..17], b"//etc/resolv.conf");

    let r = resolv_redirect::apply(&mut data, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");
}

// --- crash_suppressor ---

fn build_crash_suppressor_elf(use_v236: bool) -> Vec<u8> {
    let mut buf = vec![0u8; 0x1000];
    buf[0..4].copy_from_slice(elf_scanner::ELF_MAGIC);
    buf[4] = 2;
    buf[5] = 1;
    buf[6] = 1;
    put_u16(&mut buf, 16, 3);
    put_u16(&mut buf, 18, elf_scanner::EM_AARCH64);
    put_u64(&mut buf, 32, 64);
    put_u16(&mut buf, 54, 56);
    put_u16(&mut buf, 56, 1);
    // PT_LOAD PF_R|PF_X: offset 0x200, size 0x400
    put_u32(&mut buf, 64, 1);
    put_u32(&mut buf, 68, 5);
    put_u64(&mut buf, 64 + 8, 0x200);
    put_u64(&mut buf, 64 + 32, 0x400);

    // CPU check at 0x240 inside PF_X
    let cpu_start = 0x240usize;
    put_u32(&mut buf, cpu_start, 0x9000_0013); // adrp x19, ...
    put_u32(&mut buf, cpu_start + 4, 0x5290_600A); // mov w10, #0x8300
    put_u32(&mut buf, cpu_start + 8, 0xF940_0268); // ldr x8, [x19]
    buf[cpu_start + 12..cpu_start + 32].copy_from_slice(&crash_suppressor::CPU_TAIL);
    buf[cpu_start + 0x64..cpu_start + 0x70].copy_from_slice(&crash_suppressor::CPU_EPILOGUE);

    // Atomic check at 0x300 inside PF_X
    let atom_start = 0x300usize;
    put_u32(&mut buf, atom_start, 0x9000_0008); // adrp x8, ...
    put_u32(&mut buf, atom_start + 4, 0x9100_0108); // add x8, x8, #0
    if use_v236 {
        buf[atom_start + 8..atom_start + 24].copy_from_slice(&crash_suppressor::ATOMIC_TAIL_RAW_V236);
    } else {
        buf[atom_start + 8..atom_start + 28].copy_from_slice(&crash_suppressor::ATOMIC_TAIL_RAW);
    }

    // Decoy atomic outside PT_LOAD PF_X (at 0x800) must be ignored!
    put_u32(&mut buf, 0x800, 0x9000_0008);
    put_u32(&mut buf, 0x804, 0x9100_0108);
    buf[0x808..0x818].copy_from_slice(&crash_suppressor::ATOMIC_TAIL_RAW_V236);

    buf
}

#[test]
fn crash_suppressor_v235_and_v236_inside_pt_load_pf_x() {
    for use_v236 in [false, true] {
        let mut buf = build_crash_suppressor_elf(use_v236);

        let r = crash_suppressor::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
        assert!(!r.ok);
        assert_eq!(r.status(), "unverified");

        let r = crash_suppressor::apply(&mut buf, PatchOptions::default());
        assert!(r.ok);
        assert_eq!(r.status(), "patched");
        assert_eq!(&buf[0x240..0x260], &crash_suppressor::REPLACEMENT_CPU);
        if use_v236 {
            assert_eq!(&buf[0x308..0x318], &crash_suppressor::ATOMIC_TAIL_PATCHED_V236);
        } else {
            assert_eq!(&buf[0x308..0x31C], &crash_suppressor::ATOMIC_TAIL_PATCHED);
        }
        // Decoy outside PF_X remains untouched
        assert_eq!(&buf[0x808..0x818], &crash_suppressor::ATOMIC_TAIL_RAW_V236);

        let r = crash_suppressor::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
        assert!(r.ok);
        assert_eq!(r.status(), "verified");

        let r = crash_suppressor::apply(&mut buf, PatchOptions::default());
        assert!(r.ok);
        assert_eq!(r.status(), "already_patched");
    }
}

#[test]
fn crash_suppressor_does_not_skip_aligned_match_after_unaligned_decoy() {
    // Directly test `find_in_ranges`: unaligned match at offset 1 followed by aligned match at
    // offset 4 (old `pos = hit + 4 = 5` skipped right past offset 4!).
    let mut data = vec![0u8; 16];
    data[1..8].fill(b'A'); // matches "AAAA" at 1 (unaligned) and 4 (aligned)
    let hits = crash_suppressor::find_in_ranges(&data, b"AAAA", &[(0, data.len())]);
    assert_eq!(hits, vec![4]);

    // End-to-end crash_suppressor with an unaligned decoy preceding the real aligned site
    let buf = build_crash_suppressor_elf(true);
    let mut mini = vec![0u8; 0x600];
    mini[..0x100].copy_from_slice(&buf[..0x100]);
    mini[0x240..0x2B0].copy_from_slice(&buf[0x240..0x2B0]);
    mini[0x2E1..0x2E1 + crash_suppressor::ATOMIC_TAIL_RAW_V236.len()]
        .copy_from_slice(&crash_suppressor::ATOMIC_TAIL_RAW_V236);
    mini[0x300..0x318].copy_from_slice(&buf[0x300..0x318]);
    let r = crash_suppressor::apply(&mut mini, PatchOptions::default());
    assert!(r.ok, "unexpected failure: {:?}", r.info);
    assert_eq!(r.status(), "patched");
    assert_eq!(&mini[0x308..0x318], &crash_suppressor::ATOMIC_TAIL_PATCHED_V236);
    assert_eq!(
        &mini[0x2E1..0x2E1 + crash_suppressor::ATOMIC_TAIL_RAW_V236.len()],
        &crash_suppressor::ATOMIC_TAIL_RAW_V236
    );
}

// --- nosandbox ---

type NosandboxPair = (&'static [u8], &'static [u8], &'static [u8], &'static [u8]);

#[test]
fn nosandbox_all_variants_and_dedup() {
    let pairs: [NosandboxPair; 4] = [
        (
            &nosandbox::EXEBOX_CLEAN_V240,
            &nosandbox::EXEBOX_PATCHED_V240,
            &nosandbox::SANDBOX_ENABLED_CLEAN_V234,
            &nosandbox::SANDBOX_ENABLED_PATCHED_V234,
        ),
        (
            &nosandbox::EXEBOX_CLEAN_V238,
            &nosandbox::EXEBOX_PATCHED_V238,
            &nosandbox::SANDBOX_ENABLED_CLEAN_V234,
            &nosandbox::SANDBOX_ENABLED_PATCHED_V234,
        ),
        (
            &nosandbox::EXEBOX_CLEAN_V234,
            &nosandbox::EXEBOX_PATCHED_V234,
            &nosandbox::SANDBOX_ENABLED_CLEAN_V234,
            &nosandbox::SANDBOX_ENABLED_PATCHED_V234,
        ),
        (
            &nosandbox::EXEBOX_CLEAN_V233,
            &nosandbox::EXEBOX_PATCHED_V233,
            &nosandbox::SANDBOX_ENABLED_CLEAN_V233,
            &nosandbox::SANDBOX_ENABLED_PATCHED_V233,
        ),
    ];

    for (exe_c, exe_p, sb_c, sb_p) in pairs {
        let mut buf = Vec::new();
        buf.extend_from_slice(&[0u8; 16]);
        let exe_off = buf.len();
        buf.extend_from_slice(exe_c);
        buf.extend_from_slice(&[0u8; 16]);
        let sb_off = buf.len();
        buf.extend_from_slice(sb_c);

        let r = nosandbox::apply(&mut buf, PatchOptions::default());
        assert!(r.ok);
        assert_eq!(r.status(), "patched");
        assert_eq!(&buf[exe_off..exe_off + exe_p.len()], exe_p);
        assert_eq!(&buf[sb_off..sb_off + sb_p.len()], sb_p);

        // Verify must deduplicate identical patched signatures (v238 == v234)!
        let r = nosandbox::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
        assert!(r.ok);
        assert_eq!(r.status(), "verified");
        assert_eq!(r.info.get_i64("replacement_count"), Some(2));
    }
}

// --- checkpoint_cap ---

#[test]
fn checkpoint_cap_patch_verify_idempotent_and_missing() {
    let mut buf = Vec::new();
    buf.extend_from_slice(&[0u8; 16]);
    let off = buf.len();
    buf.extend_from_slice(&checkpoint_cap::RAW);
    buf.extend_from_slice(&[0u8; 16]);

    let r = checkpoint_cap::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.status(), "unverified");

    let r = checkpoint_cap::apply(&mut buf, PatchOptions { dry_run: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "dry_run");
    assert_eq!(&buf[off..off + 24], &checkpoint_cap::RAW);

    let r = checkpoint_cap::apply(&mut buf, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(&buf[off..off + 24], &checkpoint_cap::PATCHED);

    let r = checkpoint_cap::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");

    let r = checkpoint_cap::apply(&mut buf, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "already_patched");

    let mut missing = vec![0u8; 32];
    let r = checkpoint_cap::apply(&mut missing, PatchOptions::default());
    assert!(!r.ok);
    assert_eq!(r.status(), "missing_signature");

    let r = checkpoint_cap::apply(&mut missing, PatchOptions { allow_missing: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "skipped_missing");
}
