//! `liblse_compat` — Zero-dependency `no_std` LD_PRELOAD SIGILL emulator for
//! ARMv8.1-v8.4 instructions (LSE, LRCPC, LRCPC2, DotProd, RDM, FCMA) on
//! ARMv8.0-A CPUs.
//!
//! 1:1 Rust port of `env/liblse_compat/liblse_compat.c`.
//! Release builds (`panic = "abort"`) are strictly `#![no_std]` with a trapping
//! `#[panic_handler]`; unit tests compile and run cleanly on both x86_64 and
//! AArch64 hosts.

#![cfg_attr(all(not(test), panic = "abort"), no_std)]

pub mod abi;
pub mod emulate;

#[cfg(all(target_arch = "aarch64", any(target_os = "linux", target_os = "android")))]
mod syscalls;

#[cfg(all(not(test), panic = "abort"))]
#[panic_handler]
fn panic(_info: &core::panic::PanicInfo) -> ! {
    #[cfg(target_arch = "aarch64")]
    unsafe {
        core::arch::asm!("brk #0", options(noreturn));
    }
    #[cfg(not(target_arch = "aarch64"))]
    loop {
        core::hint::spin_loop();
    }
}

#[cfg(all(
    not(test),
    target_arch = "aarch64",
    any(target_os = "linux", target_os = "android")
))]
mod runtime {
    use core::ffi::c_void;
    use core::ptr::{addr_of, addr_of_mut};
    use core::sync::atomic::{fence, AtomicBool, AtomicI32, AtomicUsize, Ordering};

    use crate::abi::{
        GlibcSigHandler, GlibcSigaction, KernelSigHandler, KernelSigaction, SigActionFn,
        SigHandlerFn, UContext, HWCAP_EMULATED_MASK, RTLD_NEXT, SA_NODEFER, SA_SIGINFO, SIGILL,
        SIG_DFL, SIG_IGN,
    };
    use crate::emulate::emulate_instruction;
    use crate::syscalls::{
        dlsym, log_hex, log_raw, raw_rt_sigaction, read_at_hwcap, restore_sigill_and_reraise,
        set_errno,
    };

    // Protected by `USER_ACT_WRITER_LOCK` for `sigaction(SIGILL, ...)` callers.
    static mut OLD_SIGILL_ACT: GlibcSigaction = GlibcSigaction::zeroed();
    static USER_ACT_WRITER_LOCK: AtomicBool = AtomicBool::new(false);
    // Lock-free atomic seqlock shadow of `(handler.addr, sa_flags)` so `sigill_handler`
    // is 100% async-signal-safe and free of data races on `OLD_SIGILL_ACT`.
    static USER_ACT_SEQ: AtomicUsize = AtomicUsize::new(0);
    static USER_HANDLER_ADDR: AtomicUsize = AtomicUsize::new(SIG_DFL);
    static USER_HANDLER_FLAGS: AtomicI32 = AtomicI32::new(0);
    static HAS_USER_SIGILL_ACT: AtomicBool = AtomicBool::new(false);
    static mut SAVED_OLD_KSA: KernelSigaction = KernelSigaction::zeroed();
    static HAS_SAVED_OLD_KSA: AtomicBool = AtomicBool::new(false);
    static LSE_HANDLER_INSTALLED: AtomicBool = AtomicBool::new(false);
    static REAL_SIGACTION: AtomicUsize = AtomicUsize::new(0);

    fn load_user_handler_snapshot() -> Option<(usize, i32)> {
        if !HAS_USER_SIGILL_ACT.load(Ordering::Acquire) {
            return None;
        }
        let mut attempts = 0usize;
        while attempts < 64 {
            let s1 = USER_ACT_SEQ.load(Ordering::Acquire);
            if (s1 & 1) != 0 {
                core::hint::spin_loop();
                attempts += 1;
                continue;
            }
            let addr = USER_HANDLER_ADDR.load(Ordering::Relaxed);
            let flags = USER_HANDLER_FLAGS.load(Ordering::Relaxed);
            fence(Ordering::Acquire);
            let s2 = USER_ACT_SEQ.load(Ordering::Relaxed);
            if s1 == s2 {
                return Some((addr, flags));
            }
            attempts += 1;
        }
        None
    }

    unsafe extern "C" fn sigill_handler(sig: i32, info: *mut c_void, ucontext: *mut c_void) {
        let mut pc: usize = 0;
        let mut insn: u32 = 0;
        if !ucontext.is_null() {
            let uc = &mut *(ucontext as *mut UContext);
            pc = uc.uc_mcontext.pc as usize;
            if pc != 0 && pc.is_multiple_of(4) {
                insn = core::ptr::read_volatile(pc as *const u32);
                if emulate_instruction(uc, insn) {
                    uc.uc_mcontext.pc = uc.uc_mcontext.pc.wrapping_add(4);
                    return;
                }
            }
        }

        log_raw(b"[lse_compat] FATAL: unhandled SIGILL at PC=");
        log_hex(pc as u64);
        log_raw(b" INSN=");
        log_hex(insn as u64);
        log_raw(b"\n");

        let self_addr = sigill_handler as *const () as usize;

        // Pass-through to user-installed handler if registered via sigaction(SIGILL)
        if let Some((h_addr, sa_flags)) = load_user_handler_snapshot() {
            if h_addr == SIG_DFL || h_addr == SIG_IGN {
                // Never install SIG_IGN in the kernel for synchronous SIGILL (would uninstall
                // sigill_handler for other threads and cause an infinite fault loop).
                let mut restore = KernelSigaction::zeroed();
                restore.handler = KernelSigHandler { addr: SIG_DFL };
                restore_sigill_and_reraise(&restore);
                return;
            }
            if h_addr != self_addr {
                if (sa_flags & SA_SIGINFO) != 0 {
                    let f: SigActionFn = core::mem::transmute(h_addr);
                    f(sig, info, ucontext);
                    return;
                } else {
                    let f: SigHandlerFn = core::mem::transmute(h_addr);
                    f(sig);
                    return;
                }
            }
        }

        // Async-signal-safe fallback: restore saved kernel handler (or SIG_DFL) and re-raise SIGILL
        let mut restore = KernelSigaction::zeroed();
        if HAS_SAVED_OLD_KSA.load(Ordering::Acquire) {
            let saved = core::ptr::read(addr_of!(SAVED_OLD_KSA));
            if saved.handler.addr != self_addr {
                restore = saved;
            } else {
                restore.handler = KernelSigHandler { addr: SIG_DFL };
            }
        } else {
            restore.handler = KernelSigHandler { addr: SIG_DFL };
        }
        restore_sigill_and_reraise(&restore);
    }

    /// Intercepted libc `sigaction` symbol exported for `LD_PRELOAD`.
    ///
    /// # Safety
    /// Non-null `act` and `oldact` pointers must be valid, readable/writable `GlibcSigaction`
    /// pointers following POSIX `sigaction` semantics.
    #[no_mangle]
    pub unsafe extern "C" fn sigaction(
        signum: i32,
        act: *const GlibcSigaction,
        oldact: *mut GlibcSigaction,
    ) -> i32 {
        if signum == SIGILL && LSE_HANDLER_INSTALLED.load(Ordering::Acquire) {
            while USER_ACT_WRITER_LOCK
                .compare_exchange_weak(false, true, Ordering::Acquire, Ordering::Relaxed)
                .is_err()
            {
                core::hint::spin_loop();
            }
            if !oldact.is_null() {
                if HAS_USER_SIGILL_ACT.load(Ordering::Acquire) {
                    core::ptr::write(oldact, core::ptr::read(addr_of!(OLD_SIGILL_ACT)));
                } else {
                    let mut ga = GlibcSigaction::zeroed();
                    if HAS_SAVED_OLD_KSA.load(Ordering::Acquire) {
                        let saved = core::ptr::read(addr_of!(SAVED_OLD_KSA));
                        ga.handler = GlibcSigHandler {
                            addr: saved.handler.addr,
                        };
                        ga.sa_flags = saved.sa_flags as i32;
                        ga.sa_mask.__val[0] = saved.sa_mask;
                        ga.sa_restorer = saved.sa_restorer;
                    }
                    core::ptr::write(oldact, ga);
                }
            }
            if !act.is_null() {
                let new_act = core::ptr::read(act);
                core::ptr::write(addr_of_mut!(OLD_SIGILL_ACT), new_act);
                let seq = USER_ACT_SEQ.load(Ordering::Relaxed);
                USER_ACT_SEQ.store(seq.wrapping_add(1), Ordering::Relaxed);
                fence(Ordering::Release);
                USER_HANDLER_ADDR.store(new_act.handler.addr, Ordering::Relaxed);
                USER_HANDLER_FLAGS.store(new_act.sa_flags, Ordering::Relaxed);
                USER_ACT_SEQ.store(seq.wrapping_add(2), Ordering::Release);
                HAS_USER_SIGILL_ACT.store(true, Ordering::Release);
            }
            USER_ACT_WRITER_LOCK.store(false, Ordering::Release);
            return 0; // Keep kernel handler pointing to sigill_handler
        }

        let self_sigaction = sigaction as *const () as usize;
        let fn_addr = REAL_SIGACTION.load(Ordering::Acquire);
        if fn_addr != 0 && fn_addr != self_sigaction {
            let real_fn: unsafe extern "C" fn(
                i32,
                *const GlibcSigaction,
                *mut GlibcSigaction,
            ) -> i32 = core::mem::transmute(fn_addr);
            return real_fn(signum, act, oldact);
        }
        set_errno(38); // ENOSYS
        -1
    }

    unsafe extern "C" fn init_lse_compat() {
        // Pre-resolve libc `sigaction` during library initialization (outside any
        // signal handler context) so our interposed `sigaction()` stays async-signal-safe.
        let self_sigaction = sigaction as *const () as usize;
        if REAL_SIGACTION.load(Ordering::Acquire) == 0 {
            let sym = dlsym(RTLD_NEXT, c"sigaction".as_ptr().cast::<u8>());
            let candidate = sym as usize;
            if candidate != 0 && candidate != self_sigaction {
                REAL_SIGACTION.store(candidate, Ordering::Release);
            }
        }

        let hwcap = read_at_hwcap();
        if (hwcap & HWCAP_EMULATED_MASK) == HWCAP_EMULATED_MASK {
            log_raw(
                b"[lse_compat] SKIP: CPU natively supports all emulated ARMv8.1-v8.4 features\n",
            );
            return;
        }

        log_raw(b"[lse_compat] INIT: installing kernel SIGILL handler\n");

        let mut ksa = KernelSigaction::zeroed();
        ksa.handler = KernelSigHandler {
            k_handler: Some(sigill_handler),
        };
        ksa.sa_flags = (SA_SIGINFO | SA_NODEFER) as u64;
        ksa.sa_restorer = None;
        ksa.sa_mask = 0;

        core::ptr::write(addr_of_mut!(SAVED_OLD_KSA), KernelSigaction::zeroed());

        let ret = raw_rt_sigaction(SIGILL, &ksa, addr_of_mut!(SAVED_OLD_KSA));
        if ret != 0 {
            log_raw(b"[lse_compat] ERROR: raw_rt_sigaction failed with code: ");
            log_hex(ret as i64 as u64);
            log_raw(b"\n");
        } else {
            HAS_SAVED_OLD_KSA.store(true, Ordering::Release);
            LSE_HANDLER_INSTALLED.store(true, Ordering::Release);
            log_raw(b"[lse_compat] SUCCESS: SIGILL handler active in Linux kernel\n");
        }
    }

    #[used]
    #[link_section = ".init_array.00101"]
    static INIT_LSE_COMPAT: unsafe extern "C" fn() = init_lse_compat;
}

#[cfg(all(
    not(test),
    target_arch = "aarch64",
    any(target_os = "linux", target_os = "android")
))]
pub use runtime::sigaction;

#[cfg(test)]
#[allow(clippy::identity_op)]
mod tests {
    use super::abi::*;
    use super::emulate::*;

    fn make_ucontext_with_fpsimd() -> UContext {
        let mut uc = UContext::zeroed();
        let fpsimd_size = core::mem::size_of::<FpsimdCtxLocal>() as u32;
        uc.uc_mcontext.__reserved.0[0..4].copy_from_slice(&FPSIMD_MAGIC.to_ne_bytes());
        uc.uc_mcontext.__reserved.0[4..8].copy_from_slice(&fpsimd_size.to_ne_bytes());
        uc
    }

    fn set_vreg_u32(uc: &mut UContext, reg: usize, lanes: [u32; 4]) {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        for (i, val) in lanes.iter().enumerate() {
            ctx.vregs[reg][i * 4..i * 4 + 4].copy_from_slice(&val.to_le_bytes());
        }
    }

    fn get_vreg_u32(uc: &mut UContext, reg: usize) -> [u32; 4] {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        let mut out = [0u32; 4];
        for i in 0..4 {
            out[i] = u32::from_le_bytes([
                ctx.vregs[reg][i * 4],
                ctx.vregs[reg][i * 4 + 1],
                ctx.vregs[reg][i * 4 + 2],
                ctx.vregs[reg][i * 4 + 3],
            ]);
        }
        out
    }

    fn set_vreg_i16(uc: &mut UContext, reg: usize, lanes: [i16; 8]) {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        for (i, val) in lanes.iter().enumerate() {
            ctx.vregs[reg][i * 2..i * 2 + 2].copy_from_slice(&val.to_le_bytes());
        }
    }

    fn get_vreg_i16(uc: &mut UContext, reg: usize) -> [i16; 8] {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        let mut out = [0i16; 8];
        for i in 0..8 {
            out[i] = i16::from_le_bytes([ctx.vregs[reg][i * 2], ctx.vregs[reg][i * 2 + 1]]);
        }
        out
    }

    fn set_vreg_f16(uc: &mut UContext, reg: usize, lanes: [f32; 8]) {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        for (i, &val) in lanes.iter().enumerate() {
            ctx.vregs[reg][i * 2..i * 2 + 2].copy_from_slice(&f32_to_f16(val).to_le_bytes());
        }
    }

    fn get_vreg_f16(uc: &mut UContext, reg: usize) -> [f32; 8] {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        let mut out = [0.0f32; 8];
        for i in 0..8 {
            let bits = u16::from_le_bytes([ctx.vregs[reg][i * 2], ctx.vregs[reg][i * 2 + 1]]);
            out[i] = f16_to_f32(bits);
        }
        out
    }

    fn set_vreg_f32(uc: &mut UContext, reg: usize, lanes: [f32; 4]) {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        for (i, &val) in lanes.iter().enumerate() {
            ctx.vregs[reg][i * 4..i * 4 + 4].copy_from_slice(&val.to_le_bytes());
        }
    }

    fn get_vreg_f32(uc: &mut UContext, reg: usize) -> [f32; 4] {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        let mut out = [0.0f32; 4];
        for i in 0..4 {
            out[i] = f32::from_le_bytes([
                ctx.vregs[reg][i * 4],
                ctx.vregs[reg][i * 4 + 1],
                ctx.vregs[reg][i * 4 + 2],
                ctx.vregs[reg][i * 4 + 3],
            ]);
        }
        out
    }

    fn set_vreg_f64(uc: &mut UContext, reg: usize, lanes: [f64; 2]) {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        for (i, &val) in lanes.iter().enumerate() {
            ctx.vregs[reg][i * 8..i * 8 + 8].copy_from_slice(&val.to_le_bytes());
        }
    }

    fn get_vreg_f64(uc: &mut UContext, reg: usize) -> [f64; 2] {
        let ctx = get_fpsimd_ctx(uc).expect("fpsimd ctx");
        let mut out = [0.0f64; 2];
        for i in 0..2 {
            out[i] = f64::from_le_bytes([
                ctx.vregs[reg][i * 8],
                ctx.vregs[reg][i * 8 + 1],
                ctx.vregs[reg][i * 8 + 2],
                ctx.vregs[reg][i * 8 + 3],
                ctx.vregs[reg][i * 8 + 4],
                ctx.vregs[reg][i * 8 + 5],
                ctx.vregs[reg][i * 8 + 6],
                ctx.vregs[reg][i * 8 + 7],
            ]);
        }
        out
    }

    #[test]
    fn abi_struct_sizes_and_offsets_match_glibc_aarch64() {
        #[cfg(target_pointer_width = "64")]
        {
            use core::mem::{offset_of, size_of};
            assert_eq!(size_of::<GlibcSigaction>(), 152);
            assert_eq!(offset_of!(GlibcSigaction, handler), 0);
            assert_eq!(offset_of!(GlibcSigaction, sa_flags), 0x88);
            assert_eq!(offset_of!(GlibcSigaction, sa_restorer), 0x90);
            assert_eq!(offset_of!(UContext, uc_mcontext), 176);
            assert_eq!(
                offset_of!(UContext, uc_mcontext) + offset_of!(LseSigcontext, regs),
                184
            );
            assert_eq!(
                offset_of!(UContext, uc_mcontext) + offset_of!(LseSigcontext, sp),
                432
            );
            assert_eq!(
                offset_of!(UContext, uc_mcontext) + offset_of!(LseSigcontext, pc),
                440
            );
            assert_eq!(
                offset_of!(UContext, uc_mcontext) + offset_of!(LseSigcontext, __reserved),
                464
            );
            assert_eq!(size_of::<KernelSigaction>(), 32);
            assert_eq!(size_of::<FpsimdCtxLocal>(), 528);
        }
        assert_eq!(
            HWCAP_EMULATED_MASK,
            (1 << 8) | (1 << 12) | (1 << 14) | (1 << 15) | (1 << 20) | (1 << 26)
        );
    }

    #[test]
    fn get_fpsimd_ctx_walks_reserved_chain() {
        let mut uc = UContext::zeroed();
        assert!(get_fpsimd_ctx(&mut uc).is_none());

        // Dummy 32-byte record followed by FPSIMD record at offset 32
        uc.uc_mcontext.__reserved.0[0..4].copy_from_slice(&0x1234_5678u32.to_ne_bytes());
        uc.uc_mcontext.__reserved.0[4..8].copy_from_slice(&32u32.to_ne_bytes());
        let fpsimd_size = core::mem::size_of::<FpsimdCtxLocal>() as u32;
        uc.uc_mcontext.__reserved.0[32..36].copy_from_slice(&FPSIMD_MAGIC.to_ne_bytes());
        uc.uc_mcontext.__reserved.0[36..40].copy_from_slice(&fpsimd_size.to_ne_bytes());

        let ctx = get_fpsimd_ctx(&mut uc).expect("must find fpsimd at offset 32");
        assert_eq!(ctx.head.magic, FPSIMD_MAGIC);
        assert_eq!(ctx.head.size, fpsimd_size);
    }

    #[test]
    fn emulate_ldapr_all_sizes_and_sp_xzr() {
        let mut uc = UContext::zeroed();
        let mem64: u64 = 0x1122_3344_5566_7788;
        let ptr = &mem64 as *const u64 as u64;
        uc.uc_mcontext.regs[8] = ptr;

        // ldaprb w1, [x8] (sz=0, rn=8, rt=1)
        let insn_b = (0 << 30) | 0x38BF_C000 | (8 << 5) | 1;
        assert!(unsafe { emulate_lse(&mut uc, insn_b) });
        assert_eq!(uc.uc_mcontext.regs[1], 0x88);

        // ldaprh w2, [x8] (sz=1, rn=8, rt=2)
        let insn_h = (1 << 30) | 0x38BF_C000 | (8 << 5) | 2;
        assert!(unsafe { emulate_lse(&mut uc, insn_h) });
        assert_eq!(uc.uc_mcontext.regs[2], 0x7788);

        // ldapr w3, [x8] (sz=2, rn=8, rt=3)
        let insn_w = (2 << 30) | 0x38BF_C000 | (8 << 5) | 3;
        assert!(unsafe { emulate_lse(&mut uc, insn_w) });
        assert_eq!(uc.uc_mcontext.regs[3], 0x5566_7788);

        // ldapr x4, [sp] (sz=3, rn=31 -> SP, rt=4)
        uc.uc_mcontext.sp = ptr;
        let insn_x_sp = (3 << 30) | 0x38BF_C000 | (31 << 5) | 4;
        assert!(unsafe { emulate_lse(&mut uc, insn_x_sp) });
        assert_eq!(uc.uc_mcontext.regs[4], 0x1122_3344_5566_7788);

        // ldapr xzr, [x8] (rt=31 discarded cleanly)
        let insn_xzr = (3 << 30) | 0x38BF_C000 | (8 << 5) | 31;
        assert!(unsafe { emulate_lse(&mut uc, insn_xzr) });
    }

    fn enc_lse_op(sz: u32, rs: u32, opc: u32, rn: u32, rt: u32) -> u32 {
        (sz << 30) | (0x38 << 24) | (3 << 22) | (1 << 21) | (rs << 16) | (opc << 12) | (rn << 5) | rt
    }

    #[test]
    fn emulate_lse_atomic_ops_all_9_opcodes_and_sizes() {
        let mut uc = UContext::zeroed();

        // 64-bit LDADDAL x9, x8, [x8] -> matches exact crash_suppressor insn 0xF8E9_0108
        let mut val64: u64 = 100;
        uc.uc_mcontext.regs[8] = &mut val64 as *mut u64 as u64;
        uc.uc_mcontext.regs[9] = 23;
        let ldaddal = enc_lse_op(3, 9, 0, 8, 8);
        assert_eq!(ldaddal, 0xF8E9_0108);
        assert!(unsafe { emulate_lse(&mut uc, ldaddal) });
        assert_eq!(uc.uc_mcontext.regs[8], 100);
        assert_eq!(val64, 123);

        // 32-bit ops on mem32 via x0 = addr, w1 = operand, w2 = old
        let mut val32: u32 = 0x0F0F_00F0;
        uc.uc_mcontext.regs[0] = &mut val32 as *mut u32 as u64;

        // LDCLR (opc=1): val &= !s
        uc.uc_mcontext.regs[1] = 0x000F_00FF;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 1, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 0x0F0F_00F0);
        assert_eq!(val32, 0x0F00_0000);

        // LDEOR (opc=2): val ^= s
        uc.uc_mcontext.regs[1] = 0x0F00_00AA;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 2, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 0x0F00_0000);
        assert_eq!(val32, 0x0000_00AA);

        // LDSET (opc=3): val |= s
        uc.uc_mcontext.regs[1] = 0x0000_0500;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 3, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 0x0000_00AA);
        assert_eq!(val32, 0x0000_05AA);

        // LDSMAX (opc=4, signed): -5 vs 3 -> 3
        val32 = (-5i32) as u32;
        uc.uc_mcontext.regs[1] = 3;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 4, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2] as u32, (-5i32) as u32);
        assert_eq!(val32, 3);

        // LDSMIN (opc=5, signed): 3 vs -10 -> -10
        uc.uc_mcontext.regs[1] = (-10i32) as u32 as u64;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 5, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 3);
        assert_eq!(val32, (-10i32) as u32);

        // LDUMAX (opc=6, unsigned): 10 vs 0x8000_0000 -> 0x8000_0000
        val32 = 10;
        uc.uc_mcontext.regs[1] = 0x8000_0000;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 6, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 10);
        assert_eq!(val32, 0x8000_0000);

        // LDUMIN (opc=7, unsigned): 0x8000_0000 vs 42 -> 42
        uc.uc_mcontext.regs[1] = 42;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 7, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 0x8000_0000);
        assert_eq!(val32, 42);

        // SWP (opc=8): exchange 42 with 999
        uc.uc_mcontext.regs[1] = 999;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 8, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 42);
        assert_eq!(val32, 999);

        // Invalid opc=9 rejected
        assert!(!unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 9, 0, 2)) });

        // 8-bit STADD alias (rt=31) & 16-bit SWP
        let mut val8: u8 = 250;
        uc.uc_mcontext.regs[0] = &mut val8 as *mut u8 as u64;
        uc.uc_mcontext.regs[1] = 10;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(0, 1, 0, 0, 31)) });
        assert_eq!(val8, 4); // wraps in u8

        let mut val16: u16 = 0x1234;
        uc.uc_mcontext.regs[0] = &mut val16 as *mut u16 as u64;
        uc.uc_mcontext.regs[1] = 0xABCD;
        assert!(unsafe { emulate_lse(&mut uc, enc_lse_op(1, 1, 8, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 0x1234);
        assert_eq!(val16, 0xABCD);
    }

    #[test]
    fn emulate_lse_cas_and_casp_64_and_128() {
        let mut uc = UContext::zeroed();

        // CAS 32-bit hit and miss
        let mut val32: u32 = 0xCAFE_BABE;
        uc.uc_mcontext.regs[0] = &mut val32 as *mut u32 as u64;
        uc.uc_mcontext.regs[1] = 0xDEAD_BEEF; // wrong expected
        uc.uc_mcontext.regs[2] = 0x1111_2222;
        let cas32 = (2 << 30) | (0x08 << 24) | (1 << 23) | (1 << 22) | (1 << 21)
            | (1 << 16) | (1 << 15) | (0x1F << 10) | (0 << 5) | 2;
        assert!(unsafe { emulate_lse(&mut uc, cas32) });
        assert_eq!(uc.uc_mcontext.regs[1], 0xCAFE_BABE); // got actual old value
        assert_eq!(val32, 0xCAFE_BABE); // memory unchanged

        // Now expected matches
        assert!(unsafe { emulate_lse(&mut uc, cas32) });
        assert_eq!(uc.uc_mcontext.regs[1], 0xCAFE_BABE);
        assert_eq!(val32, 0x1111_2222);

        // CASP 64-bit (pair of 32-bit regs: w2,w3 vs w4,w5 at [x0])
        #[repr(align(8))]
        struct Aligned64([u32; 2]);
        let mut pair64 = Aligned64([0xAAAA_0001, 0xBBBB_0002]);
        uc.uc_mcontext.regs[0] = pair64.0.as_mut_ptr() as u64;
        uc.uc_mcontext.regs[2] = 0xAAAA_0001;
        uc.uc_mcontext.regs[3] = 0xBBBB_0002;
        uc.uc_mcontext.regs[4] = 0xCCCC_0003;
        uc.uc_mcontext.regs[5] = 0xDDDD_0004;
        let casp64 = (0 << 30) | (0x08 << 24) | (1 << 22) | (1 << 21)
            | (2 << 16) | (1 << 15) | (0x1F << 10) | (0 << 5) | 4;
        assert!(unsafe { emulate_lse(&mut uc, casp64) });
        assert_eq!(pair64.0, [0xCCCC_0003, 0xDDDD_0004]);
        assert_eq!(uc.uc_mcontext.regs[2], 0xAAAA_0001);
        assert_eq!(uc.uc_mcontext.regs[3], 0xBBBB_0002);

        // CASP 128-bit (pair of 64-bit regs: x2,x3 vs x4,x5 at [x0])
        #[repr(align(16))]
        struct Aligned128([u64; 2]);
        let mut pair128 = Aligned128([0x0123_4567_89AB_CDEF, 0xFEDC_BA98_7654_3210]);
        uc.uc_mcontext.regs[0] = pair128.0.as_mut_ptr() as u64;
        let casp128 = (1 << 30) | (0x08 << 24) | (1 << 22) | (1 << 21)
            | (2 << 16) | (1 << 15) | (0x1F << 10) | (0 << 5) | 4;

        // Miss first
        uc.uc_mcontext.regs[2] = 0x0123_4567_89AB_CDEF;
        uc.uc_mcontext.regs[3] = 0; // mismatch
        uc.uc_mcontext.regs[4] = 0x1111_1111_1111_1111;
        uc.uc_mcontext.regs[5] = 0x2222_2222_2222_2222;
        assert!(unsafe { emulate_lse(&mut uc, casp128) });
        assert_eq!(pair128.0, [0x0123_4567_89AB_CDEF, 0xFEDC_BA98_7654_3210]);
        assert_eq!(uc.uc_mcontext.regs[2], 0x0123_4567_89AB_CDEF);
        assert_eq!(uc.uc_mcontext.regs[3], 0xFEDC_BA98_7654_3210);

        // Hit second (rs/rs+1 now hold actual values)
        assert!(unsafe { emulate_lse(&mut uc, casp128) });
        assert_eq!(pair128.0, [0x1111_1111_1111_1111, 0x2222_2222_2222_2222]);
        assert_eq!(uc.uc_mcontext.regs[2], 0x0123_4567_89AB_CDEF);
        assert_eq!(uc.uc_mcontext.regs[3], 0xFEDC_BA98_7654_3210);
    }

    fn enc_lrcpc2(sz: u32, opc: u32, simm9: i32, rn: u32, rt: u32) -> u32 {
        (sz << 30)
            | (0x19 << 24)
            | (opc << 22)
            | (((simm9 as u32) & 0x1FF) << 12)
            | (rn << 5)
            | rt
    }

    #[test]
    fn emulate_lrcpc2_ldapur_stlur_signed_and_negative_offset() {
        let mut uc = UContext::zeroed();
        #[repr(align(8))]
        struct AlignedBuf([u8; 32]);
        let mut buf = AlignedBuf([0u8; 32]);
        let mid_ptr = unsafe { buf.0.as_mut_ptr().add(16) } as u64;
        uc.uc_mcontext.regs[0] = mid_ptr;

        // STLUR x1, [x0, #-8] (sz=3, opc=0, simm9=-8)
        uc.uc_mcontext.regs[1] = 0x1122_3344_5566_7788;
        assert!(unsafe { emulate_lse(&mut uc, enc_lrcpc2(3, 0, -8, 0, 1)) });
        assert_eq!(
            u64::from_le_bytes(buf.0[8..16].try_into().unwrap()),
            0x1122_3344_5566_7788
        );

        // LDAPUR x2, [x0, #-8] (sz=3, opc=1, simm9=-8)
        assert!(unsafe { emulate_lse(&mut uc, enc_lrcpc2(3, 1, -8, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 0x1122_3344_5566_7788);

        // Signed loads: store -5i8 (0xFB) at offset +4
        unsafe { core::ptr::write(buf.0.as_mut_ptr().add(20), (-5i8) as u8) };
        // LDAPURSB x3, [x0, #4] (sz=0, opc=2 -> 64-bit sign-extended)
        assert!(unsafe { emulate_lse(&mut uc, enc_lrcpc2(0, 2, 4, 0, 3)) });
        assert_eq!(uc.uc_mcontext.regs[3], (-5i64) as u64);

        // LDAPURSB w4, [x0, #4] (sz=0, opc=3 -> 32-bit sign-extended into W4)
        assert!(unsafe { emulate_lse(&mut uc, enc_lrcpc2(0, 3, 4, 0, 4)) });
        assert_eq!(uc.uc_mcontext.regs[4], ((-5i32) as u32) as u64);

        // Invalid encodings: opc=2 sz=3, opc=3 sz=2
        assert!(!unsafe { emulate_lse(&mut uc, enc_lrcpc2(3, 2, 0, 0, 1)) });
        assert!(!unsafe { emulate_lse(&mut uc, enc_lrcpc2(2, 3, 0, 0, 1)) });
    }

    #[test]
    fn emulate_sdot_and_udot_vector_and_element() {
        let mut uc = make_ucontext_with_fpsimd();

        // SDOT v0.4s, v1.16b, v2.16b (Q=1, U=0)
        set_vreg_u32(&mut uc, 0, [10, 20, 30, 40]);
        {
            let ctx = get_fpsimd_ctx(&mut uc).unwrap();
            // lane 0: [1, -2, 3, -4] . [5, 6, 7, 8] = 5 - 12 + 21 - 32 = -18 -> 10 + (-18) = -8
            ctx.vregs[1][0..4].copy_from_slice(&[1, (-2i8) as u8, 3, (-4i8) as u8]);
            ctx.vregs[2][0..4].copy_from_slice(&[5, 6, 7, 8]);
            // lane 1: [10, 10, 10, 10] . [1, 2, 3, 4] = 100 -> 20 + 100 = 120
            ctx.vregs[1][4..8].copy_from_slice(&[10, 10, 10, 10]);
            ctx.vregs[2][4..8].copy_from_slice(&[1, 2, 3, 4]);
        }
        let sdot_vec = (1 << 30) | (0 << 29) | 0x0e80_9400 | (2 << 16) | (1 << 5) | 0;
        assert!(emulate_dotprod(&mut uc, sdot_vec));
        let out = get_vreg_u32(&mut uc, 0);
        assert_eq!(out[0] as i32, -8);
        assert_eq!(out[1] as i32, 120);
        assert_eq!(out[2] as i32, 30);
        assert_eq!(out[3] as i32, 40);

        // UDOT v3.2s, v1.8b, v2.4b[1] (Q=0 -> clears upper 64 bits, U=1, index=1: h=0, l=1)
        set_vreg_u32(&mut uc, 3, [1, 2, 0xFFFF_FFFF, 0xFFFF_FFFF]);
        {
            let ctx = get_fpsimd_ctx(&mut uc).unwrap();
            ctx.vregs[1][0..4].copy_from_slice(&[200, 1, 0, 0]);
            ctx.vregs[1][4..8].copy_from_slice(&[10, 20, 30, 40]);
            ctx.vregs[2][4..8].copy_from_slice(&[2, 3, 4, 5]); // index 1
        }
        let udot_elem = (0 << 30) | (1 << 29) | 0x0f80_e000 | (1 << 21) | (2 << 16) | (0 << 11) | (1 << 5) | 3;
        assert!(emulate_dotprod(&mut uc, udot_elem));
        let out3 = get_vreg_u32(&mut uc, 3);
        assert_eq!(out3[0], 1 + 200 * 2 + 1 * 3); // 404
        assert_eq!(out3[1], 2 + 10 * 2 + 20 * 3 + 30 * 4 + 40 * 5); // 402
        assert_eq!(out3[2], 0);
        assert_eq!(out3[3], 0);
    }

    #[test]
    fn emulate_rdm_sqrdmlah_and_sqrdmlsh_rounding_and_saturation() {
        // Direct math saturation checks
        assert_eq!(do_sqrdmlah_h(-32768, -32768, 0, false), 32767);
        assert_eq!(do_sqrdmlah_h(-32768, -32768, -32768, true), -32768);
        assert_eq!(do_sqrdmlah_s(i32::MIN, i32::MIN, 0, false), i32::MAX);
        assert_eq!(do_sqrdmlah_s(i32::MIN, i32::MIN, i32::MIN, true), i32::MIN);

        // Vector SQRDMLAH v0.4h, v1.4h, v2.4h (Q=0, sz=1, sub=0)
        let mut uc = make_ucontext_with_fpsimd();
        set_vreg_i16(&mut uc, 0, [100, -100, 0, 0, 999, 999, 999, 999]);
        set_vreg_i16(&mut uc, 1, [16384, 16384, -32768, 0, 0, 0, 0, 0]);
        set_vreg_i16(&mut uc, 2, [16384, -16384, -32768, 0, 0, 0, 0, 0]);
        // 16384 * 16384 = 2^28 -> (2^28 + 100*2^15 + 2^14) >> 15 = 8192 + 100 = 8292
        let sqrdmlah_4h = (0 << 30) | 0x2e00_8400 | (1 << 22) | (2 << 16) | (0 << 11) | (1 << 5) | 0;
        assert!(emulate_rdm(&mut uc, sqrdmlah_4h));
        let out = get_vreg_i16(&mut uc, 0);
        assert_eq!(out[0], 8292);
        assert_eq!(out[1], -8292);
        assert_eq!(out[2], 32767); // saturated
        assert_eq!(out[3], 0);
        assert_eq!(out[4..8], [0, 0, 0, 0]); // Q=0 zeros high 64 bits

        // By-element SQRDMLSH v3.4s, v4.4s, v5.s[2] (Q=1, sz=2, sub=1, index=2 -> bit11=1, bit21=0)
        set_vreg_u32(&mut uc, 3, [1000, 0, 0, 0]);
        set_vreg_u32(&mut uc, 4, [1 << 30, 0, 0, 0]);
        set_vreg_u32(&mut uc, 5, [0, 0, 1 << 30, 0]); // index 2 = 2^30
        // prod = -(2^30 * 2^30) = -2^60; ret = (-2^60 + 1000*2^31 + 2^30) >> 31 = -2^29 + 1000
        let sqrdmlsh_4s_elem = (1 << 30)
            | 0x2f00_d000
            | (2 << 22)
            | (0 << 21)
            | (5 << 16)
            | (1 << 13)
            | (1 << 11)
            | (4 << 5)
            | 3;
        assert!(emulate_rdm(&mut uc, sqrdmlsh_4s_elem));
        let out3 = get_vreg_u32(&mut uc, 3);
        assert_eq!(out3[0] as i32, 1000 - (1 << 29));
    }

    #[test]
    fn ieee754_f16_roundtrip_and_rounding_edge_cases() {
        assert_eq!(f32_to_f16(0.0), 0x0000);
        assert_eq!(f32_to_f16(-0.0), 0x8000);
        assert_eq!(f32_to_f16(1.0), 0x3C00);
        assert_eq!(f32_to_f16(-2.0), 0xC000);
        assert_eq!(f32_to_f16(65504.0), 0x7BFF);
        assert_eq!(f32_to_f16(65520.0), 0x7C00); // ties to even -> Inf
        assert_eq!(f32_to_f16(f32::INFINITY), 0x7C00);
        assert_eq!(f32_to_f16(f32::NEG_INFINITY), 0xFC00);
        assert!(f16_to_f32(f32_to_f16(f32::NAN)).is_nan());

        // Subnormals
        let smallest_sub = f16_to_f32(0x0001);
        assert_eq!(smallest_sub, 2.0f32.powi(-24));
        assert_eq!(f32_to_f16(smallest_sub), 0x0001);
        assert_eq!(f32_to_f16(2.0f32.powi(-25)), 0x0000); // exact tie to even (0)
        assert_eq!(f16_to_f32(0x03FF), 1023.0 * 2.0f32.powi(-24));

        // Round-to-nearest-even ties
        assert_eq!(f32_to_f16(1.0 + 2.0f32.powi(-11)), 0x3C00); // tie -> even (0)
        assert_eq!(f32_to_f16(1.0 + 2.0f32.powi(-10) + 2.0f32.powi(-11)), 0x3C02); // tie -> even (2)
    }

    #[test]
    fn emulate_fcma_fcadd_and_fcmla_f16_f32_f64() {
        let mut uc = make_ucontext_with_fpsimd();

        // 1. FCADD v0.4s, v1.4s, v2.4s, #90 (Q=1, sz=2, rot=0): (a+bi) + i*(c+di) = (a-d) + (b+c)i
        set_vreg_f32(&mut uc, 1, [1.0, 2.0, 10.0, 20.0]);
        set_vreg_f32(&mut uc, 2, [3.0, 4.0, 5.0, 6.0]);
        let fcadd_4s_90 = (1 << 30) | 0x2e00_e400 | (2 << 22) | (2 << 16) | (0 << 12) | (1 << 5) | 0;
        assert!(emulate_fcma(&mut uc, fcadd_4s_90));
        assert_eq!(get_vreg_f32(&mut uc, 0), [-3.0, 5.0, 4.0, 25.0]);

        // 2. FCADD v0.2d, v1.2d, v2.2d, #270 (Q=1, sz=3, rot=1): (a+bi) - i*(c+di) = (a+d) + (b-c)i
        set_vreg_f64(&mut uc, 1, [1.5, 2.5]);
        set_vreg_f64(&mut uc, 2, [3.0, 4.0]);
        let fcadd_2d_270 = (1 << 30) | 0x2e00_e400 | (3 << 22) | (2 << 16) | (1 << 12) | (1 << 5) | 0;
        assert!(emulate_fcma(&mut uc, fcadd_2d_270));
        assert_eq!(get_vreg_f64(&mut uc, 0), [5.5, -0.5]);

        // 3. Full complex multiply via two FCMLA vector passes (f16, Q=0 -> 4h):
        // (2 + 3i) * (4 + 5i) = (8 - 15) + (10 + 12)i = -7 + 22i
        set_vreg_f16(&mut uc, 0, [0.0, 0.0, 0.0, 0.0, 99.0, 99.0, 99.0, 99.0]);
        set_vreg_f16(&mut uc, 1, [2.0, 3.0, 1.0, -1.0, 0.0, 0.0, 0.0, 0.0]);
        set_vreg_f16(&mut uc, 2, [4.0, 5.0, 2.0, 3.0, 0.0, 0.0, 0.0, 0.0]);
        let fcmla_4h_0 = (0 << 30) | 0x2e00_c400 | (1 << 22) | (2 << 16) | (0 << 11) | (1 << 5) | 0;
        let fcmla_4h_90 = (0 << 30) | 0x2e00_c400 | (1 << 22) | (2 << 16) | (1 << 11) | (1 << 5) | 0;
        assert!(emulate_fcma(&mut uc, fcmla_4h_0));
        assert!(emulate_fcma(&mut uc, fcmla_4h_90));
        let out_h = get_vreg_f16(&mut uc, 0);
        assert_eq!(&out_h[0..4], &[-7.0, 22.0, 5.0, 1.0]);
        assert_eq!(&out_h[4..8], &[0.0, 0.0, 0.0, 0.0]); // Q=0 zeros upper 64 bits

        // 4. FCMLA by-element (f32, Q=1, index=1):
        // v1 = [(1+2i), (3+4i)], v2[1] = (2+5i)
        // (1+2i)*(2+5i) = -8 + 9i, (3+4i)*(2+5i) = -14 + 23i
        set_vreg_f32(&mut uc, 0, [0.0, 0.0, 0.0, 0.0]);
        set_vreg_f32(&mut uc, 1, [1.0, 2.0, 3.0, 4.0]);
        set_vreg_f32(&mut uc, 2, [99.0, 99.0, 2.0, 5.0]);
        let fcmla_elem_0 = (1 << 30) | 0x2f00_1000 | (2 << 22) | (2 << 16) | (0 << 13) | (1 << 11) | (1 << 5) | 0;
        let fcmla_elem_90 = (1 << 30) | 0x2f00_1000 | (2 << 22) | (2 << 16) | (1 << 13) | (1 << 11) | (1 << 5) | 0;
        assert!(emulate_fcma(&mut uc, fcmla_elem_0));
        assert!(emulate_fcma(&mut uc, fcmla_elem_90));
        assert_eq!(get_vreg_f32(&mut uc, 0), [-8.0, 9.0, -14.0, 23.0]);
    }

    #[test]
    fn unknown_instructions_are_rejected() {
        let mut uc = make_ucontext_with_fpsimd();
        for &insn in &[0x0000_0000u32, 0xD503_201F, 0xD65F_03C0, 0xD280_0000, 0xFFFF_FFFF] {
            assert!(
                !unsafe { emulate_instruction(&mut uc, insn) },
                "unexpectedly emulated insn 0x{:08x}",
                insn
            );
        }

        // Invalid LSE op_bits=9 with NULL base pointer must be rejected BEFORE dereferencing memory.
        uc.uc_mcontext.regs[0] = 0;
        let bad_lse_op = enc_lse_op(2, 1, 9, 0, 2);
        assert!(!unsafe { emulate_lse(&mut uc, bad_lse_op) });

        // Bit 31 == 1 matches ARMv8.0 LDXP/STXP (e.g. ldxp x2, xzr, [x0]), NOT CASP.
        let ldxp_rt2_xzr = (1u32 << 31) | (1 << 30) | (0x08 << 24) | (1 << 22) | (1 << 21)
            | (0x1F << 16) | (0x1F << 10) | (0 << 5) | 2;
        assert!(!unsafe { emulate_lse(&mut uc, ldxp_rt2_xzr) });

        // Unallocated FCMLA by-element encodings:
        // - sz=2 with Q=0 (.2s)
        let bad_fcmla_2s = (0 << 30) | 0x2f00_1000 | (2 << 22) | (2 << 16) | (1 << 5) | 0;
        assert!(!emulate_fcma(&mut uc, bad_fcmla_2s));
        // - sz=2 with Q=1, L=1 (bit 21 set)
        let bad_fcmla_4s_l1 = (1 << 30) | 0x2f00_1000 | (2 << 22) | (1 << 21) | (2 << 16) | (1 << 5) | 0;
        assert!(!emulate_fcma(&mut uc, bad_fcmla_4s_l1));
        // - sz=1 with Q=0 (.4h), H=1 (bit 11 set)
        let bad_fcmla_4h_h1 = (0 << 30) | 0x2f00_1000 | (1 << 22) | (2 << 16) | (1 << 11) | (1 << 5) | 0;
        assert!(!emulate_fcma(&mut uc, bad_fcmla_4h_h1));

        // Valid FCMLA by-element f16 .4h with index=1 (L=1, H=0) and Rm=v16 (5-bit register)
        set_vreg_f16(&mut uc, 0, [0.0; 8]);
        set_vreg_f16(&mut uc, 1, [2.0, 3.0, 1.0, 0.0, 0.0, 0.0, 0.0, 0.0]);
        set_vreg_f16(&mut uc, 16, [0.0, 0.0, 4.0, 5.0, 0.0, 0.0, 0.0, 0.0]);
        let fcmla_4h_v16_idx1_0 = (0 << 30) | 0x2f00_1000 | (1 << 22) | (1 << 21) | (16 << 16) | (0 << 13) | (1 << 5) | 0;
        let fcmla_4h_v16_idx1_90 = (0 << 30) | 0x2f00_1000 | (1 << 22) | (1 << 21) | (16 << 16) | (1 << 13) | (1 << 5) | 0;
        assert!(emulate_fcma(&mut uc, fcmla_4h_v16_idx1_0));
        assert!(emulate_fcma(&mut uc, fcmla_4h_v16_idx1_90));
        assert_eq!(&get_vreg_f16(&mut uc, 0)[0..4], &[-7.0, 22.0, 4.0, 5.0]);
    }

    #[test]
    fn rejects_odd_casp_registers_and_null_or_misaligned_atomics() {
        let mut uc = UContext::zeroed();
        #[repr(align(16))]
        struct Aligned32([u8; 32]);
        let mut mem = Aligned32([0u8; 32]);
        let aligned_ptr = mem.0.as_mut_ptr() as u64;
        let misaligned_ptr = aligned_ptr + 1;

        // Odd Rs=3 in CASP 64-bit must be rejected as UNALLOCATED
        uc.uc_mcontext.regs[0] = aligned_ptr;
        let casp_odd_rs = (0 << 30) | (0x08 << 24) | (1 << 22) | (1 << 21)
            | (3 << 16) | (1 << 15) | (0x1F << 10) | (0 << 5) | 4;
        assert!(!unsafe { emulate_lse(&mut uc, casp_odd_rs) });

        // Odd Rt=5 in CASP 128-bit must be rejected as UNALLOCATED
        let casp_odd_rt = (1 << 30) | (0x08 << 24) | (1 << 22) | (1 << 21)
            | (2 << 16) | (1 << 15) | (0x1F << 10) | (0 << 5) | 5;
        assert!(!unsafe { emulate_lse(&mut uc, casp_odd_rt) });

        // Misaligned atomic LDADD/CAS/CASP must be rejected before dereference
        uc.uc_mcontext.regs[0] = misaligned_ptr;
        assert!(!unsafe { emulate_lse(&mut uc, enc_lse_op(2, 1, 0, 0, 2)) });
        let cas32 = (2 << 30) | (0x08 << 24) | (1 << 23) | (1 << 22) | (1 << 21)
            | (1 << 16) | (1 << 15) | (0x1F << 10) | (0 << 5) | 2;
        assert!(!unsafe { emulate_lse(&mut uc, cas32) });
        let casp128 = (1 << 30) | (0x08 << 24) | (1 << 22) | (1 << 21)
            | (2 << 16) | (1 << 15) | (0x1F << 10) | (0 << 5) | 4;
        assert!(!unsafe { emulate_lse(&mut uc, casp128) });

        // NULL base pointer rejected for LDAPR / STLUR / LDADD / CAS
        uc.uc_mcontext.regs[0] = 0;
        let ldapr_x = (3 << 30) | 0x38BF_C000 | (0 << 5) | 1;
        assert!(!unsafe { emulate_lse(&mut uc, ldapr_x) });
        assert!(!unsafe { emulate_lse(&mut uc, enc_lrcpc2(3, 0, 0, 0, 1)) });
        assert!(!unsafe { emulate_lse(&mut uc, enc_lse_op(0, 1, 0, 0, 2)) });
        assert!(!unsafe { emulate_lse(&mut uc, cas32) });

        // Unaligned STLUR + LDAPUR + LDAPR still succeed safely via unaligned path
        uc.uc_mcontext.regs[0] = misaligned_ptr;
        uc.uc_mcontext.regs[1] = 0x1122_3344_5566_7788;
        assert!(unsafe { emulate_lse(&mut uc, enc_lrcpc2(3, 0, 0, 0, 1)) });
        assert!(unsafe { emulate_lse(&mut uc, enc_lrcpc2(3, 1, 0, 0, 2)) });
        assert_eq!(uc.uc_mcontext.regs[2], 0x1122_3344_5566_7788);
        assert!(unsafe { emulate_lse(&mut uc, (3 << 30) | 0x38BF_C000 | (0 << 5) | 3) });
        assert_eq!(uc.uc_mcontext.regs[3], 0x1122_3344_5566_7788);
    }

    #[test]
    fn abi_helpers_reject_corrupt_fpsimd_and_oob_registers() {
        let mut uc = UContext::zeroed();
        // Out-of-range reg index (>31) must not panic
        assert_eq!(get_reg(&uc, 99, false), 0);
        set_reg(&mut uc, 99, 0xDEAD_BEEF, 3);

        // Truncated FPSIMD record (size < sizeof(FpsimdCtxLocal)) must be rejected
        uc.uc_mcontext.__reserved.0[0..4].copy_from_slice(&FPSIMD_MAGIC.to_ne_bytes());
        uc.uc_mcontext.__reserved.0[4..8].copy_from_slice(&16u32.to_ne_bytes());
        assert!(get_fpsimd_ctx(&mut uc).is_none());

        // Malformed tiny dummy record (size = 4 < hdr_size) must terminate cleanly
        uc.uc_mcontext.__reserved.0[0..4].copy_from_slice(&0x1234_5678u32.to_ne_bytes());
        uc.uc_mcontext.__reserved.0[4..8].copy_from_slice(&4u32.to_ne_bytes());
        assert!(get_fpsimd_ctx(&mut uc).is_none());
    }
}
