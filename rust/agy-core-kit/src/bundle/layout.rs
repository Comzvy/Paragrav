//! Layout specifications and directory structure for runtime assets.

use std::fs;
use std::io;
use std::path::{Path, PathBuf};

pub const SUBDIRS: [&str; 5] = ["bin", "lib", "certs", "seed", "etc"];

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct RuntimeLayout {
    pub bin: PathBuf,
    pub lib: PathBuf,
    pub certs: PathBuf,
    pub seed: PathBuf,
    pub etc: PathBuf,
}

/// Creates the standard runtime subdirectories (`bin`, `lib`, `certs`, `seed`, `etc`)
/// under `base_out_dir`.
pub fn create_layout(base_out_dir: &Path) -> io::Result<RuntimeLayout> {
    for sub in SUBDIRS {
        fs::create_dir_all(base_out_dir.join(sub))?;
    }
    Ok(RuntimeLayout {
        bin: base_out_dir.join("bin"),
        lib: base_out_dir.join("lib"),
        certs: base_out_dir.join("certs"),
        seed: base_out_dir.join("seed"),
        etc: base_out_dir.join("etc"),
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    #[test]
    fn creates_all_five_runtime_subdirs() {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let base = std::env::temp_dir().join(format!(
            "agy_core_kit_layout_{}_{}",
            std::process::id(),
            id
        ));
        let _ = fs::remove_dir_all(&base);

        let layout = create_layout(&base).unwrap();
        assert!(layout.bin.is_dir());
        assert!(layout.lib.is_dir());
        assert!(layout.certs.is_dir());
        assert!(layout.seed.is_dir());
        assert!(layout.etc.is_dir());

        let _ = fs::remove_dir_all(&base);
    }
}
