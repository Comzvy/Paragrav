//! Unit tests porting `test_byte_replacer.py`, `test_elf_scanner.py`,
//! `test_pclntab_scanner.py`, and testing `reporter.rs`.

use agy_common::json;

use crate::engine::byte_replacer;
use crate::engine::elf_scanner;
use crate::engine::pclntab_scanner::{self, PclnTab};
use crate::engine::reporter::{self, PipelineMode};
use crate::tests::{
    find_bytes, put_i32, put_pcheader, put_rela, put_shdr, put_u16, put_u32, put_u64,
};

// --- test_byte_replacer.py ---

#[test]
fn byte_replacer_01_find_and_replace() {
    let data = b"Hello TARGET World TARGET 123";
    let res = byte_replacer::replace_exact(data, b"TARGET", b"REPLAC", 2, false);
    assert!(res.ok);
    assert_eq!(res.count_raw, 2);
    assert_eq!(res.count_patched, 2);
    assert_eq!(res.data, b"Hello REPLAC World REPLAC 123");
    assert_eq!(res.offsets, vec![6, 19]);
}

#[test]
fn byte_replacer_02_already_patched() {
    let data = b"Hello REPLAC World REPLAC 123";
    let res = byte_replacer::replace_exact(data, b"TARGET", b"REPLAC", 2, false);
    assert!(res.ok);
    assert_eq!(res.count_raw, 0);
    assert_eq!(res.count_patched, 2);
    assert_eq!(res.data, data);
}

#[test]
fn byte_replacer_missing_and_bmh_edge_cases() {
    let res_fail = byte_replacer::replace_exact(b"no match here", b"AAAA", b"BBBB", 1, false);
    assert!(!res_fail.ok);

    let res_skip = byte_replacer::replace_exact(b"no match here", b"AAAA", b"BBBB", 1, true);
    assert!(res_skip.ok);
    assert_eq!(res_skip.count_raw, 0);
    assert_eq!(res_skip.count_patched, 0);

    assert_eq!(byte_replacer::find_subslice(b"abc", b""), Some(0));
    assert_eq!(byte_replacer::find_subslice(b"abc", b"abcd"), None);
    assert_eq!(byte_replacer::find_subslice(b"ababc", b"abc"), Some(2));
    assert_eq!(byte_replacer::count_non_overlapping(b"aaaa", b"aa"), 2);

    // Mismatched target/replacement lengths must fail cleanly without panicking
    let mismatch = byte_replacer::replace_exact(b"hello world", b"hello", b"hi", 1, false);
    assert!(!mismatch.ok);
    assert_eq!(mismatch.data, b"hello world");
}

// --- test_elf_scanner.py ---

fn create_minimal_elf(stripped: bool, bad_shstr: bool) -> Vec<u8> {
    let mut buf = vec![0u8; 1024];
    buf[0..4].copy_from_slice(elf_scanner::ELF_MAGIC);
    buf[4] = 2; // ELFCLASS64
    buf[5] = 1; // ELFDATA2LSB
    buf[6] = 1; // EV_CURRENT
    put_u16(&mut buf, 16, 2); // ET_EXEC
    put_u16(&mut buf, 18, elf_scanner::EM_AARCH64);

    // Program headers: e_phoff = 64, e_phentsize = 56, e_phnum = 1
    put_u64(&mut buf, 32, 64);
    put_u16(&mut buf, 54, 56);
    put_u16(&mut buf, 56, 1);

    // Phdr at 64: PT_LOAD = 1, flags = 5 (PF_R | PF_X), p_offset = 256, p_filesz = 128
    put_u32(&mut buf, 64, 1);
    put_u32(&mut buf, 68, 5);
    put_u64(&mut buf, 64 + 8, 256);
    put_u64(&mut buf, 64 + 32, 128);

    if stripped {
        put_u64(&mut buf, 40, 0);
        put_u16(&mut buf, 58, 0);
        put_u16(&mut buf, 60, 0);
        put_u16(&mut buf, 62, 0);
    } else {
        let shstr = b"\x00.text\x00.shstrtab\x00";
        buf[400..400 + shstr.len()].copy_from_slice(shstr);

        put_u64(&mut buf, 40, 512);
        put_u16(&mut buf, 58, 64);
        put_u16(&mut buf, 60, 3);
        put_u16(&mut buf, 62, 2);

        // Section 1: .text (name_off = 1), offset = 256, size = 128
        put_u32(&mut buf, 512 + 64, 1);
        put_u64(&mut buf, 512 + 64 + 24, 256);
        put_u64(&mut buf, 512 + 64 + 32, 128);

        // Section 2: .shstrtab (name_off = 7)
        let shstr_off = if bad_shstr { 9999 } else { 400 };
        put_u32(&mut buf, 512 + 128, 7);
        put_u64(&mut buf, 512 + 128 + 24, shstr_off);
        put_u64(&mut buf, 512 + 128 + 32, shstr.len() as u64);
    }

    buf
}

#[test]
fn elf_scanner_01_valid_elf64() {
    let buf = create_minimal_elf(false, false);
    assert!(elf_scanner::is_valid_elf64(&buf, 0));
    assert_eq!(elf_scanner::get_text_section(&buf, 0), Some((256, 128)));
}

#[test]
fn elf_scanner_02_stripped_binary_program_headers() {
    let buf = create_minimal_elf(true, false);
    assert!(elf_scanner::is_valid_elf64(&buf, 0));
    assert_eq!(elf_scanner::get_text_section(&buf, 0), Some((256, 128)));
}

#[test]
fn elf_scanner_03_boundary_checks() {
    let buf = create_minimal_elf(false, true);
    assert!(elf_scanner::is_valid_elf64(&buf, 0));
    assert_eq!(elf_scanner::get_text_section(&buf, 0), Some((256, 128)));

    let short_buf = &buf[..32];
    assert!(!elf_scanner::is_valid_elf64(short_buf, 0));
    assert_eq!(elf_scanner::get_text_section(short_buf, 0), None);
}

#[test]
fn elf_scanner_04_find_elf_headers() {
    let buf = create_minimal_elf(false, false);
    assert_eq!(elf_scanner::find_elf_headers(&buf), vec![0]);
}

#[test]
fn elf_scanner_caps_unterminated_section_names() {
    // Build an ELF with a large unterminated .shstrtab (2048 non-NUL bytes)
    let mut buf = vec![0u8; 4096];
    buf[0..4].copy_from_slice(elf_scanner::ELF_MAGIC);
    buf[4] = 2;
    buf[5] = 1;
    buf[6] = 1;
    put_u16(&mut buf, 16, 3); // ET_DYN
    put_u16(&mut buf, 18, elf_scanner::EM_AARCH64);

    let shstr_off = 0x200usize;
    let shstr_len = 2048usize;
    buf[shstr_off..shstr_off + shstr_len].fill(b'A'); // zero NUL terminators!

    let shoff = 0xB00usize;
    put_u64(&mut buf, 40, shoff as u64);
    put_u16(&mut buf, 58, 64);
    put_u16(&mut buf, 60, 2);
    put_u16(&mut buf, 62, 1);

    // Section 0: name_off = 0 -> reads unterminated 2048-byte table, must be capped at 512 bytes
    put_shdr(&mut buf, shoff, 0, 0, 0, 0, 0, 0);
    // Section 1: .shstrtab
    put_shdr(&mut buf, shoff + 64, 0, 3, 0, 0, shstr_off as u64, shstr_len as u64);

    let secs = elf_scanner::get_sections(&buf, 0);
    assert_eq!(secs.len(), 2);
    assert_eq!(secs[0].name.len(), 512);
}

// --- test_pclntab_scanner.py ---

fn build_pie_elf(base: usize, text_start_hdr: u64, include_rela: bool, crt_pad: u64) -> Vec<u8> {
    let mut buf = vec![0u8; base + 0x2000];
    buf[base..base + 4].copy_from_slice(elf_scanner::ELF_MAGIC);
    buf[base + 4] = 2;
    buf[base + 5] = 1;
    buf[base + 6] = 1;
    put_u16(&mut buf, base + 16, 3); // ET_DYN
    put_u16(&mut buf, base + 18, elf_scanner::EM_AARCH64);

    let shstr = b"\x00.shstrtab\x00.rela.dyn\x00.lrodata\x00.text\x00.go.module\x00";
    let shstr_off = 0x200usize;
    let rela_off = 0x300usize;
    let pcln_off = 0x500usize;
    let text_off = 0x800usize;
    let mod_off = 0xC00usize;

    let text_va = 0x5000u64;
    let pcln_va = 0x2500u64;
    let mod_va = 0x9000u64;

    buf[base + shstr_off..base + shstr_off + shstr.len()].copy_from_slice(shstr);
    put_pcheader(&mut buf, base + pcln_off, 1, 1, text_start_hdr, 72, 128);
    buf[base + pcln_off + 72..base + pcln_off + 80].copy_from_slice(b"main.go\x00");

    let mut rela_count = 0usize;
    if include_rela {
        // Noise R_AARCH64_RELATIVE outside moduledata
        put_rela(&mut buf, base + rela_off + rela_count * 24, 0x8000, 1027, (text_va + 0x10) as i64);
        rela_count += 1;
        // Non-relative relocation pointing to pcln_va (must be ignored)
        put_rela(&mut buf, base + rela_off + rela_count * 24, 0x8100, 257, pcln_va as i64);
        rela_count += 1;
        // firstmoduledata.pcHeader -> pcln_va
        put_rela(&mut buf, base + rela_off + rela_count * 24, mod_va, 1027, pcln_va as i64);
        rela_count += 1;
        // Higher address candidate inside moduledata + 0x100
        put_rela(
            &mut buf,
            base + rela_off + rela_count * 24,
            mod_va + 0xA8,
            1027,
            (text_va + crt_pad + 0x20) as i64,
        );
        rela_count += 1;
        // Minimum runtime.text inside moduledata + 0x100
        put_rela(
            &mut buf,
            base + rela_off + rela_count * 24,
            mod_va + 0xB0,
            1027,
            (text_va + crt_pad) as i64,
        );
        rela_count += 1;
    }

    let shoff = 0x1000usize;
    let mut sections: Vec<(u32, u32, u64, u64, u64, u64)> = vec![
        (0, 0, 0, 0, 0, 0),
        (find_bytes(shstr, b".shstrtab") as u32, 3, 0, 0, shstr_off as u64, shstr.len() as u64),
        (find_bytes(shstr, b".lrodata") as u32, 1, elf_scanner::SHF_ALLOC, pcln_va, pcln_off as u64, 0x200),
        (find_bytes(shstr, b".text") as u32, 1, elf_scanner::SHF_ALLOC | 4, text_va, text_off as u64, 0x300),
        (find_bytes(shstr, b".go.module") as u32, 1, elf_scanner::SHF_ALLOC | 1, mod_va, mod_off as u64, 0x200),
    ];
    if include_rela {
        sections.push((
            find_bytes(shstr, b".rela.dyn") as u32,
            4,
            elf_scanner::SHF_ALLOC,
            0x2300,
            rela_off as u64,
            (rela_count * 24) as u64,
        ));
    }

    put_u64(&mut buf, base + 40, shoff as u64);
    put_u16(&mut buf, base + 58, 64);
    put_u16(&mut buf, base + 60, sections.len() as u16);
    put_u16(&mut buf, base + 62, 1);
    for (idx, &(nm, tp, fl, va, off, sz)) in sections.iter().enumerate() {
        put_shdr(&mut buf, base + shoff + idx * 64, nm, tp, fl, va, off, sz);
    }

    buf
}

#[test]
fn pclntab_01_encode_movz_x0() {
    assert_eq!(pclntab_scanner::encode_movz_x0(439).unwrap(), [0xe0, 0x36, 0x80, 0xd2]);
    assert_eq!(pclntab_scanner::encode_movz_x0(48).unwrap(), [0x00, 0x06, 0x80, 0xd2]);
    assert_eq!(pclntab_scanner::encode_movz_x0(452).unwrap(), [0x80, 0x38, 0x80, 0xd2]);
    assert_eq!(pclntab_scanner::encode_movz_x0(53).unwrap(), [0xa0, 0x06, 0x80, 0xd2]);
}

#[test]
fn pclntab_02_find_function_direct_and_cache() {
    let mut data = vec![0u8; 1024];
    data[200..213].copy_from_slice(b"runtime.main\x00");
    data[213..232].copy_from_slice(b"syscall.faccessat2\x00");

    put_u32(&mut data, 400, 0x1000);
    put_u32(&mut data, 404, 100);
    put_u32(&mut data, 408, 0x2000);
    put_u32(&mut data, 412, 120);
    put_u32(&mut data, 416, 0x2500);
    put_u32(&mut data, 420, 0);

    put_u32(&mut data, 500, 0x1000);
    put_i32(&mut data, 504, 0);
    put_u32(&mut data, 520, 0x2000);
    put_i32(&mut data, 524, 13);

    let mut pcln = PclnTab::new(0, 200, 400, 3);
    let found = pclntab_scanner::find_function(&data, &mut pcln, "syscall.faccessat2");
    assert_eq!(found, Some((0x2000, 0x500)));
    assert_eq!(
        pcln.func_cache.get("syscall.faccessat2"),
        Some(&Some((0x2000, 0x500)))
    );

    let not_found = pclntab_scanner::find_function(&data, &mut pcln, "non.existent.func");
    assert_eq!(not_found, None);
    assert_eq!(pcln.func_cache.get("non.existent.func"), Some(&None));
}

#[test]
fn pclntab_03_encode_movz_generic() {
    assert_eq!(pclntab_scanner::encode_movz(0, 434).unwrap(), [0x40, 0x36, 0x80, 0xd2]);
    assert_eq!(pclntab_scanner::encode_movz(2, 38).unwrap(), [0xc2, 0x04, 0x80, 0xd2]);
    assert!(pclntab_scanner::encode_movz(32, 1).is_err());
    assert!(pclntab_scanner::encode_movz(0, 0x10000).is_err());
}

#[test]
fn pclntab_04_resolve_text_start_header() {
    let buf = build_pie_elf(0, 0x50C0, false, 0xC0);
    let mut pcln = pclntab_scanner::find_pclntab(&buf, 0, buf.len()).expect("pclntab");
    let (text_off, _) = elf_scanner::get_text_section(&buf, 0).expect(".text");
    let resolved = pclntab_scanner::resolve_text_start(&buf, 0, buf.len(), &mut pcln, text_off);
    assert_eq!(resolved, text_off + 0xC0);
}

#[test]
fn pclntab_05_resolve_text_start_rela_dyn_and_embedded_base() {
    for base in [0usize, 0x400] {
        let buf = build_pie_elf(base, 0, true, 0xC0);
        let mut pcln = pclntab_scanner::find_pclntab(&buf, base, buf.len()).expect("pclntab");
        let (text_off, _) = elf_scanner::get_text_section(&buf, base).expect(".text");
        let resolved =
            pclntab_scanner::resolve_text_start(&buf, base, buf.len(), &mut pcln, text_off);
        assert_eq!(resolved, text_off + 0xC0);
    }
}

#[test]
fn pclntab_06_resolve_text_start_fallback_without_rela() {
    let buf = build_pie_elf(0, 0, false, 0xC0);
    let mut pcln = pclntab_scanner::find_pclntab(&buf, 0, buf.len()).expect("pclntab");
    let (text_off, _) = elf_scanner::get_text_section(&buf, 0).expect(".text");
    let resolved = pclntab_scanner::resolve_text_start(&buf, 0, buf.len(), &mut pcln, text_off);
    assert_eq!(resolved, text_off);
}

#[test]
fn reporter_builds_schema_1_json() {
    let rep = reporter::build_report(
        "/tmp/language_server",
        "aaa",
        "bbb",
        4096,
        vec![],
        PipelineMode {
            verify: false,
            dry_run: true,
            allow_missing: false,
            skip_gates: true,
        },
        true,
    );
    let pretty = rep.to_pretty_string();
    let parsed = json::parse(&pretty).expect("valid JSON");
    assert_eq!(parsed.get_i64("schema"), Some(1));
    assert_eq!(parsed.get_bool("ok"), Some(true));
    assert_eq!(
        parsed.get("core").and_then(|c| c.get_str("sha256_final")),
        Some("bbb")
    );
    assert_eq!(
        parsed.get("mode").and_then(|m| m.get_bool("skip_gates")),
        Some(true)
    );
    let ts = parsed.get_str("generated_at").expect("generated_at");
    assert!(ts.ends_with('Z') && ts.len() == 20);
}
