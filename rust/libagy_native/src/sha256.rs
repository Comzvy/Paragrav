use std::path::Path;

#[allow(unused_imports)]
pub use agy_common::sha256::Sha256;

pub fn sha256_file(path: &Path) -> Option<String> {
    agy_common::sha256::sha256_file(path).ok()
}

#[cfg(test)]
mod tests {
    use super::{sha256_file, Sha256};

    #[test]
    fn sha256_known_vectors() {
        let h1 = Sha256::new();
        assert_eq!(
            h1.finalize(),
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
        );
        let mut h2 = Sha256::new();
        h2.update(b"abc");
        assert_eq!(
            h2.finalize(),
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        );
    }

    #[test]
    fn sha256_file_multi_chunk() {
        let tmp = std::env::temp_dir().join(format!("agy_sha256_test_{}.bin", std::process::id()));
        // 300 KiB spans multiple 128 KiB heap buffer reads.
        let payload = vec![b'a'; 300 * 1024];
        std::fs::write(&tmp, &payload).expect("write temp file");
        let got = sha256_file(&tmp);
        let _ = std::fs::remove_file(&tmp);

        let mut expected = Sha256::new();
        expected.update(&payload);
        assert_eq!(got, Some(expected.finalize()));
        assert_eq!(sha256_file(&tmp), None);
    }
}
