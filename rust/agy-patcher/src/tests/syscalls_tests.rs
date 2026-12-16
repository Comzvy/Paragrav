//! Unit tests porting ALL cases from `test_syscalls_fail_closed.py` (both `faccessat`
//! and `fchmodat`) and `test_pidfd.py`.

use crate::engine::elf_scanner;
use crate::engine::pclntab_scanner;
use crate::engine::{PatchOptions, PatchOutcome};
use crate::groups::syscalls::{faccessat, fchmodat, pidfd};
use crate::tests::{
    find_bytes, get_u32, put_i32, put_pcheader, put_rela, put_shdr, put_u16, put_u32, put_u64,
};

fn build_go_elf(
    func_name: &[u8],
    insns: &[u32],
    include_text: bool,
    include_pcln: bool,
    crt_pad: usize,
) -> Vec<u8> {
    let mut buf = vec![0u8; 0x2400];
    buf[0..4].copy_from_slice(elf_scanner::ELF_MAGIC);
    buf[4] = 2;
    buf[5] = 1;
    buf[6] = 1;
    put_u16(&mut buf, 16, 3); // ET_DYN
    put_u16(&mut buf, 18, elf_scanner::EM_AARCH64);

    let shstr = b"\x00.shstrtab\x00.rela.dyn\x00.lrodata\x00.text\x00.go.module\x00";
    let shstr_off = 0x200usize;
    let rela_off = 0x300usize;
    let pcln_off = 0x500usize;
    let text_off = 0xA00usize;
    let mod_off = 0xE00usize;

    let text_va = 0x5000u64;
    let pcln_va = 0x2500u64;
    let mod_va = 0x9000u64;

    buf[shstr_off..shstr_off + shstr.len()].copy_from_slice(shstr);

    let entry_off = 0x20usize;
    let func_size = insns.len() * 4;

    if include_pcln {
        let funcname_rel = 72usize;
        let pcln_rel = 160usize;
        put_pcheader(
            &mut buf,
            pcln_off,
            2,
            1,
            0,
            funcname_rel as u64,
            pcln_rel as u64,
        );
        let fn_start = pcln_off + funcname_rel;
        buf[fn_start..fn_start + func_name.len()].copy_from_slice(func_name);
        buf[fn_start + func_name.len()] = 0;

        let pt = pcln_off + pcln_rel;
        put_u32(&mut buf, pt, entry_off as u32);
        put_u32(&mut buf, pt + 4, 64);
        put_u32(&mut buf, pt + 8, (entry_off + func_size) as u32);
        put_u32(&mut buf, pt + 12, 0);
        put_u32(&mut buf, pt + 64, entry_off as u32);
        put_i32(&mut buf, pt + 68, 0);

        put_rela(&mut buf, rela_off, mod_va, 1027, pcln_va as i64);
        put_rela(
            &mut buf,
            rela_off + 24,
            mod_va + 0xB0,
            1027,
            (text_va + crt_pad as u64) as i64,
        );
    }

    let code_off = text_off + crt_pad + entry_off;
    for (i, &word) in insns.iter().enumerate() {
        put_u32(&mut buf, code_off + i * 4, word);
    }

    let shoff = 0x1000usize;
    let mut sections: Vec<(u32, u32, u64, u64, u64, u64)> = vec![
        (0, 0, 0, 0, 0, 0),
        (find_bytes(shstr, b".shstrtab") as u32, 3, 0, 0, shstr_off as u64, shstr.len() as u64),
        (find_bytes(shstr, b".rela.dyn") as u32, 4, elf_scanner::SHF_ALLOC, 0x2300, rela_off as u64, 48),
        (find_bytes(shstr, b".lrodata") as u32, 1, elf_scanner::SHF_ALLOC, pcln_va, pcln_off as u64, 0x300),
        (find_bytes(shstr, b".go.module") as u32, 1, elf_scanner::SHF_ALLOC | 1, mod_va, mod_off as u64, 0x200),
    ];
    if include_text {
        sections.push((
            find_bytes(shstr, b".text") as u32,
            1,
            elf_scanner::SHF_ALLOC | 4,
            text_va,
            text_off as u64,
            0x300,
        ));
    }

    put_u64(&mut buf, 40, shoff as u64);
    put_u16(&mut buf, 58, 64);
    put_u16(&mut buf, 60, sections.len() as u16);
    put_u16(&mut buf, 62, 1);
    for (idx, &(nm, tp, fl, va, off, sz)) in sections.iter().enumerate() {
        put_shdr(&mut buf, shoff + idx * 64, nm, tp, fl, va, off, sz);
    }

    buf
}

fn insns_for_imm(imm: u32) -> [u32; 3] {
    let enc = pclntab_scanner::encode_movz_x0(imm).unwrap();
    [0xD503_201F, u32::from_le_bytes(enc), 0xD65F_03C0]
}

fn run_syscall_fail_closed_suite(
    apply_fn: fn(&mut [u8], PatchOptions) -> PatchOutcome,
    func_name: &[u8],
    old_imm: u32,
    new_imm: u32,
) {
    // 01: clean -> verify fails -> dry_run -> apply -> verify ok -> idempotent
    let mut buf = build_go_elf(func_name, &insns_for_imm(old_imm), true, true, 0xC0);

    let res = apply_fn(&mut buf, PatchOptions { verify: true, ..Default::default() });
    assert!(!res.ok);
    assert_eq!(res.status(), "unverified");
    assert_eq!(res.info.get_arr("patched_sites").unwrap().len(), 1);

    let res = apply_fn(&mut buf, PatchOptions { dry_run: true, ..Default::default() });
    assert!(res.ok);
    assert_eq!(res.status(), "dry_run");

    let res = apply_fn(&mut buf, PatchOptions::default());
    assert!(res.ok);
    assert_eq!(res.status(), "patched");
    assert_eq!(res.info.get_arr("patched_sites").unwrap().len(), 1);

    let res = apply_fn(&mut buf, PatchOptions { verify: true, ..Default::default() });
    assert!(res.ok);
    assert_eq!(res.status(), "verified");
    assert_eq!(res.info.get_arr("already_sites").unwrap().len(), 1);
    assert_eq!(res.info.get_arr("patched_sites").unwrap().len(), 0);

    let res = apply_fn(&mut buf, PatchOptions::default());
    assert!(res.ok);
    assert_eq!(res.status(), "already_patched");

    // 02: missing .text section fails closed in all modes (even allow_missing=true)
    let mut no_text = build_go_elf(func_name, &insns_for_imm(old_imm), false, true, 0xC0);
    for opts in [
        PatchOptions { allow_missing: false, ..Default::default() },
        PatchOptions { allow_missing: true, ..Default::default() },
        PatchOptions { verify: true, ..Default::default() },
        PatchOptions { dry_run: true, ..Default::default() },
    ] {
        let r = apply_fn(&mut no_text, opts);
        assert!(!r.ok, "expected fail-closed without .text for {:?}", opts);
        assert_ne!(r.status(), "already_patched");
    }

    // 03: missing pclntab fails closed in all modes (even allow_missing=true)
    let mut no_pcln = build_go_elf(func_name, &insns_for_imm(old_imm), true, false, 0xC0);
    for opts in [
        PatchOptions { allow_missing: false, ..Default::default() },
        PatchOptions { allow_missing: true, ..Default::default() },
        PatchOptions { verify: true, ..Default::default() },
        PatchOptions { dry_run: true, ..Default::default() },
    ] {
        let r = apply_fn(&mut no_pcln, opts);
        assert!(!r.ok, "expected fail-closed without pclntab for {:?}", opts);
        assert_ne!(r.status(), "already_patched");
    }

    // 04: zero matches never reports already_patched
    let mut unrelated = build_go_elf(b"other.UnrelatedFunc", &insns_for_imm(old_imm), true, true, 0xC0);
    let r = apply_fn(&mut unrelated, PatchOptions { allow_missing: false, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.status(), "missing_signature");

    let r = apply_fn(
        &mut unrelated,
        PatchOptions { verify: true, allow_missing: true, dry_run: false },
    );
    assert!(!r.ok);
    assert_eq!(r.status(), "unverified");

    let r = apply_fn(&mut unrelated, PatchOptions { allow_missing: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "skipped_missing");
    assert_ne!(r.status(), "already_patched");

    // 05: verify fails when unpatched sites remain (partial patch)
    let mut combined = build_go_elf(func_name, &insns_for_imm(new_imm), true, true, 0xC0);
    combined.extend_from_slice(&build_go_elf(func_name, &insns_for_imm(old_imm), true, true, 0xC0));

    let r = apply_fn(&mut combined, PatchOptions { verify: true, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.status(), "unverified");
    assert_eq!(r.info.get_arr("already_sites").unwrap().len(), 1);
    assert_eq!(r.info.get_arr("patched_sites").unwrap().len(), 1);

    let r = apply_fn(&mut combined, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(r.info.get_arr("patched_sites").unwrap().len(), 1);

    let r = apply_fn(&mut combined, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");
    assert_eq!(r.info.get_arr("already_sites").unwrap().len(), 2);
    assert_eq!(r.info.get_arr("patched_sites").unwrap().len(), 0);

    // 06: embedded non-Go ELF tolerated when primary matches
    let mut with_embedded = build_go_elf(func_name, &insns_for_imm(old_imm), true, true, 0xC0);
    with_embedded.extend_from_slice(&build_go_elf(b"not_go", &[0xD503_201F], true, false, 0xC0));

    let r = apply_fn(&mut with_embedded, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(r.info.get_arr("patched_sites").unwrap().len(), 1);

    let r = apply_fn(&mut with_embedded, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");

    // 07: non-ELF data fails closed even with allow_missing=true
    let mut junk = b"not an elf binary".to_vec();
    let r = apply_fn(&mut junk, PatchOptions { allow_missing: true, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.info.get_str("error"), Some("no_elf_found"));
}

#[test]
fn faccessat_fail_closed_full_suite() {
    run_syscall_fail_closed_suite(
        faccessat::apply,
        faccessat::FUNC_NAME.as_bytes(),
        faccessat::FACCESSAT2_IMM,
        faccessat::FACCESSAT_IMM,
    );
}

#[test]
fn fchmodat_fail_closed_full_suite() {
    run_syscall_fail_closed_suite(
        fchmodat::apply,
        fchmodat::FUNC_NAME.as_bytes(),
        fchmodat::FCHMODAT2_IMM,
        fchmodat::FCHMODAT_IMM,
    );
}

// --- test_pidfd.py ---

fn build_pidfd_elf(insns: &[u32], func_name: &[u8]) -> Vec<u8> {
    build_go_elf(func_name, insns, true, true, 0xC0)
}

#[test]
fn pidfd_01_clean_apply_verify_idempotent() {
    let default_insns = [
        0xF940_0B90u32, // ldr x16, [x28, #16]
        0xD280_3640,    // movz x0, #434
        0x97FE_C71A,    // bl syscall.Syscall
        0xB400_0142,    // cbz x2, +0x28
        0xD65F_03C0,    // ret
    ];
    let mut buf = build_pidfd_elf(&default_insns, pidfd::FUNC_NAME.as_bytes());
    let patch_site = 0xA00 + 0xC0 + 0x20 + 8;

    let r = pidfd::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.status(), "unverified");

    let r = pidfd::apply(&mut buf, PatchOptions { dry_run: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "dry_run");
    assert_eq!(get_u32(&buf, patch_site), 0x97FE_C71A);

    let r = pidfd::apply(&mut buf, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "patched");
    assert_eq!(get_u32(&buf, patch_site - 4), 0xD280_3640);
    assert_eq!(get_u32(&buf, patch_site), 0xD280_04C2);
    assert_eq!(get_u32(&buf, patch_site + 4), 0xB400_0142);

    let r = pidfd::apply(&mut buf, PatchOptions { verify: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "verified");

    let r = pidfd::apply(&mut buf, PatchOptions::default());
    assert!(r.ok);
    assert_eq!(r.status(), "already_patched");
}

#[test]
fn pidfd_02_missing_fails_closed_unless_allowed() {
    let insns = [0xD280_3640, 0x97FE_C71A, 0xB400_0142];
    let mut buf = build_pidfd_elf(&insns, b"other.Func");

    let r = pidfd::apply(&mut buf, PatchOptions { allow_missing: false, ..Default::default() });
    assert!(!r.ok);
    assert_eq!(r.status(), "missing_signature");

    let r = pidfd::apply(&mut buf, PatchOptions { allow_missing: true, ..Default::default() });
    assert!(r.ok);
    assert_eq!(r.status(), "skipped_missing");

    let r = pidfd::apply(
        &mut buf,
        PatchOptions { verify: true, allow_missing: true, dry_run: false },
    );
    assert!(!r.ok);
}

#[test]
fn pidfd_03_ambiguous_fails_closed() {
    let insns = [
        0xD280_3640, 0x9400_0010, 0xB400_0042,
        0xD280_3640, 0x9400_0020, 0xB400_0042,
    ];
    let mut buf = build_pidfd_elf(&insns, pidfd::FUNC_NAME.as_bytes());
    let r = pidfd::apply(&mut buf, PatchOptions { allow_missing: true, ..Default::default() });
    assert!(!r.ok);
    assert!(r.status().contains("unexpected_count_2"));
}
