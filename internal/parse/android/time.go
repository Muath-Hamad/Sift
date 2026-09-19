package android

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Time resolution from docs/03-system-architecture.md §6.7.
//
// Wall-clock strings in the log carry an ambiguous zone abbreviation. The
// parser stores every timestamp "naive": the wall clock parsed as if it
// were UTC. Once the whole file has been read, the device's UTC offset is
// known and every naive value becomes an instant with
//
//	instant = naive − offset·60 000   (offset in minutes, local = UTC + offset)
//
// so EDT (−240) adds four hours. The sidecar writer and the Report apply
// this once at the end; nothing is buffered to do it.

const (
	loggerTSLayout = "2006-01-02 15:04:05.000"
	javaDateLayout = "Mon Jan 02 15:04:05 2006" // Date.toString() with the zone removed
	minute         = int64(60_000)
)

// naiveMs parses "2021-10-05 13:12:44.517 EDT" as UTC, ignoring the zone.
func naiveMs(ts string) (int64, bool) {
	if len(ts) < len(loggerTSLayout) {
		return 0, false
	}
	t, err := time.Parse(loggerTSLayout, ts[:len(loggerTSLayout)])
	if err != nil {
		return 0, false
	}
	return t.UnixMilli(), true
}

// zoneAbbrev returns the trailing zone token of a LOGGER timestamp.
func zoneAbbrev(ts string) string {
	i := strings.LastIndexByte(ts, ' ')
	if i < 0 {
		return ""
	}
	return ts[i+1:]
}

// logcatNaiveMs parses "10-05" + "13:18:02.230" using the anchor's year;
// if the result lands more than a day after the anchor the log crossed a
// year boundary, so the previous year applies.
func logcatNaiveMs(monthDay, hms string, anchorMs int64) (int64, bool) {
	if anchorMs == 0 {
		return 0, false
	}
	year := time.UnixMilli(anchorMs).UTC().Year()
	t, err := time.Parse("2006-01-02 15:04:05.000", strconv.Itoa(year)+"-"+monthDay+" "+hms)
	if err != nil {
		return 0, false
	}
	ms := t.UnixMilli()
	if ms > anchorMs+24*60*minute {
		t, err = time.Parse("2006-01-02 15:04:05.000", strconv.Itoa(year-1)+"-"+monthDay+" "+hms)
		if err != nil {
			return 0, false
		}
		ms = t.UnixMilli()
	}
	return ms, true
}

// javaDateNaiveMs parses Date.toString() output ("Sun Oct 03 22:14:07 EDT
// 2021") as if UTC, dropping the zone token.
func javaDateNaiveMs(s string) (int64, bool) {
	f := strings.Fields(s)
	if len(f) != 6 {
		return 0, false
	}
	t, err := time.Parse(javaDateLayout, strings.Join([]string{f[0], f[1], f[2], f[3], f[5]}, " "))
	if err != nil {
		return 0, false
	}
	return t.UnixMilli(), true
}

// resolveOffset derives the device's UTC offset in minutes from the
// SYSINFO anchor (a true instant) and the last LOGGER line's naive time,
// which is assumed to be within a minute before the anchor: the
// difference, rounded to the nearest 15 minutes, is the offset.
func resolveOffset(anchorMs, lastNaiveMs int64) int {
	diff := lastNaiveMs - anchorMs
	q := 15 * minute
	// round half away from zero
	var r int64
	if diff >= 0 {
		r = (diff + q/2) / q
	} else {
		r = (diff - q/2) / q
	}
	return int(r * 15)
}

// maxOffsetMin is the widest real UTC offset, +14:00 (Line Islands) and
// the mirror of it; −12:00 is the real western edge, but a symmetric bound
// is enough to throw out an anchor days away.
const maxOffsetMin = 14 * 60

// plausibleOffset says whether off could be a device's zone.
func plausibleOffset(off int) bool { return off >= -maxOffsetMin && off <= maxOffsetMin }

var gmtOffsetRe = regexp.MustCompile(`^(?:GMT|UTC)([+-])(\d{1,2})(?::?(\d\d))?$`)

// abbrevOffset resolves a zone token without an anchor: "GMT+05:30" and
// friends carry their offset; "UTC"/"GMT"/"Z" are zero; an abbreviation
// Go's zone tables know (only the local zone's, in practice) resolves;
// anything else is unresolved.
func abbrevOffset(abbrev string) (int, bool) {
	switch abbrev {
	case "", "UTC", "GMT", "Z":
		return 0, abbrev != ""
	}
	if m := gmtOffsetRe.FindStringSubmatch(abbrev); m != nil {
		h, _ := strconv.Atoi(m[2])
		mi, _ := strconv.Atoi(m[3])
		off := h*60 + mi
		if m[1] == "-" {
			off = -off
		}
		return off, true
	}
	if t, err := time.Parse("MST", abbrev); err == nil {
		name, off := t.Zone()
		if off != 0 && name == abbrev {
			return off / 60, true
		}
	}
	return 0, false
}

// resolve converts a naive ms to an instant.
func resolve(naiveMs int64, offsetMin int) int64 {
	if naiveMs == 0 {
		return 0
	}
	return naiveMs - int64(offsetMin)*minute
}
