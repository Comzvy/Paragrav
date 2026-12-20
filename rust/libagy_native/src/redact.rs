use std::borrow::Cow;

const SECRET_KEYS: &[&[u8]] = &[
    b"access_token",
    b"access-token",
    b"accesstoken",
    b"refresh_token",
    b"refresh-token",
    b"refreshtoken",
    b"id_token",
    b"id-token",
    b"idtoken",
    b"csrf_token",
    b"csrf-token",
    b"csrftoken",
    b"auth_token",
    b"auth-token",
    b"authtoken",
    b"oauth_token",
    b"oauth-token",
    b"oauthtoken",
    b"remote_token",
    b"remote-token",
    b"remotetoken",
    b"gateway_token",
    b"gateway-token",
    b"gatewaytoken",
    b"bridge_token",
    b"bridge-token",
    b"bridgetoken",
    b"session_token",
    b"session-token",
    b"sessiontoken",
    b"bearer_token",
    b"bearer-token",
    b"bearertoken",
    b"client_secret",
    b"client-secret",
    b"clientsecret",
    b"signing_secret",
    b"signing-secret",
    b"signingsecret",
    b"webhook_secret",
    b"webhook-secret",
    b"webhooksecret",
    b"token_secret",
    b"token-secret",
    b"tokensecret",
    b"api_secret",
    b"api-secret",
    b"apisecret",
    b"secret_key",
    b"secret-key",
    b"secretkey",
    b"access_key",
    b"access-key",
    b"accesskey",
    b"private_key",
    b"private-key",
    b"privatekey",
    b"signing_key",
    b"signing-key",
    b"signingkey",
    b"device_code",
    b"device-code",
    b"devicecode",
    b"code_verifier",
    b"code-verifier",
    b"codeverifier",
    b"session_state",
    b"session-state",
    b"sessionstate",
    b"password",
    b"passwd",
    b"api_key",
    b"api-key",
    b"apikey",
    b"secret",
];

#[inline]
fn starts_with_ignore_ascii_case(bytes: &[u8], pos: usize, needle: &[u8]) -> bool {
    pos.checked_add(needle.len())
        .and_then(|end| bytes.get(pos..end))
        .is_some_and(|slice| slice.eq_ignore_ascii_case(needle))
}

pub fn safe_url(value: &str) -> String {
    if value.is_empty() {
        return "<url>".to_string();
    }
    let Some(scheme_end) = value.find("://") else {
        return "<url>".to_string();
    };
    let scheme = &value[..scheme_end];
    if scheme.is_empty()
        || !scheme
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'+' || b == b'-' || b == b'.')
    {
        return "<url>".to_string();
    }
    let after_scheme = &value[scheme_end + 3..];
    let authority_end = after_scheme
        .find(['/', '?', '#'])
        .unwrap_or(after_scheme.len());
    let authority = &after_scheme[..authority_end];
    let host_port = match authority.rfind('@') {
        Some(at) => &authority[at + 1..],
        None => authority,
    };
    if host_port.is_empty() {
        return "<url>".to_string();
    }
    format!("{}://{}/<redacted>", scheme.to_ascii_lowercase(), host_port)
}

#[inline]
fn is_url_char(b: u8) -> bool {
    !b.is_ascii_whitespace() && !matches!(b, b'"' | b'\'' | b'<' | b'>')
}

fn redact_urls(input: &str) -> Cow<'_, str> {
    let bytes = input.as_bytes();
    let mut out: Option<String> = None;
    let mut copied = 0usize;
    let mut i = 0usize;

    while i < bytes.len() {
        let b = bytes[i];
        let matched = if b == b'h' || b == b'H' {
            starts_with_ignore_ascii_case(bytes, i, b"https://")
                || starts_with_ignore_ascii_case(bytes, i, b"http://")
        } else if b == b'w' || b == b'W' {
            starts_with_ignore_ascii_case(bytes, i, b"wss://")
                || starts_with_ignore_ascii_case(bytes, i, b"ws://")
        } else {
            false
        };
        if matched {
            let mut end = i;
            while end < bytes.len() && is_url_char(bytes[end]) {
                end += 1;
            }
            let buf = out.get_or_insert_with(|| String::with_capacity(input.len()));
            buf.push_str(&input[copied..i]);
            buf.push_str(&safe_url(&input[i..end]));
            copied = end;
            i = end;
        } else {
            i += 1;
        }
    }

    match out {
        Some(mut buf) => {
            buf.push_str(&input[copied..]);
            Cow::Owned(buf)
        }
        None => Cow::Borrowed(input),
    }
}

#[inline]
fn is_bearer_token_char(b: u8) -> bool {
    b.is_ascii_alphanumeric() || matches!(b, b'.' | b'_' | b'~' | b'+' | b'/' | b'-' | b'=')
}

#[inline]
fn is_word_boundary_before(bytes: &[u8], pos: usize) -> bool {
    if pos == 0 {
        return true;
    }
    let prev = bytes[pos - 1];
    !prev.is_ascii_alphanumeric() && prev != b'_' && prev != b'-'
}

#[inline]
fn is_key_boundary_before(bytes: &[u8], pos: usize) -> bool {
    if pos == 0 {
        return true;
    }
    !bytes[pos - 1].is_ascii_alphanumeric()
}

#[inline]
fn is_http_date_comma(bytes: &[u8], comma_pos: usize) -> bool {
    // Matches ", 21 Oct" (HTTP-date continuation inside Set-Cookie Expires=Wed, 21 Oct ...)
    let mut p = comma_pos + 1;
    let ws_start = p;
    while p < bytes.len() && (bytes[p] == b' ' || bytes[p] == b'\t') {
        p += 1;
    }
    if p == ws_start {
        return false;
    }
    let digits_start = p;
    while p < bytes.len() && bytes[p].is_ascii_digit() && (p - digits_start) < 2 {
        p += 1;
    }
    if p == digits_start {
        return false;
    }
    let ws2_start = p;
    while p < bytes.len() && (bytes[p] == b' ' || bytes[p] == b'\t') {
        p += 1;
    }
    if p == ws2_start || p + 3 > bytes.len() {
        return false;
    }
    bytes[p].is_ascii_alphabetic()
        && bytes[p + 1].is_ascii_alphabetic()
        && bytes[p + 2].is_ascii_alphabetic()
}

fn match_raw_provider_token(bytes: &[u8], pos: usize) -> Option<usize> {
    if !is_word_boundary_before(bytes, pos) {
        return None;
    }
    let rest = &bytes[pos..];
    if rest.starts_with(b"sk-proj-") || rest.starts_with(b"sk-ant-") {
        let prefix_len = if rest.starts_with(b"sk-proj-") { 8 } else { 7 };
        let mut end = pos + prefix_len;
        while end < bytes.len()
            && (bytes[end].is_ascii_alphanumeric() || bytes[end] == b'_' || bytes[end] == b'-')
        {
            end += 1;
        }
        if end - (pos + prefix_len) >= 16 {
            return Some(end);
        }
    } else if rest.starts_with(b"sk-") {
        let mut end = pos + 3;
        while end < bytes.len()
            && (bytes[end].is_ascii_alphanumeric() || bytes[end] == b'_' || bytes[end] == b'-')
        {
            end += 1;
        }
        if end - (pos + 3) >= 20 {
            return Some(end);
        }
    } else if rest.starts_with(b"AIza") {
        let mut end = pos + 4;
        while end < bytes.len()
            && (bytes[end].is_ascii_alphanumeric() || bytes[end] == b'_' || bytes[end] == b'-')
        {
            end += 1;
        }
        if end - (pos + 4) >= 20 {
            return Some(end);
        }
    } else if rest.starts_with(b"ya29.") {
        let mut end = pos + 5;
        while end < bytes.len()
            && (bytes[end].is_ascii_alphanumeric()
                || matches!(bytes[end], b'.' | b'_' | b'-'))
        {
            end += 1;
        }
        if end - (pos + 5) >= 16 {
            return Some(end);
        }
    } else if rest.len() >= 4
        && rest[0] == b'g'
        && rest[1] == b'h'
        && matches!(rest[2], b'p' | b'o' | b'u' | b's' | b'r')
        && rest[3] == b'_'
    {
        let mut end = pos + 4;
        while end < bytes.len() && (bytes[end].is_ascii_alphanumeric() || bytes[end] == b'_') {
            end += 1;
        }
        if end - (pos + 4) >= 20 {
            return Some(end);
        }
    } else if rest.starts_with(b"github_pat_") {
        let mut end = pos + 11;
        while end < bytes.len() && (bytes[end].is_ascii_alphanumeric() || bytes[end] == b'_') {
            end += 1;
        }
        if end - (pos + 11) >= 20 {
            return Some(end);
        }
    } else if rest.starts_with(b"hf_") {
        let mut end = pos + 3;
        while end < bytes.len() && bytes[end].is_ascii_alphanumeric() {
            end += 1;
        }
        if end - (pos + 3) >= 20 {
            return Some(end);
        }
    }
    None
}

fn scan_quoted_value(bytes: &[u8], start: usize, quote: u8) -> Option<usize> {
    let mut end = start;
    while end < bytes.len() && !matches!(bytes[end], b'\r' | b'\n') {
        if bytes[end] == b'\\' && end + 1 < bytes.len() && !matches!(bytes[end + 1], b'\r' | b'\n')
        {
            end += 2;
            continue;
        }
        if bytes[end] == quote {
            return Some(end);
        }
        end += 1;
    }
    None
}

fn redact_secret_fields_and_headers(input: &str) -> Cow<'_, str> {
    let bytes = input.as_bytes();
    let mut out: Option<String> = None;
    let mut copied = 0usize;
    let mut i = 0usize;

    while i < bytes.len() {
        let first = bytes[i].to_ascii_lowercase();
        if !matches!(
            first,
            b'a' | b'b' | b'c' | b'd' | b'g' | b'h' | b'i' | b'o' | b'p' | b'r' | b's' | b't'
                | b'w' | b'y'
        ) {
            i += 1;
            continue;
        }

        // 1. Check "Bearer <token>"
        if first == b'b'
            && is_word_boundary_before(bytes, i)
            && starts_with_ignore_ascii_case(bytes, i, b"bearer")
        {
            let mut ws = i + 6;
            if ws < bytes.len() && bytes[ws].is_ascii_whitespace() {
                while ws < bytes.len() && bytes[ws].is_ascii_whitespace() {
                    ws += 1;
                }
                let mut end = ws;
                while end < bytes.len() && is_bearer_token_char(bytes[end]) {
                    end += 1;
                }
                if end > ws {
                    let buf = out.get_or_insert_with(|| String::with_capacity(input.len()));
                    buf.push_str(&input[copied..ws]);
                    buf.push_str("<redacted>");
                    copied = end;
                    i = end;
                    continue;
                }
            }
        }

        // 2. Check sensitive headers: authorization / cookie (including Set-Cookie, Proxy-Authorization)
        if (first == b'a' || first == b'c') && is_key_boundary_before(bytes, i) {
            let hdr_key = if first == b'a'
                && starts_with_ignore_ascii_case(bytes, i, b"authorization")
            {
                Some(13usize)
            } else if first == b'c' && starts_with_ignore_ascii_case(bytes, i, b"cookie") {
                Some(6usize)
            } else {
                None
            };
            if let Some(klen) = hdr_key {
                let mut pos = i + klen;
                if pos < bytes.len() && matches!(bytes[pos], b'"' | b'\'') {
                    pos += 1;
                }
                while pos < bytes.len() && (bytes[pos] == b' ' || bytes[pos] == b'\t') {
                    pos += 1;
                }
                if pos < bytes.len() && (bytes[pos] == b':' || bytes[pos] == b'=') {
                    pos += 1;
                    while pos < bytes.len() && (bytes[pos] == b' ' || bytes[pos] == b'\t') {
                        pos += 1;
                    }
                    if pos < bytes.len() && matches!(bytes[pos], b'"' | b'\'') {
                        let q = bytes[pos];
                        let val_start = pos + 1;
                        if let Some(end) = scan_quoted_value(bytes, val_start, q) {
                            if end > val_start {
                                let buf =
                                    out.get_or_insert_with(|| String::with_capacity(input.len()));
                                buf.push_str(&input[copied..val_start]);
                                buf.push_str("<redacted>");
                                copied = end;
                                i = end + 1;
                                continue;
                            }
                        }
                    } else if pos < bytes.len()
                        && !matches!(bytes[pos], b',' | b'}' | b'\r' | b'\n')
                    {
                        let mut end = pos;
                        while end < bytes.len() && !matches!(bytes[end], b'}' | b'\r' | b'\n') {
                            if bytes[end] == b',' && !is_http_date_comma(bytes, end) {
                                break;
                            }
                            end += 1;
                        }
                        if end > pos {
                            let buf = out.get_or_insert_with(|| String::with_capacity(input.len()));
                            buf.push_str(&input[copied..pos]);
                            buf.push_str("<redacted>");
                            copied = end;
                            i = end;
                            continue;
                        }
                    }
                }
            }
        }

        // 3. Check secret key fields: key[:=]value (including X-API-Key, X-Auth-Token, google_api_key, secret_key)
        if is_key_boundary_before(bytes, i) {
            let mut matched_key = None;
            for &key in SECRET_KEYS {
                if key[0] == first && starts_with_ignore_ascii_case(bytes, i, key) {
                    matched_key = Some(key.len());
                    break;
                }
            }
            if let Some(klen) = matched_key {
                let mut pos = i + klen;
                if pos < bytes.len() && matches!(bytes[pos], b'"' | b'\'') {
                    pos += 1;
                }
                while pos < bytes.len() && bytes[pos].is_ascii_whitespace() {
                    pos += 1;
                }
                if pos < bytes.len() && (bytes[pos] == b':' || bytes[pos] == b'=') {
                    pos += 1;
                    while pos < bytes.len() && bytes[pos].is_ascii_whitespace() {
                        pos += 1;
                    }
                    if pos < bytes.len() && matches!(bytes[pos], b'"' | b'\'') {
                        let q = bytes[pos];
                        let val_start = pos + 1;
                        if let Some(end) = scan_quoted_value(bytes, val_start, q) {
                            if end > val_start {
                                let buf =
                                    out.get_or_insert_with(|| String::with_capacity(input.len()));
                                buf.push_str(&input[copied..val_start]);
                                buf.push_str("<redacted>");
                                copied = end;
                                i = end + 1;
                                continue;
                            }
                        }
                    } else {
                        let mut end = pos;
                        while end < bytes.len()
                            && !bytes[end].is_ascii_whitespace()
                            && !matches!(bytes[end], b'"' | b'\'' | b',' | b';' | b'&' | b'}')
                        {
                            end += 1;
                        }
                        if end > pos {
                            let buf = out.get_or_insert_with(|| String::with_capacity(input.len()));
                            buf.push_str(&input[copied..pos]);
                            buf.push_str("<redacted>");
                            copied = end;
                            i = end;
                            continue;
                        }
                    }
                }
            }
        }

        // 4. Check standalone raw provider secret tokens (sk-, AIza, ya29., ghp_, github_pat_, hf_)
        if let Some(end) = match_raw_provider_token(bytes, i) {
            let buf = out.get_or_insert_with(|| String::with_capacity(input.len()));
            buf.push_str(&input[copied..i]);
            buf.push_str("<redacted>");
            copied = end;
            i = end;
            continue;
        }

        i += 1;
    }

    match out {
        Some(mut buf) => {
            buf.push_str(&input[copied..]);
            Cow::Owned(buf)
        }
        None => Cow::Borrowed(input),
    }
}

pub fn redact_line(line: &str) -> String {
    if line.is_empty() {
        return String::new();
    }
    let with_urls = redact_urls(line);
    redact_secret_fields_and_headers(with_urls.as_ref()).into_owned()
}

pub fn redact_log(line: &str) -> String {
    if line.is_empty() {
        return String::new();
    }
    redact_secret_fields_and_headers(line).into_owned()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_safe_url() {
        assert_eq!(
            safe_url("HTTPS://127.0.0.1:45157/index.html?csrf=secret"),
            "https://127.0.0.1:45157/<redacted>"
        );
        assert_eq!(safe_url("not-a-url"), "<url>");
        assert_eq!(safe_url(""), "<url>");
    }

    #[test]
    fn test_redact_line() {
        let raw = "GET https://example.com/cb?code=123 Authorization: Bearer ya29.abc-123 api_key=\"sk-12345\"";
        let out = redact_line(raw);
        assert!(out.contains("https://example.com/<redacted>"));
        assert!(!out.contains("ya29.abc-123"));
        assert!(!out.contains("sk-12345"));
    }

    #[test]
    fn test_redact_hyphen_and_underscore_prefixed_headers_and_keys() {
        let cases = [
            ("X-API-Key: sk-live-98765", "sk-live-98765"),
            ("X-Auth-Token: auth_tok_abc123", "auth_tok_abc123"),
            ("X-Paragrav-Remote-Token: rem_tok_secret987654", "rem_tok_secret987654"),
            ("remote_token=rem_query_secret123456", "rem_query_secret123456"),
            ("X-CSRF-Token: csrf_val_456", "csrf_val_456"),
            ("Set-Cookie: sid=deadbeef; HttpOnly; Path=/", "deadbeef"),
            ("Proxy-Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"),
            ("google_api_key=AIzaSyTestSecret999", "AIzaSyTestSecret999"),
            ("my_secret=super_secret_val", "super_secret_val"),
            ("my_secret='single_quoted_val'", "single_quoted_val"),
            ("db_password=\"hunter2\"", "hunter2"),
            ("oauth_client_secret: cs-xyz789", "cs-xyz789"),
            ("password=\"my secret with spaces\"", "spaces"),
            ("secret_key='another spaced secret'", "spaced"),
            (
                "Set-Cookie: sid=topsecret1; Expires=Wed, 21 Oct 2026 07:28:00 GMT; sid2=leaked2",
                "leaked2",
            ),
            ("leaked openai sk-proj-abcdefghijklmnop12345678", "abcdefghijklmnop12345678"),
            ("leaked google AIzaSyAbCdEfGhIjKlMnOpQrStUvWx", "AIzaSyAbCdEfGhIjKlMnOpQrStUvWx"),
            ("leaked github ghp_0123456789abcdef0123456789", "ghp_0123456789abcdef0123456789"),
            ("leaked hf hf_AbCdEfGhIjKlMnOpQrStUvWxYz", "hf_AbCdEfGhIjKlMnOpQrStUvWxYz"),
        ];
        for (input, leaked) in cases {
            let out_line = redact_line(input);
            assert!(
                !out_line.contains(leaked) && out_line.contains("<redacted>"),
                "redact_line failed for {:?} -> {:?}",
                input,
                out_line
            );
            let out_log = redact_log(input);
            assert!(
                !out_log.contains(leaked) && out_log.contains("<redacted>"),
                "redact_log failed for {:?} -> {:?}",
                input,
                out_log
            );
        }

        let json_in = r#"{"X-API-Key": "sk-1", "google_api_key": "gk-2", "my_secret": "ms-3", "Set-Cookie": "sid=4", "status": "ok"}"#;
        let json_out = redact_line(json_in);
        for leaked in ["sk-1", "gk-2", "ms-3", "sid=4"] {
            assert!(!json_out.contains(leaked), "leaked {} in {}", leaked, json_out);
        }
        assert!(
            json_out.contains("\"status\": \"ok\""),
            "mangled status: {}",
            json_out
        );
    }

    #[test]
    fn test_redact_preserves_benign_text_and_unicode() {
        let benign = "status: ok, secretary: Alice, cookies_enabled=true, nonsecret: visible, prompt_tokens: 4096, author: Bob, key: value, non-bearer item, 東京🚀";
        assert_eq!(redact_line(benign), benign);
        assert_eq!(redact_log(benign), benign);
    }
}
