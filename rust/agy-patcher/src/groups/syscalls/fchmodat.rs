//! `fchmodat` — Retargets Android-seccomp-trapped `syscall.fchmodat2`:
//! `MOVZ X0, #452` (`0xd2803880`) -> `MOVZ X0, #53` (`0xd28006a0`).
//!
//! 1:1 port of `modules/patches/groups/syscalls/fchmodat.py`.

use crate::engine::{ElfContext, PatchOptions, PatchOutcome};
use crate::groups::syscalls::{apply_movz_syscall_retarget, patch_movz_in_body, BodyMatch};

pub const FCHMODAT2_IMM: u32 = 452;
pub const FCHMODAT_IMM: u32 = 53;
pub const FUNC_NAME: &str = "syscall.fchmodat2";

pub fn patch_in_body(body: &[u8]) -> BodyMatch {
    patch_movz_in_body(body, FCHMODAT2_IMM, FCHMODAT_IMM)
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
        "fchmodat",
        FUNC_NAME,
        FCHMODAT2_IMM,
        FCHMODAT_IMM,
    )
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let mut ctx = ElfContext::scan(data);
    apply_with_context(data, &mut ctx, opts)
}
