#[cfg(unix)]
#[repr(C)]
#[derive(Default)]
struct Tm {
    tm_sec: i32,
    tm_min: i32,
    tm_hour: i32,
    tm_mday: i32,
    tm_mon: i32,
    tm_year: i32,
    tm_wday: i32,
    tm_yday: i32,
    tm_isdst: i32,
    tm_gmtoff: isize,
    tm_zone: *const u8,
}

#[cfg(unix)]
extern "C" {
    fn localtime_r(timep: *const i64, result: *mut Tm) -> *mut Tm;
}

#[derive(Clone, Copy, Debug)]
pub struct LocalTime {
    pub year: i32,
    pub mon: i32,  // 1..=12
    pub mday: i32, // 1..=31
    pub hour: i32, // 0..=23
    pub min: i32,  // 0..=59
    pub sec: i32,  // 0..=59
    pub wday: i32, // 0=Sun..=6=Sat
}

fn utc_fallback(unix_secs: i64) -> LocalTime {
    let clamped = unix_secs.max(0) as u64;
    let (year, mon, mday, hour, min, sec) = agy_common::time::unix_secs_to_utc(clamped);
    let days = unix_secs.div_euclid(86_400);
    // 1970-01-01 was Thursday (4)
    let wday = (days.rem_euclid(7) + 4).rem_euclid(7) as i32;
    LocalTime {
        year: year as i32,
        mon: mon as i32,
        mday: mday as i32,
        hour: hour as i32,
        min: min as i32,
        sec: sec as i32,
        wday,
    }
}

#[cfg(unix)]
pub fn local_now(unix_secs: i64) -> LocalTime {
    let mut tm = Tm::default();
    // SAFETY: `localtime_r` is thread-safe and writes into our stack-allocated `Tm`.
    let res = unsafe { localtime_r(&unix_secs, &mut tm) };
    if res.is_null() {
        return utc_fallback(unix_secs);
    }
    LocalTime {
        year: tm.tm_year.saturating_add(1900),
        mon: tm.tm_mon.saturating_add(1),
        mday: tm.tm_mday,
        hour: tm.tm_hour,
        min: tm.tm_min,
        sec: tm.tm_sec,
        wday: tm.tm_wday,
    }
}

#[cfg(not(unix))]
pub fn local_now(unix_secs: i64) -> LocalTime {
    utc_fallback(unix_secs)
}

pub fn format_timestamp(unix_secs: i64) -> String {
    let lt = local_now(unix_secs);
    format!(
        "{:04}-{:02}-{:02} {:02}:{:02}:{:02}",
        lt.year, lt.mon, lt.mday, lt.hour, lt.min, lt.sec
    )
}

fn parse_scaled_duration(v: &str, mult: f64, orig: &str) -> Result<u64, String> {
    let f: f64 = v.parse().map_err(|_| format!("invalid duration: {}", orig))?;
    if !f.is_finite() || f < 0.0 {
        return Err(format!("invalid duration: {}", orig));
    }
    let secs = f * mult;
    if !secs.is_finite() || secs < 0.0 || secs >= (u64::MAX as f64) {
        return Err(format!("duration out of range: {}", orig));
    }
    Ok(secs as u64)
}

pub fn parse_duration(s: &str) -> Result<u64, String> {
    let t = s.trim();
    if let Some(v) = t.strip_suffix('h') {
        return parse_scaled_duration(v, 3600.0, s);
    }
    if let Some(v) = t.strip_suffix('m') {
        return parse_scaled_duration(v, 60.0, s);
    }
    if let Some(v) = t.strip_suffix('s') {
        return parse_scaled_duration(v, 1.0, s);
    }
    t.parse::<u64>()
        .map_err(|_| format!("invalid duration: {}", s))
}

#[inline]
fn split_5_fields(expr: &str) -> Option<[&str; 5]> {
    let mut it = expr.split_whitespace();
    let f0 = it.next()?;
    let f1 = it.next()?;
    let f2 = it.next()?;
    let f3 = it.next()?;
    let f4 = it.next()?;
    if it.next().is_some() {
        return None;
    }
    Some([f0, f1, f2, f3, f4])
}

fn match_cron_field(val: i32, pattern: &str, min_val: i32) -> bool {
    let pat = pattern.trim();
    if pat == "*" {
        return true;
    }
    for part in pat.split(',') {
        let part = part.trim();
        if part.is_empty() {
            continue;
        }
        if let Some((base, step_str)) = part.split_once('/') {
            let Ok(step) = step_str.parse::<i32>() else {
                continue;
            };
            if step <= 0 {
                continue;
            }
            if base == "*" {
                if val.checked_sub(min_val).is_some_and(|d| d >= 0 && d % step == 0) {
                    return true;
                }
            } else if let Some((start_s, end_s)) = base.split_once('-') {
                if let (Ok(start), Ok(end)) = (start_s.parse::<i32>(), end_s.parse::<i32>()) {
                    if val >= start
                        && val <= end
                        && val.checked_sub(start).is_some_and(|d| d % step == 0)
                    {
                        return true;
                    }
                }
            } else if let Ok(start) = base.parse::<i32>() {
                if val >= start && val.checked_sub(start).is_some_and(|d| d % step == 0) {
                    return true;
                }
            }
        } else if let Some((start_s, end_s)) = part.split_once('-') {
            if let (Ok(start), Ok(end)) = (start_s.parse::<i32>(), end_s.parse::<i32>()) {
                if val >= start && val <= end {
                    return true;
                }
            }
        } else if let Ok(exact) = part.parse::<i32>() {
            if val == exact {
                return true;
            }
        }
    }
    false
}

fn match_cron_dow(wday: i32, pattern: &str) -> bool {
    if match_cron_field(wday, pattern, 0) {
        return true;
    }
    // Standard Vixie/POSIX cron allows 7 as an alias for Sunday (0).
    wday == 0 && match_cron_field(7, pattern, 0)
}

pub fn local_minute_key(lt: LocalTime) -> i64 {
    ((((lt.year as i64) * 100 + (lt.mon as i64)) * 100 + (lt.mday as i64)) * 100
        + (lt.hour as i64))
        * 100
        + (lt.min as i64)
}

pub fn matches_cron(expr: &str, lt: LocalTime) -> bool {
    let Some(fields) = split_5_fields(expr) else {
        return false;
    };
    match_cron_field(lt.min, fields[0], 0)
        && match_cron_field(lt.hour, fields[1], 0)
        && match_cron_field(lt.mday, fields[2], 1)
        && match_cron_field(lt.mon, fields[3], 1)
        && match_cron_dow(lt.wday, fields[4])
}

fn field_has_any_match(pattern: &str, min_val: i32, max_val: i32) -> bool {
    (min_val..=max_val).any(|v| match_cron_field(v, pattern, min_val))
}

/// Computes the earliest Unix timestamp (in seconds, aligned to minute `:00`)
/// strictly after `after_unix_secs` (starting at the next minute boundary)
/// that matches the 5-field cron expression `expr`.
///
/// Returns `None` if `expr` is malformed or has no match within 4 years.
pub fn next_match_unix_secs(expr: &str, after_unix_secs: i64) -> Option<i64> {
    let fields = split_5_fields(expr)?;
    if !field_has_any_match(fields[0], 0, 59)
        || !field_has_any_match(fields[1], 0, 23)
        || !field_has_any_match(fields[2], 1, 31)
        || !field_has_any_match(fields[3], 1, 12)
        || !(0..=6).any(|v| match_cron_dow(v, fields[4]))
    {
        return None;
    }

    let start_t = after_unix_secs
        .div_euclid(60)
        .checked_add(1)?
        .checked_mul(60)?;
    let max_t = start_t.saturating_add(4 * 366 * 86_400);
    let mut t = start_t;
    let mut steps = 0usize;
    const MAX_STEPS: usize = 10_000;

    while t <= max_t && steps < MAX_STEPS {
        steps += 1;
        let lt = local_now(t);
        if !match_cron_field(lt.mon, fields[3], 1)
            || !match_cron_field(lt.mday, fields[2], 1)
            || !match_cron_dow(lt.wday, fields[4])
        {
            // Advance safely toward the next day without skipping 00:xx on DST spring-forward.
            if lt.hour < 22 {
                let mins_to_22 = (22 - lt.hour) * 60 - lt.min;
                t = t.saturating_add((mins_to_22.max(1) as i64) * 60);
            } else {
                t = t.saturating_add(((60 - lt.min).max(1) as i64) * 60);
            }
            continue;
        }
        if !match_cron_field(lt.hour, fields[1], 0) {
            t = t.saturating_add(((60 - lt.min).max(1) as i64) * 60);
            continue;
        }
        if !match_cron_field(lt.min, fields[0], 0) {
            t = t.saturating_add(60);
            continue;
        }
        return Some(t);
    }

    None
}

#[cfg(test)]
mod tests {
    use super::{local_now, matches_cron, next_match_unix_secs, parse_duration, LocalTime};

    #[test]
    fn duration_parsing() {
        assert_eq!(parse_duration("4h").unwrap(), 14400);
        assert_eq!(parse_duration("30m").unwrap(), 1800);
        assert_eq!(parse_duration("15s").unwrap(), 15);
        assert_eq!(parse_duration("60").unwrap(), 60);
    }

    #[test]
    fn cron_matching() {
        let dt = LocalTime {
            year: 2026,
            mon: 11,
            mday: 29,
            hour: 3,
            min: 15,
            sec: 0,
            wday: 0,
        };
        assert!(matches_cron("*/5 3 * * 0", dt));
        assert!(matches_cron("15 1-5 29 11 *", dt));
        assert!(!matches_cron("0 3 * * *", dt));
    }

    #[test]
    fn next_match_finds_exact_next_minute_and_rejects_invalid() {
        let base: i64 = 1_796_000_017; // mid-minute
        let every_min = next_match_unix_secs("* * * * *", base).unwrap();
        assert_eq!(every_min, (base / 60 + 1) * 60);
        assert!(matches_cron("* * * * *", local_now(every_min)));

        let every_5 = next_match_unix_secs("*/5 * * * *", base).unwrap();
        assert!(every_5 > base);
        assert_eq!(every_5 % 60, 0);
        let lt5 = local_now(every_5);
        assert!(matches_cron("*/5 * * * *", lt5));
        let mut probe = (base / 60 + 1) * 60;
        while probe < every_5 {
            assert!(!matches_cron("*/5 * * * *", local_now(probe)));
            probe += 60;
        }

        let daily = next_match_unix_secs("0 3 * * *", base).unwrap();
        assert!(daily > base);
        assert!(daily - base <= 25 * 3600);
        let ltd = local_now(daily);
        assert_eq!((ltd.hour, ltd.min), (3, 0));

        assert_eq!(next_match_unix_secs("bad", base), None);
        assert_eq!(next_match_unix_secs("60 * * * *", base), None);
        assert_eq!(next_match_unix_secs("0 0 31 2 *", base), None);
        assert_eq!(next_match_unix_secs("* * * * *", i64::MAX), None);
    }

    #[test]
    fn duration_rejects_negative_nan_inf_and_cron_handles_range_step_and_overflow() {
        for bad in ["-5s", "-1m", "-0.5h", "NaN s", "NaNs", "infs", "1e30s", "-1"] {
            assert!(parse_duration(bad).is_err(), "expected error for {:?}", bad);
        }

        let dt = LocalTime {
            year: 2026,
            mon: 11,
            mday: 29,
            hour: 5,
            min: 7,
            sec: 0,
            wday: 0,
        };
        assert!(matches_cron("1-10/2 * * * *", dt)); // 1, 3, 5, 7, 9
        assert!(!matches_cron("2-10/2 * * * *", dt)); // 2, 4, 6, 8, 10
        assert!(!matches_cron("1-5/2 * * * *", dt)); // out of range
        // Must not overflow/panic on extreme negative start in step expression
        assert!(!matches_cron("-2147483648/2 * * * *", dt));
    }
}
