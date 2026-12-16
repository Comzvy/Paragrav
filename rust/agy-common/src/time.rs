use std::time::{SystemTime, UNIX_EPOCH};

/// Converts Unix epoch seconds to UTC `(year, month, day, hour, minute, second)`
/// using Howard Hinnant's civil-from-days algorithm (zero libc dependency, works
/// identically on Linux, Android, and Windows).
pub fn unix_secs_to_utc(unix_secs: u64) -> (i64, u32, u32, u32, u32, u32) {
    let secs_of_day = (unix_secs % 86_400) as u32;
    let hour = secs_of_day / 3600;
    let min = (secs_of_day % 3600) / 60;
    let sec = secs_of_day % 60;

    let z = (unix_secs / 86_400) as i64 + 719_468;
    let era = if z >= 0 { z } else { z - 146_096 } / 146_097;
    let doe = (z - era * 146_097) as u64; // [0, 146096]
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365; // [0, 399]
    let y = yoe as i64 + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100); // [0, 365]
    let mp = (5 * doy + 2) / 153; // [0, 11]
    let d = (doy - (153 * mp + 2) / 5 + 1) as u32; // [1, 31]
    let m = (if mp < 10 { mp + 3 } else { mp - 9 }) as u32; // [1, 12]
    let year = y + if m <= 2 { 1 } else { 0 };
    (year, m, d, hour, min, sec)
}

/// Formats Unix epoch seconds as `"YYYY-MM-DDTHH:MM:SSZ"`.
pub fn format_utc_iso8601(unix_secs: u64) -> String {
    let (year, mon, day, hour, min, sec) = unix_secs_to_utc(unix_secs);
    format!(
        "{:04}-{:02}-{:02}T{:02}:{:02}:{:02}Z",
        year, mon, day, hour, min, sec
    )
}

pub fn now_utc_iso8601() -> String {
    let secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    format_utc_iso8601(secs)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn formats_known_utc_timestamps() {
        assert_eq!(format_utc_iso8601(0), "1970-01-01T00:00:00Z");
        assert_eq!(format_utc_iso8601(1_700_000_000), "2023-11-14T22:13:20Z");
        // Leap day 2024-02-29T12:34:56Z = 1709210096
        assert_eq!(format_utc_iso8601(1_709_210_096), "2024-02-29T12:34:56Z");
        // Non-leap 2025-03-01T00:00:00Z = 1740787200
        assert_eq!(format_utc_iso8601(1_740_787_200), "2025-03-01T00:00:00Z");
    }
}
