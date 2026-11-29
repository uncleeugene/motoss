package pkt

import (
	"bytes"
	"fmt"
	"strconv"
	"time"
)

var months = map[string]time.Month{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

// ParseDate parses an FTS-0001 message date. It accepts the standard
// "DD Mon YY  HH:MM:SS" and the SEAdog form "Www DD Mon YY HH:MM", with any
// amount of space between the parts. Two-digit years 00..79 are 2000..2079,
// 80..99 are 1980..1999. The date has no time zone; the result is in UTC
// and should be corrected with the message's TZUTC kludge when present.
func ParseDate(b []byte) (time.Time, error) {
	f := bytes.Fields(b)
	if len(f) == 5 && len(f[0]) == 3 && !isDigits(f[0]) { // SEAdog: drop the weekday
		f = f[1:]
	}
	if len(f) != 4 {
		return time.Time{}, fmt.Errorf("pkt: unrecognised date %q", b)
	}
	day, err1 := strconv.Atoi(string(f[0]))
	mon, okMon := months[string(bytes.ToLower(f[1]))]
	yy, err2 := strconv.Atoi(string(f[2]))
	clock := bytes.Split(f[3], []byte{':'})
	if err1 != nil || !okMon || err2 != nil || len(f[2]) != 2 || (len(clock) != 2 && len(clock) != 3) {
		return time.Time{}, fmt.Errorf("pkt: unrecognised date %q", b)
	}
	var hms [3]int
	for i, c := range clock {
		n, err := strconv.Atoi(string(c))
		if err != nil || !isDigits(c) {
			return time.Time{}, fmt.Errorf("pkt: unrecognised date %q", b)
		}
		hms[i] = n
	}
	year := 1900 + yy
	if yy < 80 {
		year = 2000 + yy
	}
	t := time.Date(year, mon, day, hms[0], hms[1], hms[2], 0, time.UTC)
	if t.Day() != day || t.Hour() != hms[0] || t.Minute() != hms[1] || t.Second() != hms[2] {
		return time.Time{}, fmt.Errorf("pkt: date out of range %q", b)
	}
	return t, nil
}

// FormatDate formats t as "DD Mon YY  HH:MM:SS" (19 bytes), in t's own
// location.
func FormatDate(t time.Time) []byte {
	return []byte(t.Format("02 Jan 06  15:04:05"))
}

func isDigits(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, c := range b {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
