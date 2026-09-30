package parse

import (
	"bufio"
	"fmt"
	"io"
)

// Registration describes one platform: how to recognise its logs from the
// first bytes, and how to make a parser for them.
type Registration struct {
	Platform Platform

	// Sniff looks at the head of a decompressed file — up to the bufio
	// buffer size, typically the first few KB — and says whether this
	// platform produced it. It must not be fooled by the other platform.
	Sniff func(head []byte) bool

	// New returns a fresh Parser. Parsers may keep per-file state, so one
	// is made per Parse.
	New func() Parser

	// Split breaks a raw body line into display parts for the lines API.
	// Optional: without it the whole line is shown as the message.
	Split func(section Section, raw string) LineParts

	// MultiLog says a zip from this platform may carry several logs;
	// ingest then keeps them all, in archive order, each behind a
	// FileBanner line. Without it a second log member rejects the upload
	// (§5.2).
	MultiLog bool

	// Device reads what a stored log says about the device and the build
	// that wrote it, for a report's Device tab (task 11.3). Optional:
	// without it the platform's reports have no such tab.
	Device func(r io.Reader) (*DeviceFacts, error)
}

// Registry is the set of known platforms. main builds one and hands it to
// ingest; tests build their own. Registration is explicit rather than via
// init() so nothing depends on import side effects.
type Registry struct {
	regs []Registration
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{} }

// Register adds a platform. Registering the same platform twice, or a
// registration missing Sniff or New, is an error.
func (r *Registry) Register(reg Registration) error {
	if reg.Platform == "" || reg.Sniff == nil || reg.New == nil {
		return fmt.Errorf("parse: registration for %q is incomplete", reg.Platform)
	}
	for _, have := range r.regs {
		if have.Platform == reg.Platform {
			return fmt.Errorf("parse: platform %q registered twice", reg.Platform)
		}
	}
	r.regs = append(r.regs, reg)
	return nil
}

// Platforms lists registered platforms in registration order.
func (r *Registry) Platforms() []Platform {
	out := make([]Platform, len(r.regs))
	for i, reg := range r.regs {
		out[i] = reg.Platform
	}
	return out
}

// Detect peeks at the head of br without consuming it and returns the
// platform that claims the file. The reader is left exactly as it was, so
// the parser then reads from byte 0. Give br a buffer of at least a few
// KB; Detect looks at what fits.
func (r *Registry) Detect(br *bufio.Reader) (Platform, bool) {
	head, err := br.Peek(br.Size())
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		// A read error means the file is unreadable; nobody claims it.
		if len(head) == 0 {
			return "", false
		}
	}
	for _, reg := range r.regs {
		if reg.Sniff(head) {
			return reg.Platform, true
		}
	}
	return "", false
}

// Device returns the platform's device reader, if it has one (11.3).
func (r *Registry) Device(p Platform) (func(io.Reader) (*DeviceFacts, error), bool) {
	for _, reg := range r.regs {
		if reg.Platform == p && reg.Device != nil {
			return reg.Device, true
		}
	}
	return nil, false
}

// Split returns the platform's line splitter, or a fallback that shows
// the raw line as the message.
func (r *Registry) Split(p Platform) func(Section, string) LineParts {
	for _, reg := range r.regs {
		if reg.Platform == p && reg.Split != nil {
			return reg.Split
		}
	}
	return func(_ Section, raw string) LineParts { return LineParts{Msg: raw} }
}

// Parser returns a new parser for the platform.
func (r *Registry) Parser(p Platform) (Parser, bool) {
	for _, reg := range r.regs {
		if reg.Platform == p {
			return reg.New(), true
		}
	}
	return nil, false
}

// MultiLog reports whether p's zips may carry several logs.
func (r *Registry) MultiLog(p Platform) bool {
	for _, reg := range r.regs {
		if reg.Platform == p {
			return reg.MultiLog
		}
	}
	return false
}
