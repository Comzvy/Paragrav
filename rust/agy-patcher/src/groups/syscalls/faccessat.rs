//! `faccessat` — Retargets Android-seccomp-trapped `syscall.faccessat2`:
//! `MOVZ X0, #439` (`0xd28036e0`) -> `MOVZ X0, #48` (`0xd2800600`).
//!
//! 1:1 port of `modules/patches/groups/syscalls/faccessat.py`.

use crate::engine::{ElfContext, PatchOptions, PatchOutcome};
use crate::groups::syscalls::{apply_movz_syscall_retarget, patch_movz_in_body, BodyMatch};

pub const FACCESSAT2_IMM: u32 = 439;
pub const FACCESSAT_IMM: u32 = 48;
pub const FUNC_NAME: &str = "syscall.faccessat2";

pub fn patch_in_body(body: &[u8]) -> BodyMatch {
    patch_movz_in_body(body, FACCESSAT2_IMM, FACCESSAT_IMM)
}

pub fn apply_with_context(
    data: &mut [u8],
    ctx: &mut ElfContext,
    opts: PatchOptions,
) -> PatchOutcome {
    apply_movz_syscall_retarget(
        data,
        ctx,
        opts,
        "faccessat",
        FUNC_NAME,
        FACCESSAT2_IMM,
        FACCESSAT_IMM,
    )
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let mut ctx = ElfContext::scan(data);
    apply_with_context(data, &mut ctx, opts)
}
