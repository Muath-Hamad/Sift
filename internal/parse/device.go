package parse

// DeviceFacts is what a log says about the device and the build that
// wrote it (task 11.3): labelled rows in groups, for a report's Device
// tab. A platform that can read them registers a Device reader; the words
// are the platform's, the layout the web's.
type DeviceFacts struct {
	Groups []FactGroup
}

// FactGroup is one heading of the Device tab and its rows.
type FactGroup struct {
	Title string
	Rows  []Fact
}

// Fact is one row: what it is, its value, a quieter note beside the value,
// and whether the value is a warning (a failed jailbreak check).
type Fact struct {
	Label string
	Value string
	Note  string
	Warn  bool
}

// Empty is whether the log said nothing at all about its device.
func (d *DeviceFacts) Empty() bool {
	if d == nil {
		return true
	}
	for _, g := range d.Groups {
		if len(g.Rows) > 0 {
			return false
		}
	}
	return true
}
