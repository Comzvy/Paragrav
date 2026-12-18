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
