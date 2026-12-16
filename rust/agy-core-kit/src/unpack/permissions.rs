//! Configures POSIX file permissions for binaries and libraries.
//!
//! On Unix targets, sets read/execute bits (`| 0o555`) or read bits (`| 0o444`).
//! On non-Unix targets (such as Windows), validates path existence and performs a safe no-op.

use std::io;
use std::path::Path;

/// Adds read and execute permissions (`| 0o555`) on Unix; safe no-op after existence check on Windows.
pub fn make_executable(file_path: &Path) -> io::Result<()> {
    if !file_path.exists() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Path does not exist: {}", file_path.display()),
        ));
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let meta = std::fs::metadata(file_path)?;
        let mut perms = meta.permissions();
        let mode = perms.mode();
        perms.set_mode(mode | 0o555);
        std::fs::set_permissions(file_path, perms)?;
    }
    Ok(())
}

/// Adds read permissions (`| 0o444`) on Unix; safe no-op after existence check on Windows.
pub fn make_readable(file_path: &Path) -> io::Result<()> {
    if !file_path.exists() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Path does not exist: {}", file_path.display()),
        ));
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let meta = std::fs::metadata(file_path)?;
        let mut perms = meta.permissions();
        let mode = perms.mode();
        perms.set_mode(mode | 0o444);
        std::fs::set_permissions(file_path, perms)?;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    #[test]
    fn sets_permissions_and_rejects_missing_path() {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let p = std::env::temp_dir().join(format!(
            "agy_core_kit_perm_{}_{}.sh",
            std::process::id(),
            id
        ));
        let _ = fs::remove_file(&p);
        assert!(make_executable(&p).is_err());
        assert!(make_readable(&p).is_err());

        fs::write(&p, b"#!/bin/sh\necho ok\n").unwrap();
        make_readable(&p).unwrap();
        make_executable(&p).unwrap();

        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = fs::metadata(&p).unwrap().permissions().mode();
            assert_eq!(mode & 0o555, 0o555);
        }

        let _ = fs::remove_file(&p);
    }
}
