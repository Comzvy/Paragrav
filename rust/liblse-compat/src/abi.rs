//! Exact Linux AArch64 glibc and kernel ABI definitions for `liblse_compat`.
//!
//! Layout matches `modules/core/glibc/libc.so.6` and Linux AArch64 `ucontext_t`
//! / `rt_sigaction` byte-for-byte, verified by compile-time `const` assertions
//! on all 64-bit targets.

use core::ffi::c_void;

pub const SIGILL: i32 = 4;
pub const SA_SIGINFO: i32 = 0x0000_0004;
pub const SA_NODEFER: i32 = 0x4000_0000;
pub const SIG_DFL: usize = 0;
pub const SIG_IGN: usize = 1;

pub const AT_HWCAP: u64 = 16;
pub const RTLD_NEXT: *mut c_void = (-1isize) as *mut c_void;

/// Linux AArch64 `AT_HWCAP` feature bits emulated by this library.
pub const HWCAP_ATOMICS: u64 = 1 << 8;
pub const HWCAP_ASIMDRDM: u64 = 1 << 12;
pub const HWCAP_FCMA: u64 = 1 << 14;
pub const HWCAP_LRCPC: u64 = 1 << 15;
pub const HWCAP_ASIMDDP: u64 = 1 << 20;
pub const HWCAP_ILRCPC: u64 = 1 << 26;

pub const HWCAP_EMULATED_MASK: u64 = HWCAP_ATOMICS
    | HWCAP_ASIMDRDM
    | HWCAP_FCMA
    | HWCAP_LRCPC
    | HWCAP_ASIMDDP
    | HWCAP_ILRCPC;

pub const FPSIMD_MAGIC: u32 = 0x4650_8001;

pub type SigHandlerFn = unsafe extern "C" fn(i32);
pub type SigActionFn = unsafe extern "C" fn(i32, *mut c_void, *mut c_void);
pub type SigRestorerFn = unsafe extern "C" fn();

#[repr(C)]
#[derive(Copy, Clone)]
pub struct GlibcSigset {
    pub __val: [u64; 16],
}

impl GlibcSigset {
    pub const fn zeroed() -> Self {
        Self { __val: [0; 16] }
    }
}

#[repr(C)]
#[derive(Copy, Clone)]
pub union GlibcSigHandler {
    pub sa_handler: Option<SigHandlerFn>,
    pub sa_sigaction: Option<SigActionFn>,
    pub addr: usize,
}

#[repr(C)]
#[derive(Copy, Clone)]
pub struct GlibcSigaction {
    pub handler: GlibcSigHandler,
    pub sa_mask: GlibcSigset,
    pub sa_flags: i32,
    pub sa_restorer: Option<SigRestorerFn>,
}

impl GlibcSigaction {
    pub const fn zeroed() -> Self {
        Self {
            handler: GlibcSigHandler { addr: 0 },
            sa_mask: GlibcSigset::zeroed(),
            sa_flags: 0,
            sa_restorer: None,
        }
    }
}

#[repr(C, align(16))]
#[derive(Copy, Clone)]
pub struct AlignedReserved(pub [u8; 4096]);

impl AlignedReserved {
    pub const fn zeroed() -> Self {
        Self([0; 4096])
    }
}

#[repr(C)]
#[derive(Copy, Clone)]
pub struct LseSigcontext {
    pub fault_address: u64,
    pub regs: [u64; 31],
    pub sp: u64,
    pub pc: u64,
    pub pstate: u64,
    pub __reserved: AlignedReserved,
}

impl LseSigcontext {
    pub const fn zeroed() -> Self {
        Self {
            fault_address: 0,
            regs: [0; 31],
            sp: 0,
            pc: 0,
            pstate: 0,
            __reserved: AlignedReserved::zeroed(),
        }
    }
}

#[repr(C)]
#[derive(Copy, Clone)]
pub struct StackT {
    pub ss_sp: *mut c_void,
    pub ss_flags: i32,
    pub ss_size: usize,
}

impl StackT {
    pub const fn zeroed() -> Self {
        Self {
            ss_sp: core::ptr::null_mut(),
            ss_flags: 0,
            ss_size: 0,
        }
    }
}

#[repr(C)]
#[derive(Copy, Clone)]
pub struct UContext {
    pub uc_flags: u64,
    pub uc_link: *mut c_void,
    pub uc_stack: StackT,
    pub uc_sigmask: GlibcSigset,
    pub uc_mcontext: LseSigcontext,
}

impl UContext {
    pub const fn zeroed() -> Self {
        Self {
            uc_flags: 0,
            uc_link: core::ptr::null_mut(),
            uc_stack: StackT::zeroed(),
            uc_sigmask: GlibcSigset::zeroed(),
            uc_mcontext: LseSigcontext::zeroed(),
        }
    }
}

#[repr(C)]
#[derive(Copy, Clone)]
pub union KernelSigHandler {
    pub k_handler: Option<SigActionFn>,
    pub k_simple_handler: Option<SigHandlerFn>,
    pub addr: usize,
}

/// Linux kernel sigaction structure for AArch64 `rt_sigaction` syscall (134).
#[repr(C)]
#[derive(Copy, Clone)]
pub struct KernelSigaction {
    pub handler: KernelSigHandler,
    pub sa_flags: u64,
    pub sa_restorer: Option<SigRestorerFn>,
    pub sa_mask: u64,
}

impl KernelSigaction {
    pub const fn zeroed() -> Self {
        Self {
            handler: KernelSigHandler { addr: 0 },
            sa_flags: 0,
            sa_restorer: None,
            sa_mask: 0,
        }
    }
}

#[repr(C)]
#[derive(Copy, Clone)]
pub struct Aarch64CtxLocal {
    pub magic: u32,
    pub size: u32,
}

#[repr(C, align(16))]
#[derive(Copy, Clone)]
pub struct FpsimdCtxLocal {
    pub head: Aarch64CtxLocal,
    pub fpsr: u32,
    pub fpcr: u32,
    pub vregs: [[u8; 16]; 32],
}

// Compile-time ABI layout verification on all 64-bit targets (mirrors _Static_assert in liblse_compat.c).
#[cfg(target_pointer_width = "64")]
const _: () = {
    use core::mem::{offset_of, size_of};

    assert!(size_of::<GlibcSigaction>() == 152);
    assert!(offset_of!(GlibcSigaction, handler) == 0);
    assert!(offset_of!(GlibcSigaction, sa_flags) == 0x88);
    assert!(offset_of!(GlibcSigaction, sa_restorer) == 0x90);

    assert!(offset_of!(UContext, uc_mcontext) == 176);
    assert!(offset_of!(UContext, uc_mcontext) + offset_of!(LseSigcontext, regs) == 184);
    assert!(offset_of!(UContext, uc_mcontext) + offset_of!(LseSigcontext, sp) == 432);
    assert!(offset_of!(UContext, uc_mcontext) + offset_of!(LseSigcontext, pc) == 440);
    assert!(offset_of!(UContext, uc_mcontext) + offset_of!(LseSigcontext, __reserved) == 464);

    assert!(size_of::<KernelSigaction>() == 32);
    assert!(size_of::<Aarch64CtxLocal>() == 8);
    assert!(size_of::<FpsimdCtxLocal>() == 528);
    assert!(offset_of!(FpsimdCtxLocal, vregs) == 16);
};

/// Locate the `FPSIMD_MAGIC` context record inside `uc.uc_mcontext.__reserved`.
pub fn get_fpsimd_ctx(uc: &mut UContext) -> Option<&mut FpsimdCtxLocal> {
    let buf = &mut uc.uc_mcontext.__reserved.0;
    let total_len = buf.len();
    let hdr_size = core::mem::size_of::<Aarch64CtxLocal>();
    let fpsimd_size = core::mem::size_of::<FpsimdCtxLocal>();
    let mut off: usize = 0;

    while let Some(hdr_end) = off.checked_add(hdr_size) {
        if hdr_end > total_len {
            break;
        }
        let magic = u32::from_ne_bytes([buf[off], buf[off + 1], buf[off + 2], buf[off + 3]]);
        let size = u32::from_ne_bytes([buf[off + 4], buf[off + 5], buf[off + 6], buf[off + 7]]);
        if magic == FPSIMD_MAGIC {
            if off.is_multiple_of(16)
                && (size as usize) >= fpsimd_size
                && off.checked_add(fpsimd_size).is_some_and(|end| end <= total_len)
            {
                // SAFETY: `buf` is 16-byte aligned (via `AlignedReserved`), `off` is 16-byte
                // aligned, record `size >= size_of::<FpsimdCtxLocal>()`, and
                // `off + size_of::<FpsimdCtxLocal>() <= buf.len()`.
                return Some(unsafe { &mut *(buf.as_mut_ptr().add(off) as *mut FpsimdCtxLocal) });
            }
            return None;
        }
        if (size as usize) < hdr_size {
            break;
        }
        off = match off.checked_add(size as usize) {
            Some(next) => next,
            None => break,
        };
    }
    None
}

#[inline]
pub fn get_reg(uc: &UContext, reg: u32, is_sp: bool) -> u64 {
    if reg == 31 {
        if is_sp {
            uc.uc_mcontext.sp
        } else {
            0
        }
    } else {
        uc.uc_mcontext.regs.get(reg as usize).copied().unwrap_or(0)
    }
}

#[inline]
pub fn set_reg(uc: &mut UContext, reg: u32, val: u64, sz: u32) {
    if reg == 31 {
        return; // Writes to WZR/XZR are discarded
    }
    if let Some(slot) = uc.uc_mcontext.regs.get_mut(reg as usize) {
        *slot = match sz {
            0 => (val as u8) as u64,
            1 => (val as u16) as u64,
            2 => (val as u32) as u64,
            _ => val,
        };
    }
}
