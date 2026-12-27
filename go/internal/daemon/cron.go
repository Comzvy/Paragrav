package daemon

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// FormatTimestamp formats unix seconds as local "YYYY-MM-DD HH:MM:SS".
func FormatTimestamp(unixSecs int64) string {
	return time.Unix(unixSecs, 0).Local().Format("2006-01-02 15:04:05")
}

// ParseDuration parses strings like "2d", "4h", "30m", "15s", or integer seconds.
func ParseDuration(s string) (uint64, error) {
	t := strings.TrimSpace(s)
	scale := func(num string, mult float64) (uint64, error) {
		f, err := strconv.ParseFloat(num, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return 0, fmt.Errorf("invalid duration: %s", s)
		}
		secs := f * mult
		if math.IsNaN(secs) || math.IsInf(secs, 0) || secs < 0 || secs >= 18446744073709551616.0 {
			return 0, fmt.Errorf("duration out of range: %s", s)
		}
		return uint64(secs), nil
	}
	if strings.HasSuffix(t, "d") {
		return scale(strings.TrimSuffix(t, "d"), 86400)
	}
	if strings.HasSuffix(t, "h") {
		return scale(strings.TrimSuffix(t, "h"), 3600)
	}
	if strings.HasSuffix(t, "m") {
		return scale(strings.TrimSuffix(t, "m"), 60)
	}
	if strings.HasSuffix(t, "s") {
		return scale(strings.TrimSuffix(t, "s"), 1)
	}
	v, err := strconv.ParseUint(t, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid duration: %s", s)
	}
	return v, nil
}

func cronFieldSyntaxOK(pattern string) bool {
	pat := strings.TrimSpace(pattern)
	if pat == "" {
		return false
	}
	for _, part := range strings.Split(pat, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return false
		}
		if base, stepStr, hasStep := strings.Cut(part, "/"); hasStep {
			step, err := strconv.Atoi(stepStr)
			if err != nil || step <= 0 {
				return false
			}
			part = base
		}
		if part == "*" {
			continue
		}
		if startS, endS, hasRange := strings.Cut(part, "-"); hasRange {
			if _, err := strconv.Atoi(startS); err != nil {
				return false
			}
			if _, err := strconv.Atoi(endS); err != nil {
				return false
			}
			continue
		}
		if _, err := strconv.Atoi(part); err != nil {
			return false
		}
	}
	return true
}

// ValidateCron reports whether expr is a usable 5-field cron expression.
func ValidateCron(expr string) error {
	fields, ok := split5Fields(expr)
	if !ok {
		return fmt.Errorf("cron expression must have 5 fields")
	}
	mins := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for i, field := range fields {
		if !cronFieldSyntaxOK(field) {
			return fmt.Errorf("invalid cron field %q", field)
		}
		matched := false
		for v := mins[i][0]; v <= mins[i][1]; v++ {
			if i == 4 {
				if matchCronDOW(v, field) {
					matched = true
					break
				}
				continue
			}
			if matchCronField(v, field, mins[i][0]) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("cron field %q matches no valid values", field)
		}
	}
	return nil
}

func split5Fields(expr string) ([5]string, bool) {
	var out [5]string
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return out, false
	}
	copy(out[:], fields)
	return out, true
}

func matchCronField(val int, pattern string, minVal int) bool {
	pat := strings.TrimSpace(pattern)
	if pat == "*" {
		return true
	}
	for _, part := range strings.Split(pat, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if base, stepStr, hasStep := strings.Cut(part, "/"); hasStep {
			step, err := strconv.Atoi(stepStr)
			if err != nil || step <= 0 {
				continue
			}
			if base == "*" {
				if val >= minVal && (val-minVal)%step == 0 {
					return true
				}
			} else if startS, endS, hasRange := strings.Cut(base, "-"); hasRange {
				start, e1 := strconv.Atoi(startS)
				end, e2 := strconv.Atoi(endS)
				if e1 == nil && e2 == nil && val >= start && val <= end && (val-start)%step == 0 {
					return true
				}
			} else if start, err := strconv.Atoi(base); err == nil {
				if val >= start && (val-start)%step == 0 {
					return true
				}
			}
		} else if startS, endS, hasRange := strings.Cut(part, "-"); hasRange {
			start, e1 := strconv.Atoi(startS)
			end, e2 := strconv.Atoi(endS)
			if e1 == nil && e2 == nil && val >= start && val <= end {
				return true
			}
		} else if exact, err := strconv.Atoi(part); err == nil && val == exact {
			return true
		}
	}
	return false
}

func matchCronDOW(wday int, pattern string) bool {
	if matchCronField(wday, pattern, 0) {
		return true
	}
	return wday == 0 && matchCronField(7, pattern, 0)
}

// LocalMinuteKey returns a comparable integer YYYYMMDDHHMM for local time t.
func LocalMinuteKey(t time.Time) int64 {
	lt := t.Local()
	return ((((int64(lt.Year())*100+int64(lt.Month()))*100+int64(lt.Day()))*100+int64(lt.Hour()))*100 + int64(lt.Minute()))
}

// MatchesCron reports whether t matches a 5-field cron expression in local time.
func MatchesCron(expr string, t time.Time) bool {
	fields, ok := split5Fields(expr)
	if !ok {
		return false
	}
	lt := t.Local()
	return matchCronField(lt.Minute(), fields[0], 0) &&
		matchCronField(lt.Hour(), fields[1], 0) &&
		matchCronField(lt.Day(), fields[2], 1) &&
		matchCronField(int(lt.Month()), fields[3], 1) &&
		matchCronDOW(int(lt.Weekday()), fields[4])
}

func fieldHasAnyMatch(pattern string, minVal, maxVal int) bool {
	for v := minVal; v <= maxVal; v++ {
		if matchCronField(v, pattern, minVal) {
			return true
		}
	}
	return false
}

// NextMatchUnixSecs computes the earliest minute-aligned Unix timestamp strictly after afterUnixSecs.
func NextMatchUnixSecs(expr string, afterUnixSecs int64) (int64, bool) {
	fields, ok := split5Fields(expr)
	if !ok {
		return 0, false
	}
	if !fieldHasAnyMatch(fields[0], 0, 59) ||
		!fieldHasAnyMatch(fields[1], 0, 23) ||
		!fieldHasAnyMatch(fields[2], 1, 31) ||
		!fieldHasAnyMatch(fields[3], 1, 12) ||
		!func() bool {
			for v := 0; v <= 6; v++ {
				if matchCronDOW(v, fields[4]) {
					return true
				}
			}
			return false
		}() {
		return 0, false
	}
	if afterUnixSecs > math.MaxInt64-120 {
		return 0, false
	}
	startT := (afterUnixSecs/60 + 1) * 60
	if afterUnixSecs < 0 && afterUnixSecs%60 != 0 {
		startT = (afterUnixSecs / 60) * 60
	}
	maxT := startT + 4*366*86400
	t := startT
	for steps := 0; t <= maxT && steps < 10000; steps++ {
		lt := time.Unix(t, 0).Local()
		if !matchCronField(int(lt.Month()), fields[3], 1) ||
			!matchCronField(lt.Day(), fields[2], 1) ||
			!matchCronDOW(int(lt.Weekday()), fields[4]) {
			if lt.Hour() < 22 {
				mins := (22-lt.Hour())*60 - lt.Minute()
				if mins < 1 {
					mins = 1
				}
				t += int64(mins) * 60
			} else {
				mins := 60 - lt.Minute()
				if mins < 1 {
					mins = 1
				}
				t += int64(mins) * 60
			}
			continue
		}
		if !matchCronField(lt.Hour(), fields[1], 0) {
			mins := 60 - lt.Minute()
			if mins < 1 {
				mins = 1
			}
			t += int64(mins) * 60
			continue
		}
		if !matchCronField(lt.Minute(), fields[0], 0) {
			t += 60
			continue
		}
		return t, true
	}
	return 0, false
}
