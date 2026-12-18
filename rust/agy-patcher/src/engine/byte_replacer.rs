//! Safe, fast byte pattern matching and exact replacement engine.
//!
//! 1:1 port of `modules/patches/engine/byte_replacer.py` with Boyer-Moore-Horspool
//! scanning for fast performance on 250+ MiB binaries.

/// Fast Boyer-Moore-Horspool subslice search returning the first index of `needle`
/// inside `haystack`, or `None` if absent.
pub fn find_subslice(haystack: &[u8], needle: &[u8]) -> Option<usize> {
    let m = needle.len();
    if m == 0 {
        return Some(0);
    }
    if haystack.len() < m {
        return None;
    }
    if m == 1 {
        let b0 = needle[0];
        return haystack.iter().position(|&b| b == b0);
    }

    let last = m - 1;
    let last_b = needle[last];
    let mut skip = [m; 256];
    for (idx, &b) in needle[..last].iter().enumerate() {
        skip[b as usize] = last - idx;
    }

    let limit = haystack.len() - m;
    let mut i = 0usize;
    while i <= limit {
        let cand = haystack[i + last];
        if cand == last_b && haystack[i..i + last] == needle[..last] {
            return Some(i);
        }
        i += skip[cand as usize];
    }
    None
}

/// Find the first occurrence of `needle` inside `data[start..end]`, returning
/// an absolute index in `data`.
pub fn find_subslice_in(
    data: &[u8],
    needle: &[u8],
    start: usize,
    end: usize,
) -> Option<usize> {
    let clamped_end = end.min(data.len());
    if start > clamped_end {
        return None;
    }
    find_subslice(&data[start..clamped_end], needle).map(|rel| start + rel)
}

/// Find all non-overlapping offsets of `pattern` in `data`.
pub fn find_offsets(data: &[u8], pattern: &[u8]) -> Vec<usize> {
    if pattern.is_empty() {
        return Vec::new();
    }
    let mut offsets = Vec::new();
    let mut start = 0usize;
    while let Some(pos) = find_subslice_in(data, pattern, start, data.len()) {
        offsets.push(pos);
        start = pos + pattern.len();
    }
    offsets
}

/// Count non-overlapping occurrences of `pattern` in `data` (mirrors Python `bytes.count`).
pub fn count_non_overlapping(data: &[u8], pattern: &[u8]) -> usize {
    if pattern.is_empty() {
        return 0;
    }
    let mut count = 0usize;
    let mut start = 0usize;
    while let Some(pos) = find_subslice_in(data, pattern, start, data.len()) {
        count += 1;
        start = pos + pattern.len();
    }
    count
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ReplaceExactResult {
    pub ok: bool,
    pub data: Vec<u8>,
    pub count_raw: usize,
    pub count_patched: usize,
    pub offsets: Vec<usize>,
}

/// Replace all `expected_count` occurrences of `target` with `replacement` (same length).
///
/// Mirrors `byte_replacer.replace_exact` 1:1.
pub fn replace_exact(
    data: &[u8],
    target: &[u8],
    replacement: &[u8],
    expected_count: usize,
    allow_missing: bool,
) -> ReplaceExactResult {
    if target.len() != replacement.len() {
        return ReplaceExactResult {
            ok: false,
            data: data.to_vec(),
            count_raw: 0,
            count_patched: 0,
            offsets: Vec::new(),
        };
    }

    let raw_offsets = find_offsets(data, target);
    let patched_offsets = find_offsets(data, replacement);

    let count_raw = raw_offsets.len();
    let count_patched = patched_offsets.len();

    if count_raw == 0 && count_patched == expected_count {
        return ReplaceExactResult {
            ok: true,
            data: data.to_vec(),
            count_raw: 0,
            count_patched,
            offsets: patched_offsets,
        };
    }

    if count_raw != expected_count {
        if allow_missing && count_raw == 0 && count_patched == 0 {
            return ReplaceExactResult {
                ok: true,
                data: data.to_vec(),
                count_raw: 0,
                count_patched: 0,
                offsets: Vec::new(),
            };
        }
        return ReplaceExactResult {
            ok: false,
            data: data.to_vec(),
            count_raw,
            count_patched,
            offsets: raw_offsets,
        };
    }

    let mut buf = data.to_vec();
    for &off in &raw_offsets {
        buf[off..off + replacement.len()].copy_from_slice(replacement);
    }

    ReplaceExactResult {
        ok: true,
        data: buf,
        count_raw,
        count_patched: count_patched + count_raw,
        offsets: raw_offsets,
    }
}
