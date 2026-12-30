//! Raw AArch64 Linux `svc #0` syscalls, async-signal-safe logging, and `AT_HWCAP` lookup.

#![cfg(all(target_arch = "aarch64", any(target_os = "linux", target_os = "android")))]
#![allow(dead_code)]

use core::ffi::c_void;

use crate::abi::{KernelSigaction, AT_HWCAP, SIGILL};

#[link(name = "c")]
#[cfg_attr(target_os = "android", link(name = "dl"))]
extern "C" {
    pub fn dlsym(handle: *mut c_void, symbol: *const u8) -> *mut c_void;
    pub fn getauxval(type_: usize) -> usize;
    #[cfg(target_os = "linux")]
    fn __errno_location() -> *mut i32;
    #[cfg(target_os = "android")]
    fn __errno() -> *mut i32;
}

pub unsafe fn set_errno(code: i32) {
    #[cfg(target_os = "linux")]
    let ptr = __errno_location();
    #[cfg(target_os = "android")]
    let ptr = __errno();
    if !ptr.is_null() {
        *ptr = code;
    }
}

pub fn raw_write(fd: i32, buf: *const u8, len: usize) -> isize {
    let ret: isize;
    // SAFETY: Direct Linux AArch64 `__NR_write` (64) syscall; caller supplies a readable `buf[..len]`.
    unsafe {
        core::arch::asm!(
            "svc #0",
            inout("x0") (fd as isize) => ret,
            in("x1") buf,
            in("x2") len,
            in("x8") 64usize, // __NR_write
        );
    }
    ret
}

pub fn raw_openat(dirfd: i32, path: *const u8, flags: i32) -> i32 {
    let ret: isize;
    // SAFETY: Direct Linux AArch64 `__NR_openat` (56) syscall; caller supplies a NUL-terminated path.
    unsafe {
        core::arch::asm!(
            "svc #0",
            inout("x0") (dirfd as isize) => ret,
            in("x1") path,
            in("x2") (flags as isize),
            in("x3") 0usize,
            in("x8") 56usize, // __NR_openat
        );
    }
    ret as i32
}

pub fn raw_read(fd: i32, buf: *mut u8, len: usize) -> isize {
    let ret: isize;
    // SAFETY: Direct Linux AArch64 `__NR_read` (63) syscall; caller supplies a writable `buf[..len]`.
    unsafe {
        core::arch::asm!(
            "svc #0",
            inout("x0") (fd as isize) => ret,
            in("x1") buf,
            in("x2") len,
            in("x8") 63usize, // __NR_read
        );
    }
    ret
}

pub fn raw_close(fd: i32) -> i32 {
    let ret: isize;
    // SAFETY: Direct Linux AArch64 `__NR_close` (57) syscall.
    unsafe {
        core::arch::asm!(
            "svc #0",
            inout("x0") (fd as isize) => ret,
            in("x8") 57usize, // __NR_close
        );
    }
    ret as i32
}

pub fn raw_getpid() -> i32 {
    let ret: isize;
    // SAFETY: Direct Linux AArch64 `__NR_getpid` (172) syscall.
    unsafe {
        core::arch::asm!(
            "svc #0",
            lateout("x0") ret,
            in("x8") 172usize, // __NR_getpid
        );
    }
    ret as i32
}

pub fn raw_gettid() -> i32 {
    let ret: isize;
    // SAFETY: Direct Linux AArch64 `__NR_gettid` (178) syscall.
    unsafe {
        core::arch::asm!(
            "svc #0",
            lateout("x0") ret,
            in("x8") 178usize, // __NR_gettid
        );
    }
    ret as i32
}

pub fn raw_tgkill(tgid: i32, tid: i32, sig: i32) -> i32 {
    let ret: isize;
    // SAFETY: Direct Linux AArch64 `__NR_tgkill` (131) syscall.
    unsafe {
        core::arch::asm!(
            "svc #0",
            inout("x0") (tgid as isize) => ret,
            in("x1") (tid as isize),
            in("x2") (sig as isize),
            in("x8") 131usize, // __NR_tgkill
        );
    }
    ret as i32
}

pub fn raw_rt_sigaction(
    sig: i32,
    act: *const KernelSigaction,
    oact: *mut KernelSigaction,
) -> i32 {
    let ret: isize;
    // SAFETY: Direct Linux AArch64 `__NR_rt_sigaction` (134) syscall with kernel_sigset_t size = 8.
    unsafe {
        core::arch::asm!(
            "svc #0",
            inout("x0") (sig as isize) => ret,
            in("x1") act,
            in("x2") oact,
            in("x3") 8usize, // sizeof(kernel_sigset_t) on arm64
            in("x8") 134usize, // __NR_rt_sigaction
        );
    }
    ret as i32
}

pub fn log_raw(s: &[u8]) {
    let _ = raw_write(2, s.as_ptr(), s.len());
}

pub fn log_hex(val: u64) {
    let mut buf = [0u8; 18];
    buf[0] = b'0';
    buf[1] = b'x';
    let mut i = 0usize;
    while i < 16 {
        let shift = (15 - i) * 4;
        let nib = ((val >> shift) & 0xF) as u8;
        buf[2 + i] = if nib < 10 {
            b'0' + nib
        } else {
            b'a' + (nib - 10)
        };
        i += 1;
    }
    let _ = raw_write(2, buf.as_ptr(), buf.len());
}

pub fn restore_sigill_and_reraise(act: *const KernelSigaction) {
    let _ = raw_rt_sigaction(SIGILL, act, core::ptr::null_mut());
    let _ = raw_tgkill(raw_getpid(), raw_gettid(), SIGILL);
}

/// Read `AT_HWCAP` via `getauxval`, falling back to parsing `/proc/self/auxv` via raw syscalls.
pub fn read_at_hwcap() -> u64 {
    let mut hwcap = unsafe { getauxval(AT_HWCAP as usize) as u64 };
    if hwcap != 0 {
        return hwcap;
    }
    // AT_FDCWD = -100, O_RDONLY = 0
    let fd = raw_openat(-100, c"/proc/self/auxv".as_ptr().cast::<u8>(), 0);
    if fd < 0 {
        return 0;
    }
    let mut buf = [0u8; 512];
    let mut carry: usize = 0;
    loop {
        let n = raw_read(
            fd,
            // SAFETY: `carry < 16 <= buf.len()`, so `buf.as_mut_ptr().add(carry)` is in-bounds
            // for `buf.len() - carry` bytes.
            unsafe { buf.as_mut_ptr().add(carry) },
            buf.len() - carry,
        );
        if n == -4 {
            // EINTR: retry interrupted read
            continue;
        }
        if n <= 0 {
            break;
        }
        let total = carry + (n as usize);
        let pairs = total / 16;
        let mut i = 0usize;
        while i < pairs {
            let base = i * 16;
            let key = u64::from_ne_bytes([
                buf[base],
                buf[base + 1],
                buf[base + 2],
                buf[base + 3],
                buf[base + 4],
                buf[base + 5],
                buf[base + 6],
                buf[base + 7],
            ]);
            let val = u64::from_ne_bytes([
                buf[base + 8],
                buf[base + 9],
                buf[base + 10],
                buf[base + 11],
                buf[base + 12],
                buf[base + 13],
                buf[base + 14],
                buf[base + 15],
            ]);
            if key == 0 {
                let _ = raw_close(fd);
                return hwcap;
            }
            if key == AT_HWCAP {
                hwcap = val;
                let _ = raw_close(fd);
                return hwcap;
            }
            i += 1;
        }
        let consumed = pairs * 16;
        carry = total - consumed;
        if carry > 0 {
            let mut j = 0usize;
            while j < carry {
                buf[j] = buf[consumed + j];
                j += 1;
            }
        }
    }
    let _ = raw_close(fd);
    hwcap
}
