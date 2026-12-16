fn percent_decode(input: &str) -> String {
    let bytes = input.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0usize;
    while i < bytes.len() {
        if bytes[i] == b'+' {
            out.push(b' ');
            i += 1;
        } else if bytes[i] == b'%' && i + 2 < bytes.len() {
            let hex = std::str::from_utf8(&bytes[i + 1..i + 3]).ok();
            if let Some(val) = hex.and_then(|h| u8::from_str_radix(h, 16).ok()) {
                out.push(val);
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
    let host_end = rest
        .find(|c| c == '/' || c == '?' || c == '#')
        .unwrap_or(rest.len());
    let host = &rest[..host_end];
    if host.is_empty() {
        return None;
    }
    Some((scheme, host))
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
                if c.starts_with("https://") || c.starts_with("http://") {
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
    let path = match path_and_more.find(|c| c == '?' || c == '#') {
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
}
