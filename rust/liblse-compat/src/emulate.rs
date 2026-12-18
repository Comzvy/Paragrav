//! Pure-Rust AArch64 instruction emulators for ARMv8.1-v8.4 extensions:
//! - FEAT_LSE (`LDADD`/`LDCLR`/`LDEOR`/`LDSET`/`LDSMAX`/`LDSMIN`/`LDUMAX`/`LDUMIN`/`SWP`/`CAS`/`CASP`)
//! - FEAT_LRCPC (`LDAPR`/`LDAPRB`/`LDAPRH`)
//! - FEAT_LRCPC2 (`LDAPUR*`/`STLUR*`)
//! - FEAT_DotProd (`SDOT`/`UDOT` vector and by-element)
//! - FEAT_RDM (`SQRDMLAH`/`SQRDMLSH` vector and by-element)
//! - FEAT_FCMA (`FCADD`/`FCMLA` vector and by-element for f16/f32/f64)
//!
//! All emulation routines are pure Rust and cross-architecture testable.

use core::sync::atomic::{
    fence, AtomicU16, AtomicU32, AtomicU64, AtomicU8, Ordering,
};

use crate::abi::{get_fpsimd_ctx, get_reg, set_reg, UContext};

macro_rules! emulate_atomic_op {
    ($atomic_ty:ty, $uint_ty:ty, $int_ty:ty, $addr:expr, $s_val:expr, $opc:expr) => {{
        // SAFETY: The faulting instruction's base register points to the target memory address.
        let atom = &*($addr as *const $atomic_ty);
        let s: $uint_ty = $s_val as $uint_ty;
        let old: $uint_ty = match $opc {
            0 => atom.fetch_add(s, Ordering::SeqCst),
            1 => atom.fetch_and(!s, Ordering::SeqCst),
            2 => atom.fetch_xor(s, Ordering::SeqCst),
            3 => atom.fetch_or(s, Ordering::SeqCst),
            4 => {
                // LDSMAX / STSMAX (signed)
                let mut cur = atom.load(Ordering::SeqCst);
                loop {
                    let des = if (cur as $int_ty) > (s as $int_ty) { cur } else { s };
                    match atom.compare_exchange_weak(cur, des, Ordering::SeqCst, Ordering::SeqCst) {
                        Ok(prev) => break prev,
                        Err(actual) => cur = actual,
                    }
                }
            }
            5 => {
                // LDSMIN / STSMIN (signed)
                let mut cur = atom.load(Ordering::SeqCst);
                loop {
                    let des = if (cur as $int_ty) < (s as $int_ty) { cur } else { s };
                    match atom.compare_exchange_weak(cur, des, Ordering::SeqCst, Ordering::SeqCst) {
                        Ok(prev) => break prev,
                        Err(actual) => cur = actual,
                    }
                }
            }
            6 => {
                // LDUMAX / STUMAX (unsigned)
                let mut cur = atom.load(Ordering::SeqCst);
                loop {
                    let des = if cur > s { cur } else { s };
                    match atom.compare_exchange_weak(cur, des, Ordering::SeqCst, Ordering::SeqCst) {
                        Ok(prev) => break prev,
                        Err(actual) => cur = actual,
                    }
                }
            }
            7 => {
                // LDUMIN / STUMIN (unsigned)
                let mut cur = atom.load(Ordering::SeqCst);
                loop {
                    let des = if cur < s { cur } else { s };
                    match atom.compare_exchange_weak(cur, des, Ordering::SeqCst, Ordering::SeqCst) {
                        Ok(prev) => break prev,
                        Err(actual) => cur = actual,
                    }
                }
            }
            8 => atom.swap(s, Ordering::SeqCst),
            _ => return false,
        };
        old as u64
    }};
}

macro_rules! emulate_cas_op {
    ($atomic_ty:ty, $uint_ty:ty, $addr:expr, $compare_val:expr, $new_val:expr) => {{
        // SAFETY: The faulting instruction's base register points to the target memory address.
        let atom = &*($addr as *const $atomic_ty);
        let expected: $uint_ty = $compare_val as $uint_ty;
        let desired: $uint_ty = $new_val as $uint_ty;
        let old: $uint_ty = match atom.compare_exchange(
            expected,
            desired,
            Ordering::SeqCst,
            Ordering::SeqCst,
        ) {
            Ok(prev) | Err(prev) => prev,
        };
        old as u64
    }};
}

/// 128-bit compare-and-swap implemented using pure ARMv8.0-A LL/SC (`ldaxp`/`stlxp`)
/// on AArch64 so zero LSE instructions are emitted.
#[cfg(target_arch = "aarch64")]
unsafe fn cas128(
    addr: *mut u64,
    exp_lo: u64,
    exp_hi: u64,
    new_lo: u64,
    new_hi: u64,
) -> (u64, u64) {
    let cur_lo: u64;
    let cur_hi: u64;
    let tmp1: u64;
    let tmp2: u64;
    let status: u32;
    core::arch::asm!(
        "1:",
        "ldaxp {cur_lo}, {cur_hi}, [{addr}]",
        "eor {tmp1}, {cur_lo}, {exp_lo}",
        "eor {tmp2}, {cur_hi}, {exp_hi}",
        "orr {tmp1}, {tmp1}, {tmp2}",
        "cbnz {tmp1}, 2f",
        "stlxp {status:w}, {new_lo}, {new_hi}, [{addr}]",
        "cbnz {status:w}, 1b",
        "b 3f",
        "2:",
        "clrex",
        "3:",
        addr = in(reg) addr,
        exp_lo = in(reg) exp_lo,
        exp_hi = in(reg) exp_hi,
        new_lo = in(reg) new_lo,
        new_hi = in(reg) new_hi,
        cur_lo = out(reg) cur_lo,
        cur_hi = out(reg) cur_hi,
        tmp1 = out(reg) tmp1,
        tmp2 = out(reg) tmp2,
        status = out(reg) status,
    );
    let _ = (tmp1, tmp2, status);
    (cur_lo, cur_hi)
}

/// Pure-Rust lock-guarded 128-bit CAS fallback for non-AArch64 host testing.
#[cfg(not(target_arch = "aarch64"))]
unsafe fn cas128(
    addr: *mut u64,
    exp_lo: u64,
    exp_hi: u64,
    new_lo: u64,
    new_hi: u64,
) -> (u64, u64) {
    use core::sync::atomic::AtomicBool;
    static CAS128_LOCK: AtomicBool = AtomicBool::new(false);
    while CAS128_LOCK
        .compare_exchange_weak(false, true, Ordering::Acquire, Ordering::Relaxed)
        .is_err()
    {
        core::hint::spin_loop();
    }
    let cur_lo = core::ptr::read_volatile(addr);
    let cur_hi = core::ptr::read_volatile(addr.add(1));
    if cur_lo == exp_lo && cur_hi == exp_hi {
        core::ptr::write_volatile(addr, new_lo);
        core::ptr::write_volatile(addr.add(1), new_hi);
    }
    CAS128_LOCK.store(false, Ordering::Release);
    (cur_lo, cur_hi)
}

/// # Safety
/// `addr` must be a valid non-null address readable for 1 byte.
#[inline]
unsafe fn load_acquire_u8(addr: usize) -> u8 {
    (*(addr as *const AtomicU8)).load(Ordering::Acquire)
}

/// # Safety
/// `addr` must be a valid non-null address readable for 2 bytes.
#[inline]
unsafe fn load_acquire_u16(addr: usize) -> u16 {
    if addr.is_multiple_of(core::mem::align_of::<AtomicU16>()) {
        (*(addr as *const AtomicU16)).load(Ordering::Acquire)
    } else {
        let v = core::ptr::read_unaligned(addr as *const u16);
        fence(Ordering::Acquire);
        v
    }
}

/// # Safety
/// `addr` must be a valid non-null address readable for 4 bytes.
#[inline]
unsafe fn load_acquire_u32(addr: usize) -> u32 {
    if addr.is_multiple_of(core::mem::align_of::<AtomicU32>()) {
        (*(addr as *const AtomicU32)).load(Ordering::Acquire)
    } else {
        let v = core::ptr::read_unaligned(addr as *const u32);
        fence(Ordering::Acquire);
        v
    }
}

/// # Safety
/// `addr` must be a valid non-null address readable for 8 bytes.
#[inline]
unsafe fn load_acquire_u64(addr: usize) -> u64 {
    if addr.is_multiple_of(core::mem::align_of::<AtomicU64>()) {
        (*(addr as *const AtomicU64)).load(Ordering::Acquire)
    } else {
        let v = core::ptr::read_unaligned(addr as *const u64);
        fence(Ordering::Acquire);
        v
    }
}

/// # Safety
/// `addr` must be a valid non-null address writable for 1 byte.
#[inline]
unsafe fn store_release_u8(addr: usize, val: u8) {
    (*(addr as *const AtomicU8)).store(val, Ordering::Release);
}

/// # Safety
/// `addr` must be a valid non-null address writable for 2 bytes.
#[inline]
unsafe fn store_release_u16(addr: usize, val: u16) {
    if addr.is_multiple_of(core::mem::align_of::<AtomicU16>()) {
        (*(addr as *const AtomicU16)).store(val, Ordering::Release);
    } else {
        fence(Ordering::Release);
        core::ptr::write_unaligned(addr as *mut u16, val);
    }
}

/// # Safety
/// `addr` must be a valid non-null address writable for 4 bytes.
#[inline]
unsafe fn store_release_u32(addr: usize, val: u32) {
    if addr.is_multiple_of(core::mem::align_of::<AtomicU32>()) {
        (*(addr as *const AtomicU32)).store(val, Ordering::Release);
    } else {
        fence(Ordering::Release);
        core::ptr::write_unaligned(addr as *mut u32, val);
    }
}

/// # Safety
/// `addr` must be a valid non-null address writable for 8 bytes.
#[inline]
unsafe fn store_release_u64(addr: usize, val: u64) {
    if addr.is_multiple_of(core::mem::align_of::<AtomicU64>()) {
        (*(addr as *const AtomicU64)).store(val, Ordering::Release);
    } else {
        fence(Ordering::Release);
        core::ptr::write_unaligned(addr as *mut u64, val);
    }
}

/// Emulate LSE, LRCPC, and LRCPC2 instructions.
///
/// # Safety
/// The memory address computed from `uc`'s general-purpose registers must be valid
/// and properly aligned for atomic instructions.
pub unsafe fn emulate_lse(uc: &mut UContext, insn: u32) -> bool {
    let sz = (insn >> 30) & 3;

    // Pattern 0: Load-Acquire RCpc (LDAPR, LDAPRB, LDAPRH) [ARMv8.3-A / FEAT_LRCPC]
    // Mask: 0x3FFFFC00 == 0x38BFC000 (e.g. ldaprb w8, [x8] -> 0x38bfc108)
    if (insn & 0x3FFF_FC00) == 0x38BF_C000 {
        let rn = (insn >> 5) & 0x1F;
        let rt = insn & 0x1F;
        let addr = get_reg(uc, rn, true) as usize;
        if addr == 0 {
            return false;
        }
        let val: u64 = match sz {
            0 => load_acquire_u8(addr) as u64,
            1 => load_acquire_u16(addr) as u64,
            2 => load_acquire_u32(addr) as u64,
            3 => load_acquire_u64(addr),
            _ => return false,
        };
        if rt != 31 {
            set_reg(uc, rt, val, sz);
        }
        return true;
    }

    // Pattern 1: Atomic memory operations (LDADD, LDCLR, LDEOR, LDSET, SWP, LDSMAX, LDSMIN, LDUMAX, LDUMIN)
    // Bits 29..24 = 111000 (0x38), Bit 21 = 1, Bits 11..10 = 00
    if ((insn >> 24) & 0x3F) == 0x38 && ((insn >> 21) & 1) == 1 && ((insn >> 10) & 3) == 0 {
        let op_bits = (insn >> 12) & 0xF;
        if op_bits > 8 {
            return false;
        }
        let rs = (insn >> 16) & 0x1F;
        let rn = (insn >> 5) & 0x1F;
        let rt = insn & 0x1F;

        let addr = get_reg(uc, rn, true) as usize;
        let align = 1usize << sz;
        if addr == 0 || !addr.is_multiple_of(align) {
            return false;
        }
        let s_val = get_reg(uc, rs, false);

        let old_val = match sz {
            0 => emulate_atomic_op!(AtomicU8, u8, i8, addr, s_val, op_bits),
            1 => emulate_atomic_op!(AtomicU16, u16, i16, addr, s_val, op_bits),
            2 => emulate_atomic_op!(AtomicU32, u32, i32, addr, s_val, op_bits),
            3 => emulate_atomic_op!(AtomicU64, u64, i64, addr, s_val, op_bits),
            _ => return false,
        };

        if rt != 31 {
            set_reg(uc, rt, old_val, sz);
        }
        return true;
    }

    // Pattern 2: Compare and Swap (CAS, CASA, CASL, CASAL)
    // Bits 29..24 = 001000 (0x08), Bit 23 = 1, Bit 21 = 1, Bits 14..10 = 11111 (0x1F)
    if ((insn >> 24) & 0x3F) == 0x08
        && ((insn >> 23) & 1) == 1
        && ((insn >> 21) & 1) == 1
        && ((insn >> 10) & 0x1F) == 0x1F
    {
        let rs = (insn >> 16) & 0x1F; // compare value & destination for old value
        let rn = (insn >> 5) & 0x1F; // memory address
        let rt = insn & 0x1F; // new value to store

        let addr = get_reg(uc, rn, true) as usize;
        let align = 1usize << sz;
        if addr == 0 || !addr.is_multiple_of(align) {
            return false;
        }
        let compare_val = get_reg(uc, rs, false);
        let new_val = get_reg(uc, rt, false);

        let old_val = match sz {
            0 => emulate_cas_op!(AtomicU8, u8, addr, compare_val, new_val),
            1 => emulate_cas_op!(AtomicU16, u16, addr, compare_val, new_val),
            2 => emulate_cas_op!(AtomicU32, u32, addr, compare_val, new_val),
            3 => emulate_cas_op!(AtomicU64, u64, addr, compare_val, new_val),
            _ => return false,
        };

        if rs != 31 {
            set_reg(uc, rs, old_val, sz);
        }
        return true;
    }

    // Pattern 3: Compare and Swap Pair (CASP, CASPA, CASPL, CASPAL)
    // Bit 31 = 0 (distinguishes CASP from ARMv8.0 LDXP/STXP where bit 31 = 1),
    // Bits 29..24 = 001000 (0x08), Bit 23 = 0, Bit 21 = 1, Bits 14..10 = 11111 (0x1F)
    if (insn >> 31) == 0
        && ((insn >> 24) & 0x3F) == 0x08
        && ((insn >> 23) & 1) == 0
        && ((insn >> 21) & 1) == 1
        && ((insn >> 10) & 0x1F) == 0x1F
    {
        let raw_rs = (insn >> 16) & 0x1F;
        let rn = (insn >> 5) & 0x1F;
        let raw_rt = insn & 0x1F;
        // ARMv8.1-A ISA: odd Rs or odd Rt is UNALLOCATED (UNDEFINED).
        if (raw_rs & 1) != 0 || (raw_rt & 1) != 0 {
            return false;
        }
        let rs = raw_rs;
        let rt = raw_rt;

        let addr = get_reg(uc, rn, true) as usize;
        let bit30 = (insn >> 30) & 1;
        let align = if bit30 == 0 { 8 } else { 16 };
        if addr == 0 || !addr.is_multiple_of(align) {
            return false;
        }

        if bit30 == 0 {
            let compare_val = (get_reg(uc, rs + 1, false) << 32)
                | (get_reg(uc, rs, false) & 0xFFFF_FFFF);
            let new_val = (get_reg(uc, rt + 1, false) << 32)
                | (get_reg(uc, rt, false) & 0xFFFF_FFFF);
            let old_val = emulate_cas_op!(AtomicU64, u64, addr, compare_val, new_val);
            set_reg(uc, rs, old_val & 0xFFFF_FFFF, 2);
            set_reg(uc, rs + 1, (old_val >> 32) & 0xFFFF_FFFF, 2);
            return true;
        } else {
            let exp_lo = get_reg(uc, rs, false);
            let exp_hi = get_reg(uc, rs + 1, false);
            let new_lo = get_reg(uc, rt, false);
            let new_hi = get_reg(uc, rt + 1, false);
            let (old_lo, old_hi) = cas128(addr as *mut u64, exp_lo, exp_hi, new_lo, new_hi);
            set_reg(uc, rs, old_lo, 3);
            set_reg(uc, rs + 1, old_hi, 3);
            return true;
        }
    }

    // Pattern 4: RCpc2 unscaled loads and stores
    // (LDAPUR, LDAPURB, LDAPURH, LDAPURSB, LDAPURSH, LDAPURSW, STLUR, STLURB, STLURH)
    // Bits 29..24 = 011001 (0x19), Bit 21 = 0, Bits 11..10 = 00
    if ((insn >> 24) & 0x3F) == 0x19 && ((insn >> 21) & 1) == 0 && ((insn >> 10) & 3) == 0 {
        let opc = (insn >> 22) & 3;
        let raw_imm9 = ((insn >> 12) & 0x1FF) as i32;
        let simm9 = if (raw_imm9 & 0x100) != 0 {
            raw_imm9 | !0x1FF
        } else {
            raw_imm9
        };
        let rn = (insn >> 5) & 0x1F;
        let rt = insn & 0x1F;
        let addr = get_reg(uc, rn, true).wrapping_add(simm9 as i64 as u64) as usize;
        if addr == 0 {
            return false;
        }

        match opc {
            0 => {
                // STLUR (Store-Release)
                let s_val = get_reg(uc, rt, false);
                match sz {
                    0 => store_release_u8(addr, s_val as u8),
                    1 => store_release_u16(addr, s_val as u16),
                    2 => store_release_u32(addr, s_val as u32),
                    3 => store_release_u64(addr, s_val),
                    _ => return false,
                }
                return true;
            }
            1 => {
                // LDAPUR (Load-Acquire unsigned)
                let val: u64 = match sz {
                    0 => load_acquire_u8(addr) as u64,
                    1 => load_acquire_u16(addr) as u64,
                    2 => load_acquire_u32(addr) as u64,
                    3 => load_acquire_u64(addr),
                    _ => return false,
                };
                if rt != 31 {
                    set_reg(uc, rt, val, sz);
                }
                return true;
            }
            2 => {
                // LDAPURSB / LDAPURSH / LDAPURSW (signed 64-bit into Xt)
                let val: u64 = match sz {
                    0 => ((load_acquire_u8(addr) as i8) as i64) as u64,
                    1 => ((load_acquire_u16(addr) as i16) as i64) as u64,
                    2 => ((load_acquire_u32(addr) as i32) as i64) as u64,
                    _ => return false,
                };
                if rt != 31 {
                    set_reg(uc, rt, val, 3);
                }
                return true;
            }
            3 => {
                // LDAPURSB / LDAPURSH (signed 32-bit into Wt)
                let val: u64 = match sz {
                    0 => (((load_acquire_u8(addr) as i8) as i32) as u32) as u64,
                    1 => (((load_acquire_u16(addr) as i16) as i32) as u32) as u64,
                    _ => return false,
                };
                if rt != 31 {
                    set_reg(uc, rt, val, 2);
                }
                return true;
            }
            _ => return false,
        }
    }

    false
}

/// Emulate `SDOT` and `UDOT` (vector and by-element) [FEAT_DotProd].
pub fn emulate_dotprod(uc: &mut UContext, insn: u32) -> bool {
    let is_vec = (insn & 0x9fe0_fc00) == 0x0e80_9400;
    let is_elem = (insn & 0x9fc0_f400) == 0x0f80_e000;
    if !is_vec && !is_elem {
        return false;
    }

    let fpsimd = match get_fpsimd_ctx(uc) {
        Some(ctx) => ctx,
        None => return false,
    };

    let q = (insn >> 30) & 1;
    let u = (insn >> 29) & 1;
    let rm = ((insn >> 16) & 0x1F) as usize;
    let rn = ((insn >> 5) & 0x1F) as usize;
    let rd = (insn & 0x1F) as usize;

    let mut vd_copy = fpsimd.vregs[rd];
    let vn_copy = fpsimd.vregs[rn];
    let vm_copy = fpsimd.vregs[rm];

    let num_lanes: usize = if q != 0 { 4 } else { 2 };

    let elem_m_offset: usize = if is_vec {
        0
    } else {
        let h = (insn >> 11) & 1;
        let l = (insn >> 21) & 1;
        let index = ((h << 1) | l) as usize;
        index * 4
    };

    for i in 0..num_lanes {
        let m_off = if is_vec { 4 * i } else { elem_m_offset };
        let d_off = 4 * i;
        if u != 0 {
            let mut sum: u32 = 0;
            for k in 0..4 {
                sum = sum.wrapping_add((vn_copy[d_off + k] as u32) * (vm_copy[m_off + k] as u32));
            }
            let cur = u32::from_le_bytes([
                vd_copy[d_off],
                vd_copy[d_off + 1],
                vd_copy[d_off + 2],
                vd_copy[d_off + 3],
            ]);
            let next = cur.wrapping_add(sum).to_le_bytes();
            vd_copy[d_off..d_off + 4].copy_from_slice(&next);
        } else {
            let mut sum: i32 = 0;
            for k in 0..4 {
                let a = (vn_copy[d_off + k] as i8) as i32;
                let b = (vm_copy[m_off + k] as i8) as i32;
                sum = sum.wrapping_add(a * b);
            }
            let cur = i32::from_le_bytes([
                vd_copy[d_off],
                vd_copy[d_off + 1],
                vd_copy[d_off + 2],
                vd_copy[d_off + 3],
            ]);
            let next = cur.wrapping_add(sum).to_le_bytes();
            vd_copy[d_off..d_off + 4].copy_from_slice(&next);
        }
    }

    if q == 0 {
        vd_copy[8..16].fill(0);
    }
    fpsimd.vregs[rd] = vd_copy;
    true
}

#[inline]
pub fn do_sqrdmlah_h(src1: i16, src2: i16, src3: i16, sub: bool) -> i16 {
    let mut prod: i64 = (src1 as i64) * (src2 as i64);
    if sub {
        prod = -prod;
    }
    let ret: i64 = (prod + ((src3 as i64) << 15) + (1i64 << 14)) >> 15;
    if ret > 32767 {
        32767
    } else if ret < -32768 {
        -32768
    } else {
        ret as i16
    }
}

#[inline]
pub fn do_sqrdmlah_s(src1: i32, src2: i32, src3: i32, sub: bool) -> i32 {
    let mut prod: i128 = (src1 as i128) * (src2 as i128);
    if sub {
        prod = -prod;
    }
    let ret: i128 = (prod + ((src3 as i128) << 31) + (1i128 << 30)) >> 31;
    if ret > i32::MAX as i128 {
        i32::MAX
    } else if ret < i32::MIN as i128 {
        i32::MIN
    } else {
        ret as i32
    }
}

#[inline]
fn read_i16_lane(v: &[u8; 16], lane: usize) -> i16 {
    let o = lane * 2;
    i16::from_le_bytes([v[o], v[o + 1]])
}

#[inline]
fn write_i16_lane(v: &mut [u8; 16], lane: usize, val: i16) {
    let o = lane * 2;
    v[o..o + 2].copy_from_slice(&val.to_le_bytes());
}

#[inline]
fn read_i32_lane(v: &[u8; 16], lane: usize) -> i32 {
    let o = lane * 4;
    i32::from_le_bytes([v[o], v[o + 1], v[o + 2], v[o + 3]])
}

#[inline]
fn write_i32_lane(v: &mut [u8; 16], lane: usize, val: i32) {
    let o = lane * 4;
    v[o..o + 4].copy_from_slice(&val.to_le_bytes());
}

/// Emulate `SQRDMLAH` and `SQRDMLSH` (vector and by-element, 16-bit & 32-bit) [FEAT_RDM].
pub fn emulate_rdm(uc: &mut UContext, insn: u32) -> bool {
    let is_vec = (insn & 0xbf20_f400) == 0x2e00_8400;
    let is_elem = (insn & 0xbf00_d400) == 0x2f00_d000;
    if !is_vec && !is_elem {
        return false;
    }

    let sz = (insn >> 22) & 3;
    if sz != 1 && sz != 2 {
        return false;
    }

    let fpsimd = match get_fpsimd_ctx(uc) {
        Some(ctx) => ctx,
        None => return false,
    };

    let q = (insn >> 30) & 1;
    let rn = ((insn >> 5) & 0x1F) as usize;
    let rd = (insn & 0x1F) as usize;
    let sub = if is_vec {
        ((insn >> 11) & 1) != 0
    } else {
        ((insn >> 13) & 1) != 0
    };

    let mut vd_copy = fpsimd.vregs[rd];
    let vn_copy = fpsimd.vregs[rn];

    if sz == 1 {
        let num_lanes: usize = if q != 0 { 8 } else { 4 };
        if is_vec {
            let rm = ((insn >> 16) & 0x1F) as usize;
            let vm_copy = fpsimd.vregs[rm];
            for i in 0..num_lanes {
                let res = do_sqrdmlah_h(
                    read_i16_lane(&vn_copy, i),
                    read_i16_lane(&vm_copy, i),
                    read_i16_lane(&vd_copy, i),
                    sub,
                );
                write_i16_lane(&mut vd_copy, i, res);
            }
        } else {
            let rm = ((insn >> 16) & 0xF) as usize;
            let index = ((((insn >> 11) & 1) << 2)
                | (((insn >> 21) & 1) << 1)
                | ((insn >> 20) & 1)) as usize;
            let m_elem = read_i16_lane(&fpsimd.vregs[rm], index);
            for i in 0..num_lanes {
                let res = do_sqrdmlah_h(
                    read_i16_lane(&vn_copy, i),
                    m_elem,
                    read_i16_lane(&vd_copy, i),
                    sub,
                );
                write_i16_lane(&mut vd_copy, i, res);
            }
        }
    } else {
        let num_lanes: usize = if q != 0 { 4 } else { 2 };
        if is_vec {
            let rm = ((insn >> 16) & 0x1F) as usize;
            let vm_copy = fpsimd.vregs[rm];
            for i in 0..num_lanes {
                let res = do_sqrdmlah_s(
                    read_i32_lane(&vn_copy, i),
                    read_i32_lane(&vm_copy, i),
                    read_i32_lane(&vd_copy, i),
                    sub,
                );
                write_i32_lane(&mut vd_copy, i, res);
            }
        } else {
            let rm = ((insn >> 16) & 0x1F) as usize;
            let index = ((((insn >> 11) & 1) << 1) | ((insn >> 21) & 1)) as usize;
            let m_elem = read_i32_lane(&fpsimd.vregs[rm], index);
            for i in 0..num_lanes {
                let res = do_sqrdmlah_s(
                    read_i32_lane(&vn_copy, i),
                    m_elem,
                    read_i32_lane(&vd_copy, i),
                    sub,
                );
                write_i32_lane(&mut vd_copy, i, res);
            }
        }
    }

    if q == 0 {
        vd_copy[8..16].fill(0);
    }
    fpsimd.vregs[rd] = vd_copy;
    true
}

/// Exact pure-Rust IEEE-754 binary16 (`u16` bits) to binary32 (`f32`) conversion.
#[inline]
pub fn f16_to_f32(h: u16) -> f32 {
    let sign = ((h as u32) & 0x8000) << 16;
    let exp = ((h >> 10) & 0x1F) as u32;
    let frac = (h & 0x03FF) as u32;

    if exp == 0 {
        if frac == 0 {
            return f32::from_bits(sign);
        }
        // Subnormal: (-1)^s * 2^-14 * (frac / 2^10)
        let mut m = frac;
        let mut e: u32 = 127 - 14;
        while (m & 0x0400) == 0 {
            m <<= 1;
            e -= 1;
        }
        m &= 0x03FF;
        return f32::from_bits(sign | (e << 23) | (m << 13));
    }

    if exp == 31 {
        if frac == 0 {
            return f32::from_bits(sign | 0x7F80_0000);
        }
        // Quiet NaN preserving payload
        return f32::from_bits(sign | 0x7FC0_0000 | (frac << 13));
    }

    let f32_exp = exp + (127 - 15);
    f32::from_bits(sign | (f32_exp << 23) | (frac << 13))
}

/// Exact pure-Rust IEEE-754 binary32 (`f32`) to binary16 (`u16` bits) conversion
/// with round-to-nearest-even.
#[inline]
pub fn f32_to_f16(val: f32) -> u16 {
    let bits = val.to_bits();
    let sign = ((bits >> 16) & 0x8000) as u16;
    let exp = ((bits >> 23) & 0xFF) as i32;
    let frac = bits & 0x007F_FFFF;

    if exp == 0xFF {
        if frac == 0 {
            return sign | 0x7C00; // Inf
        }
        return sign | 0x7E00 | ((frac >> 13) as u16); // qNaN
    }

    let h_exp = exp - 112; // unbiased + 15
    if h_exp >= 31 {
        return sign | 0x7C00; // Overflow -> Inf
    }

    if h_exp <= 0 {
        if h_exp < -10 {
            return sign; // Underflow -> signed zero
        }
        let mant = frac | 0x0080_0000;
        let shift = (14 - h_exp) as u32;
        let sub = mant >> shift;
        let rem_mask = (1u32 << shift) - 1;
        let rem = mant & rem_mask;
        let half = 1u32 << (shift - 1);
        let rounded = if rem > half || (rem == half && (sub & 1) != 0) {
            sub + 1
        } else {
            sub
        };
        return sign | (rounded as u16);
    }

    let h_frac = frac >> 13;
    let rem = frac & 0x1FFF;
    let half = 0x1000;
    let mut res = ((h_exp as u32) << 10) | h_frac;
    if rem > half || (rem == half && (res & 1) != 0) {
        res += 1;
    }
    if res >= 0x7C00 {
        return sign | 0x7C00;
    }
    sign | (res as u16)
}

#[inline]
fn read_f16_lane(v: &[u8; 16], lane: usize) -> f32 {
    let o = lane * 2;
    f16_to_f32(u16::from_le_bytes([v[o], v[o + 1]]))
}

#[inline]
fn write_f16_lane(v: &mut [u8; 16], lane: usize, val: f32) {
    let o = lane * 2;
    v[o..o + 2].copy_from_slice(&f32_to_f16(val).to_le_bytes());
}

#[inline]
fn read_f32_lane(v: &[u8; 16], lane: usize) -> f32 {
    let o = lane * 4;
    f32::from_le_bytes([v[o], v[o + 1], v[o + 2], v[o + 3]])
}

#[inline]
fn write_f32_lane(v: &mut [u8; 16], lane: usize, val: f32) {
    let o = lane * 4;
    v[o..o + 4].copy_from_slice(&val.to_le_bytes());
}

#[inline]
fn read_f64_lane(v: &[u8; 16], lane: usize) -> f64 {
    let o = lane * 8;
    f64::from_le_bytes([
        v[o],
        v[o + 1],
        v[o + 2],
        v[o + 3],
        v[o + 4],
        v[o + 5],
        v[o + 6],
        v[o + 7],
    ])
}

#[inline]
fn write_f64_lane(v: &mut [u8; 16], lane: usize, val: f64) {
    let o = lane * 8;
    v[o..o + 8].copy_from_slice(&val.to_le_bytes());
}

/// Emulate `FCADD` and `FCMLA` (vector and by-element, f16/f32/f64) [FEAT_FCMA].
pub fn emulate_fcma(uc: &mut UContext, insn: u32) -> bool {
    let is_fcadd = (insn & 0xbf20_ec00) == 0x2e00_e400;
    let is_fcmla_vec = (insn & 0xbf20_e400) == 0x2e00_c400;
    let is_fcmla_elem = (insn & 0xbf00_9400) == 0x2f00_1000;
    if !is_fcadd && !is_fcmla_vec && !is_fcmla_elem {
        return false;
    }

    let sz = (insn >> 22) & 3;
    if sz == 0 {
        return false;
    }
    let q = (insn >> 30) & 1;
    if sz == 3 && q == 0 {
        return false;
    }
    if is_fcmla_elem {
        if sz == 3 {
            return false;
        }
        // ARMv8.3-A FCMLA (by element):
        // - sz == 2 (f32): only 4S (Q == 1) with L (bit 21) == 0 is allocated.
        // - sz == 1 (f16): for 4H (Q == 0), H (bit 11) must be 0 (lane index 0..1).
        if sz == 2 && (q == 0 || ((insn >> 21) & 1) != 0) {
            return false;
        }
        if sz == 1 && q == 0 && ((insn >> 11) & 1) != 0 {
            return false;
        }
    }

    let fpsimd = match get_fpsimd_ctx(uc) {
        Some(ctx) => ctx,
        None => return false,
    };

    let rn = ((insn >> 5) & 0x1F) as usize;
    let rd = (insn & 0x1F) as usize;

    let mut vd_copy = fpsimd.vregs[rd];
    let vn_copy = fpsimd.vregs[rn];

    let elements: usize = match sz {
        1 => if q != 0 { 8 } else { 4 },
        2 => if q != 0 { 4 } else { 2 },
        3 => 2,
        _ => return false,
    };

    if is_fcadd {
        let rm = ((insn >> 16) & 0x1F) as usize;
        let vm_copy = fpsimd.vregs[rm];
        let rot = (insn >> 12) & 1;

        match sz {
            1 => {
                let mut i = 0;
                while i < elements {
                    let e0 = read_f16_lane(&vn_copy, i);
                    let m_hi = read_f16_lane(&vm_copy, i + 1);
                    let e1 = if rot != 0 { m_hi } else { -m_hi };
                    let e2 = read_f16_lane(&vn_copy, i + 1);
                    let m_lo = read_f16_lane(&vm_copy, i);
                    let e3 = if rot != 0 { -m_lo } else { m_lo };
                    write_f16_lane(&mut vd_copy, i, e0 + e1);
                    write_f16_lane(&mut vd_copy, i + 1, e2 + e3);
                    i += 2;
                }
            }
            2 => {
                let mut i = 0;
                while i < elements {
                    let e0 = read_f32_lane(&vn_copy, i);
                    let m_hi = read_f32_lane(&vm_copy, i + 1);
                    let e1 = if rot != 0 { m_hi } else { -m_hi };
                    let e2 = read_f32_lane(&vn_copy, i + 1);
                    let m_lo = read_f32_lane(&vm_copy, i);
                    let e3 = if rot != 0 { -m_lo } else { m_lo };
                    write_f32_lane(&mut vd_copy, i, e0 + e1);
                    write_f32_lane(&mut vd_copy, i + 1, e2 + e3);
                    i += 2;
                }
            }
            3 => {
                let mut i = 0;
                while i < elements {
                    let e0 = read_f64_lane(&vn_copy, i);
                    let m_hi = read_f64_lane(&vm_copy, i + 1);
                    let e1 = if rot != 0 { m_hi } else { -m_hi };
                    let e2 = read_f64_lane(&vn_copy, i + 1);
                    let m_lo = read_f64_lane(&vm_copy, i);
                    let e3 = if rot != 0 { -m_lo } else { m_lo };
                    write_f64_lane(&mut vd_copy, i, e0 + e1);
                    write_f64_lane(&mut vd_copy, i + 1, e2 + e3);
                    i += 2;
                }
            }
            _ => return false,
        }
    } else if is_fcmla_vec {
        let rm = ((insn >> 16) & 0x1F) as usize;
        let vm_copy = fpsimd.vregs[rm];
        let rot = (insn >> 11) & 3;
        let flip = (rot & 1) as usize;
        let neg_imag = ((rot >> 1) & 1) != 0;
        let neg_real = (flip != 0) ^ neg_imag;

        match sz {
            1 => {
                let mut i = 0;
                while i < elements {
                    let e2 = read_f16_lane(&vn_copy, i + flip);
                    let m_a = read_f16_lane(&vm_copy, i + flip);
                    let e1 = if neg_real { -m_a } else { m_a };
                    let m_b = read_f16_lane(&vm_copy, i + 1 - flip);
                    let e3 = if neg_imag { -m_b } else { m_b };
                    let d0 = read_f16_lane(&vd_copy, i) + e2 * e1;
                    let d1 = read_f16_lane(&vd_copy, i + 1) + e2 * e3;
                    write_f16_lane(&mut vd_copy, i, d0);
                    write_f16_lane(&mut vd_copy, i + 1, d1);
                    i += 2;
                }
            }
            2 => {
                let mut i = 0;
                while i < elements {
                    let e2 = read_f32_lane(&vn_copy, i + flip);
                    let m_a = read_f32_lane(&vm_copy, i + flip);
                    let e1 = if neg_real { -m_a } else { m_a };
                    let m_b = read_f32_lane(&vm_copy, i + 1 - flip);
                    let e3 = if neg_imag { -m_b } else { m_b };
                    let d0 = read_f32_lane(&vd_copy, i) + e2 * e1;
                    let d1 = read_f32_lane(&vd_copy, i + 1) + e2 * e3;
                    write_f32_lane(&mut vd_copy, i, d0);
                    write_f32_lane(&mut vd_copy, i + 1, d1);
                    i += 2;
                }
            }
            3 => {
                let mut i = 0;
                while i < elements {
                    let e2 = read_f64_lane(&vn_copy, i + flip);
                    let m_a = read_f64_lane(&vm_copy, i + flip);
                    let e1 = if neg_real { -m_a } else { m_a };
                    let m_b = read_f64_lane(&vm_copy, i + 1 - flip);
                    let e3 = if neg_imag { -m_b } else { m_b };
                    let d0 = read_f64_lane(&vd_copy, i) + e2 * e1;
                    let d1 = read_f64_lane(&vd_copy, i + 1) + e2 * e3;
                    write_f64_lane(&mut vd_copy, i, d0);
                    write_f64_lane(&mut vd_copy, i + 1, d1);
                    i += 2;
                }
            }
            _ => return false,
        }
    } else {
        // is_fcmla_elem
        let rot = (insn >> 13) & 3;
        let flip = (rot & 1) as usize;
        let neg_imag = ((rot >> 1) & 1) != 0;
        let neg_real = (flip != 0) ^ neg_imag;

        if sz == 1 {
            let rm = ((insn >> 16) & 0x1F) as usize;
            let index = ((((insn >> 11) & 1) << 1) | ((insn >> 21) & 1)) as usize;
            let vm_copy = fpsimd.vregs[rm];
            let mr = read_f16_lane(&vm_copy, 2 * index);
            let mi = read_f16_lane(&vm_copy, 2 * index + 1);
            let mut e1 = if flip != 0 { mi } else { mr };
            if neg_real {
                e1 = -e1;
            }
            let mut e3 = if flip != 0 { mr } else { mi };
            if neg_imag {
                e3 = -e3;
            }

            let mut i = 0;
            while i < elements {
                let e2 = read_f16_lane(&vn_copy, i + flip);
                let d0 = read_f16_lane(&vd_copy, i) + e2 * e1;
                let d1 = read_f16_lane(&vd_copy, i + 1) + e2 * e3;
                write_f16_lane(&mut vd_copy, i, d0);
                write_f16_lane(&mut vd_copy, i + 1, d1);
                i += 2;
            }
        } else if sz == 2 {
            let rm = ((insn >> 16) & 0x1F) as usize;
            let index = ((insn >> 11) & 1) as usize;
            let vm_copy = fpsimd.vregs[rm];
            let mr = read_f32_lane(&vm_copy, 2 * index);
            let mi = read_f32_lane(&vm_copy, 2 * index + 1);
            let mut e1 = if flip != 0 { mi } else { mr };
            if neg_real {
                e1 = -e1;
            }
            let mut e3 = if flip != 0 { mr } else { mi };
            if neg_imag {
                e3 = -e3;
            }

            let mut i = 0;
            while i < elements {
                let e2 = read_f32_lane(&vn_copy, i + flip);
                let d0 = read_f32_lane(&vd_copy, i) + e2 * e1;
                let d1 = read_f32_lane(&vd_copy, i + 1) + e2 * e3;
                write_f32_lane(&mut vd_copy, i, d0);
                write_f32_lane(&mut vd_copy, i + 1, d1);
                i += 2;
            }
        }
    }

    if q == 0 {
        vd_copy[8..16].fill(0);
    }
    fpsimd.vregs[rd] = vd_copy;
    true
}

/// Attempt to emulate one AArch64 instruction across all supported extensions.
///
/// # Safety
/// For LSE/LRCPC/LRCPC2 memory instructions, the address in the base register must be valid.
pub unsafe fn emulate_instruction(uc: &mut UContext, insn: u32) -> bool {
    emulate_lse(uc, insn)
        || emulate_dotprod(uc, insn)
        || emulate_rdm(uc, insn)
        || emulate_fcma(uc, insn)
}
