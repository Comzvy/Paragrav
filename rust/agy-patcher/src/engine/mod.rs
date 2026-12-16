//! Patcher engine primitives and shared `ElfContext` cache across patch modules.

pub mod byte_replacer;
pub mod elf_scanner;
pub mod pclntab_scanner;
pub mod reporter;

use self::elf_scanner::ElfSection;
use self::pclntab_scanner::PclnTab;

/// Options passed to individual patch modules.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct PatchOptions {
    pub verify: bool,
    pub dry_run: bool,
    pub allow_missing: bool,
}

/// Outcome of a single patch module execution.
#[derive(Clone, Debug)]
pub struct PatchOutcome {
    pub ok: bool,
    pub info: agy_common::json::Json,
}

impl PatchOutcome {
    pub fn status(&self) -> &str {
        self.info.get_str("status").unwrap_or("unknown")
    }
}

/// Parsed metadata for a single ELF64 AArch64 image inside the target buffer.
#[derive(Clone, Debug)]
pub struct ElfRegion {
    pub base: usize,
    pub region_end: usize,
    pub sections: Vec<ElfSection>,
    pub text_section: Option<(usize, usize)>,
    pub pclntab: Option<PclnTab>,
}

impl ElfRegion {
    /// Resolve and cache Go `runtime.text` file offset for this ELF region.
    pub fn resolve_text_start(&mut self, data: &[u8]) -> Option<usize> {
        let (text_off, _) = self.text_section?;
        let pcln = self.pclntab.as_mut()?;
        Some(pclntab_scanner::resolve_text_start_with_sections(
            data,
            self.base,
            self.region_end,
            pcln,
            text_off,
            &self.sections,
        ))
    }

    /// Resolve and cache a Go function `(entry_off, size)` from this region's `pclntab`.
    pub fn find_function(&mut self, data: &[u8], func_name: &str) -> Option<(usize, usize)> {
        let pcln = self.pclntab.as_mut()?;
        pclntab_scanner::find_function(data, pcln, func_name)
    }
}

/// Shared ELF header, section, `.text`, and `pclntab` cache reused across
/// `faccessat`, `fchmodat`, `pidfd`, and `plugin_cli` so a 250+ MiB binary
/// is scanned only once per pipeline run.
#[derive(Clone, Debug, Default)]
pub struct ElfContext {
    pub regions: Vec<ElfRegion>,
}

impl ElfContext {
    /// Scan `data` once for all embedded ELF64 AArch64 headers, sections, `.text`, and `pclntab`.
    pub fn scan(data: &[u8]) -> Self {
        let bases = elf_scanner::find_elf_headers(data);
        let mut regions = Vec::with_capacity(bases.len());
        for (idx, &base) in bases.iter().enumerate() {
            let region_end = if idx + 1 < bases.len() {
                bases[idx + 1]
            } else {
                data.len()
            };
            let sections = elf_scanner::get_sections(data, base);
            let text_section =
                elf_scanner::get_text_section_with_sections(data, base, &sections);
            let pclntab = if text_section.is_some() {
                pclntab_scanner::find_pclntab(data, base, region_end)
            } else {
                None
            };
            regions.push(ElfRegion {
                base,
                region_end,
                sections,
                text_section,
                pclntab,
            });
        }
        Self { regions }
    }

    pub fn is_empty(&self) -> bool {
        self.regions.is_empty()
    }
}
