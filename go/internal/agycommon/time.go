package agycommon

import "time"

// FormatUTCISO8601 formats Unix epoch seconds as "YYYY-MM-DDTHH:MM:SSZ".
func FormatUTCISO8601(unixSecs int64) string {
	return time.Unix(unixSecs, 0).UTC().Format("2006-01-02T15:04:05Z")
}

// NowUTCISO8601 returns the current UTC time formatted as "YYYY-MM-DDTHH:MM:SSZ".
func NowUTCISO8601() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}
