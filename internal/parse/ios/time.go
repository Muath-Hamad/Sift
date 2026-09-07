package ios

import "time"

// tsLayout is the entry timestamp (anatomy §4) with the colon that
// precedes the milliseconds swapped for the dot Go's layouts require.
const tsLayout = "2006/01/02 15:04:05.000"

// naiveMs parses "2026/09/05 13:26:53:658" as UTC. iOS timestamps are
// UTC already, so the value is the instant itself; the name matches the
// Android parser's convention that the sidecar resolves offsets later.
func naiveMs(ts string) (int64, bool) {
	if len(ts) != 23 || ts[19] != ':' {
		return 0, false
	}
	t, err := time.Parse(tsLayout, ts[:19]+"."+ts[20:])
	if err != nil {
		return 0, false
	}
	return t.UnixMilli(), true
}
