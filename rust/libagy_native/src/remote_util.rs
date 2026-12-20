#[inline]
fn hex_nibble(b: u8) -> Option<u8> {
    match b {
        b'0'..=b'9' => Some(b - b'0'),
        b'a'..=b'f' => Some(b - b'a' + 10),
        b'A'..=b'F' => Some(b - b'A' + 10),
        _ => None,
    }
}

fn percent_decode(input: &str) -> String {
    let bytes = input.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0usize;
    while i < bytes.len() {
        if bytes[i] == b'+' {
            out.push(b' ');
            i += 1;
        } else if bytes[i] == b'%' && i + 2 < bytes.len() {
            if let (Some(hi), Some(lo)) = (hex_nibble(bytes[i + 1]), hex_nibble(bytes[i + 2])) {
                out.push((hi << 4) | lo);
                i += 3;
                continue;
            }
            out.push(bytes[i]);
            i += 1;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    String::from_utf8_lossy(&out).into_owned()
}

fn get_query_param(url: &str, target_key: &str) -> Option<String> {
    let q_start = url.find('?')? + 1;
    let query_part = match url[q_start..].find('#') {
        Some(h) => &url[q_start..q_start + h],
        None => &url[q_start..],
    };
    for pair in query_part.split('&') {
        if let Some(eq) = pair.find('=') {
            let k = &pair[..eq];
            if k == target_key {
                let v = percent_decode(&pair[eq + 1..]);
                let trimmed = v.trim();
                if !trimmed.is_empty() {
                    return Some(trimmed.to_string());
                }
            }
        }
    }
    None
}

fn parse_scheme_host(url: &str) -> Option<(&str, &str)> {
    let idx = url.find("://")?;
    let scheme = &url[..idx];
    let rest = &url[idx + 3..];
    let auth_end = rest
        .find(['/', '?', '#'])
        .unwrap_or(rest.len());
    let authority = &rest[..auth_end];
    if authority.bytes().any(|b| b.is_ascii_whitespace() || b.is_ascii_control()) {
        return None;
    }
    let host_port = match authority.rfind('@') {
        Some(at) => &authority[at + 1..],
        None => authority,
    };
    let host = if let Some(bracketed) = host_port.strip_prefix('[') {
        let close = bracketed.find(']')?;
        &bracketed[..close]
    } else {
        match host_port.split_once(':') {
            Some((h, _)) => h,
            None => host_port,
        }
    };
    if host.is_empty() {
        return None;
    }
    Some((scheme, host))
}

#[inline]
fn has_http_scheme(s: &str) -> bool {
    let b = s.as_bytes();
    b.get(..8).is_some_and(|p| p.eq_ignore_ascii_case(b"https://"))
        || b.get(..7).is_some_and(|p| p.eq_ignore_ascii_case(b"http://"))
}

pub fn normalize_remote_url(raw: &str) -> Option<String> {
    let mut current = raw.trim().to_string();
    if current.is_empty() {
        return None;
    }

    for _ in 0..4 {
        let Some(scheme_end) = current.find("://") else {
            break;
        };
        let scheme = &current[..scheme_end];
        if scheme.eq_ignore_ascii_case("paragrav") || scheme.eq_ignore_ascii_case("antigravity") {
            if let Some(inner) = get_query_param(&current, "url") {
                current = inner;
                continue;
            }
            break;
        }
        if scheme.eq_ignore_ascii_case("https") || scheme.eq_ignore_ascii_case("http") {
            let cont = get_query_param(&current, "continue")
                .or_else(|| get_query_param(&current, "url"));
            if let Some(c) = cont {
                if has_http_scheme(&c) {
                    current = c;
                    continue;
                }
            }
        }
        break;
    }

    let (scheme, host) = parse_scheme_host(&current)?;
    if (!scheme.eq_ignore_ascii_case("https") && !scheme.eq_ignore_ascii_case("http"))
        || host.is_empty()
    {
        return None;
    }
    Some(current)
}

fn is_valid_direct_remote_token(tok: &str) -> bool {
    let bytes = tok.as_bytes();
    if bytes.len() < 16 || bytes.len() > 256 {
        return false;
    }
    bytes.iter().all(|&b| {
        b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'~')
    })
}

fn sha256_direct_prefix12(data: &[u8]) -> String {
    const K: [u32; 64] = [
        0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
        0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
        0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
        0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
        0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
        0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
        0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
        0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
    ];
    let mut h: [u32; 8] = [
        0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a,
        0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
    ];
    let mut msg = Vec::with_capacity(data.len() + 72);
    msg.extend_from_slice(data);
    msg.push(0x80);
    while (msg.len() % 64) != 56 {
        msg.push(0);
    }
    let bit_len = (data.len() as u64) * 8;
    msg.extend_from_slice(&bit_len.to_be_bytes());
    for chunk in msg.chunks_exact(64) {
        let mut w = [0u32; 64];
        for i in 0..16 {
            w[i] = u32::from_be_bytes([
                chunk[i * 4],
                chunk[i * 4 + 1],
                chunk[i * 4 + 2],
                chunk[i * 4 + 3],
            ]);
        }
        for i in 16..64 {
            let s0 = w[i - 15].rotate_right(7) ^ w[i - 15].rotate_right(18) ^ (w[i - 15] >> 3);
            let s1 = w[i - 2].rotate_right(17) ^ w[i - 2].rotate_right(19) ^ (w[i - 2] >> 10);
            w[i] = w[i - 16].wrapping_add(s0).wrapping_add(w[i - 7]).wrapping_add(s1);
        }
        let [mut a, mut b, mut c, mut d, mut e, mut f, mut g, mut hh] = h;
        for i in 0..64 {
            let s1 = e.rotate_right(6) ^ e.rotate_right(11) ^ e.rotate_right(25);
            let ch = (e & f) ^ ((!e) & g);
            let temp1 = hh.wrapping_add(s1).wrapping_add(ch).wrapping_add(K[i]).wrapping_add(w[i]);
            let s0 = a.rotate_right(2) ^ a.rotate_right(13) ^ a.rotate_right(22);
            let maj = (a & b) ^ (a & c) ^ (b & c);
            let temp2 = s0.wrapping_add(maj);
            hh = g;
            g = f;
            f = e;
            e = d.wrapping_add(temp1);
            d = c;
            c = b;
            b = a;
            a = temp1.wrapping_add(temp2);
        }
        h[0] = h[0].wrapping_add(a);
        h[1] = h[1].wrapping_add(b);
        h[2] = h[2].wrapping_add(c);
        h[3] = h[3].wrapping_add(d);
        h[4] = h[4].wrapping_add(e);
        h[5] = h[5].wrapping_add(f);
        h[6] = h[6].wrapping_add(g);
        h[7] = h[7].wrapping_add(hh);
    }
    format!("{:08x}{:04x}", h[0], h[1] >> 16)
}

fn extract_direct_instance_id(url: &str) -> Option<String> {
    let tok = get_query_param(url, "remote_token")?;
    if !is_valid_direct_remote_token(&tok) {
        return None;
    }
    let idx = url.find("://")?;
    let scheme = url[..idx].to_ascii_lowercase();
    if scheme != "http" && scheme != "https" {
        return None;
    }
    let rest = &url[idx + 3..];
    let auth_end = rest.find(['/', '?', '#']).unwrap_or(rest.len());
    let authority = &rest[..auth_end];
    if authority.contains('@') || authority.bytes().any(|b| b.is_ascii_whitespace() || b.is_ascii_control()) {
        return None;
    }
    let (host_lower, port_opt) = if let Some(bracketed) = authority.strip_prefix('[') {
        let close = bracketed.find(']')?;
        let host = bracketed[..close].to_ascii_lowercase();
        let after = &bracketed[close + 1..];
        let port = if after.is_empty() {
            None
        } else if let Some(pstr) = after.strip_prefix(':') {
            let p: u16 = pstr.parse().ok()?;
            if p == 0 { return None; }
            Some(p)
        } else {
            return None;
        };
        (format!("[{host}]"), port)
    } else if let Some((h, pstr)) = authority.split_once(':') {
        let p: u16 = pstr.parse().ok()?;
        if p == 0 { return None; }
        (h.to_ascii_lowercase(), Some(p))
    } else {
        (authority.to_ascii_lowercase(), None)
    };
    if host_lower.is_empty() || host_lower == "[]" {
        return None;
    }
    let canonical_origin = match (scheme.as_str(), port_opt) {
        ("http", None | Some(80)) => format!("http://{host_lower}"),
        ("https", None | Some(443)) => format!("https://{host_lower}"),
        (s, Some(p)) => format!("{s}://{host_lower}:{p}"),
        (s, None) => format!("{s}://{host_lower}"),
    };
    Some(format!("direct-{}", sha256_direct_prefix12(canonical_origin.as_bytes())))
}

pub fn extract_instance_id(raw: &str) -> String {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return String::new();
    }
    if !trimmed.contains("://")
        && !trimmed.contains('/')
        && !trimmed.contains(' ')
        && trimmed.len() >= 8
    {
        return trimmed.to_string();
    }
    let Some(url) = normalize_remote_url(trimmed) else {
        return String::new();
    };
    if let Some(direct_id) = extract_direct_instance_id(&url) {
        return direct_id;
    }
    let Some(scheme_end) = url.find("://") else {
        return String::new();
    };
    let after_scheme = &url[scheme_end + 3..];
    let Some(path_start) = after_scheme.find('/') else {
        return String::new();
    };
    let path_and_more = &after_scheme[path_start..];
    let path = match path_and_more.find(['?', '#']) {
        Some(q) => &path_and_more[..q],
        None => path_and_more,
    };
    if let Some(idx) = path.find("/r/") {
        let rest = &path[idx + 3..];
        let end = rest.find('/').unwrap_or(rest.len());
        return rest[..end].to_string();
    }
    String::new()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_normalize_and_extract() {
        let bare = "51b06cc8-fc33-4275-8abc-1234567890ab";
        assert_eq!(extract_instance_id(bare), bare);

        let wrapped_paragrav = "paragrav://?url=https%3A%2F%2Faccounts.google.com%2FAccountChooser%3Fcontinue%3Dhttps%3A%2F%2Fantigravity.google%2Fremote%2Fr%2Fpgrv-789";
        assert_eq!(
            normalize_remote_url(wrapped_paragrav).as_deref(),
            Some("https://antigravity.google/remote/r/pgrv-789")
        );
        assert_eq!(extract_instance_id(wrapped_paragrav), "pgrv-789");

        let wrapped = "antigravity://?url=https%3A%2F%2Faccounts.google.com%2FAccountChooser%3Fcontinue%3Dhttps%3A%2F%2Fantigravity.google%2Fremote%2Fr%2Fabc-123-def";
        assert_eq!(
            normalize_remote_url(wrapped).as_deref(),
            Some("https://antigravity.google/remote/r/abc-123-def")
        );
        assert_eq!(extract_instance_id(wrapped), "abc-123-def");
        assert_eq!(extract_instance_id("ftp://example.com/r/abc"), "");
    }

    #[test]
    fn percent_decode_rejects_plus_prefixed_hex_and_validates_host() {
        // `%+A` must NOT be decoded as 0x0A via u8::from_str_radix("+A", 16);
        // `%` is preserved literally and `+` becomes space per form-URL decoding.
        assert_eq!(percent_decode("foo%+Abar"), "foo% Abar");
        assert_eq!(percent_decode("a%2Fb+c"), "a/b c");

        // Malformed empty hosts must be rejected.
        assert_eq!(normalize_remote_url("https://:8080/r/abc"), None);
        assert_eq!(normalize_remote_url("https://user@/r/abc"), None);
        assert_eq!(normalize_remote_url("https://bad host/r/abc"), None);

        // Uppercase nested scheme in `continue` should unwrap cleanly.
        let upper = "https://accounts.google.com/AccountChooser?continue=HTTPS%3A%2F%2Fantigravity.google%2Fremote%2Fr%2Fup-123";
        assert_eq!(
            normalize_remote_url(upper).as_deref(),
            Some("HTTPS://antigravity.google/remote/r/up-123")
        );
        assert_eq!(extract_instance_id(upper), "up-123");
    }
}
