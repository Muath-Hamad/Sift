package ios

import (
	"regexp"
	"strings"

	"github.com/Muath-Hamad/sift/internal/parse"
)

// Entry folding (task 2i.4) from docs/reference/ios-debuglog-anatomy.md §6
// and §9. A streaming state machine turns physical lines into entries:
//
//  1. A line that is not an entry line (no timestamp head) continues the
//     current entry — header dumps, call stacks, anything Cocoa prints
//     across lines.
//  2. An entry line from the uncaught-exception handler continues the
//     current entry when that entry is also the handler's, within 2 s, and
//     the new line is not the "exception:" line that opens a report; so
//     the five handler lines and the stack that follows fold into one
//     entry, and two crashes back to back stay two.
//  3. Otherwise → a new entry.
//
// Folding records has_stack, the exception chain (the handler's "name:"
// line) and the top app frame: the first frame whose binary image is the
// app prefix, else the first frame at all.

// crashFunc is the location function of the uncaught-exception handler
// (anatomy §9; src: Signal/src/AppDelegate.m at 5.21.0.54).
const crashFunc = "uncaughtExceptionHandler"

// foldWindowMs bounds how far apart two handler lines may be.
const foldWindowMs = 2_000

// frameRe is one call-stack frame as NSArray or joined output prints it:
//
//	"5   App                                 0x0000000104a1c2f8 -[ConversationViewController updateNavigationTitle] + 220",
//	0   App   0x0000000104a1c2f8 -[ConversationViewController updateNavigationTitle] + 220
//
// The captures are the binary image and the symbol without its offset.
var frameRe = regexp.MustCompile(`^\s*"?(\d+)\s+(\S+)\s+0x[0-9a-fA-F]+\s+(.+?)(?: \+ \d+)?"?,?$`)

type folder struct {
	thread    string // the process that wrote the current file (task 2i.7); empty for a lone file
	sink      parse.EntrySink
	appPrefix string
	version   string // the running app version, set by the parser from each launch block

	cur        *parse.Entry
	curMs      int64  // naive ms of the current entry's first line
	curCrash   bool   // the current entry is the handler's report
	firstOwn   string // the first frame outside Apple's images (SIF-73)
	firstFrame string
	text       int // bytes of line text the current entry holds
	count      int
}

// full says the current entry has reached the bound on what one entry
// may hold (parse.MaxEntryLines, parse.MaxEntryText).
func (f *folder) full() bool {
	return len(f.cur.Lines) >= parse.MaxEntryLines || f.text >= parse.MaxEntryText
}

// add folds ln into the current entry.
func (f *folder) add(ln parse.Line) {
	f.cur.Lines = append(f.cur.Lines, ln)
	f.text += len(ln.Text)
}

// line feeds one physical line.
func (f *folder) line(ln parse.Line) error {
	l, ok := parseLine(ln.Text)
	if !ok {
		if f.cur != nil && f.full() {
			// the entry is at its bound: the rest continues in an entry
			// that keeps its level, tag, thread and time (tasks 8.11, 9.2)
			prev := f.cur
			if err := f.flush(); err != nil {
				return err
			}
			f.cur = &parse.Entry{Section: parse.SectionLogger, Level: prev.Level, Tag: prev.Tag, Thread: prev.Thread, Version: prev.Version,
				TS: prev.TS, TSMs: prev.TSMs, Msg: ln.Text, Lines: []parse.Line{ln}, Continued: true}
			f.curMs, f.text = prev.TSMs, len(ln.Text)
			f.absorbFrame(ln.Text)
			return nil
		}
		if f.cur == nil {
			// a file that opens mid-entry: keep the line as its own entry
			f.cur = &parse.Entry{Section: parse.SectionLogger, Level: parse.LevelV, Msg: ln.Text, Lines: []parse.Line{ln}}
			f.text = len(ln.Text)
			return nil
		}
		f.add(ln)
		f.absorbFrame(ln.Text)
		return nil
	}
	ms, _ := naiveMs(l.TS)

	if f.cur != nil && !f.full() && f.curCrash && l.Func == crashFunc && !strings.HasPrefix(l.Msg, "exception: ") && within(ms, f.curMs) {
		f.add(ln)
		if name, ok := strings.CutPrefix(l.Msg, "name: "); ok && name != "" {
			f.cur.ExceptionChain = append(f.cur.ExceptionChain, name)
		}
		f.absorbFrame(l.Msg)
		return nil
	}

	if err := f.flush(); err != nil {
		return err
	}
	f.cur = &parse.Entry{
		Section: parse.SectionLogger,
		Level:   l.Level,
		Tag:     l.Tag(),
		Thread:  f.thread,
		Version: f.version,
		TS:      l.TS,
		TSMs:    ms,
		Msg:     l.Msg,
		Lines:   []parse.Line{ln},
	}
	f.text = len(ln.Text)
	f.curMs = ms
	f.curCrash = l.Func == crashFunc
	f.absorbFrame(l.Msg)
	return nil
}

func within(a, b int64) bool {
	d := a - b
	return d >= -foldWindowMs && d <= foldWindowMs
}

// absorbFrame records what a call-stack frame contributes.
func (f *folder) absorbFrame(text string) {
	m := frameRe.FindStringSubmatch(text)
	if m == nil {
		return
	}
	image, symbol := m[2], m[3]
	f.cur.HasStack = true
	if f.firstFrame == "" {
		f.firstFrame = symbol
	}
	if f.firstOwn == "" && !systemImage(image) {
		f.firstOwn = symbol
	}
	if f.cur.TopAppFrame == "" && f.appPrefix != "" && image == f.appPrefix {
		f.cur.TopAppFrame = symbol
	}
}

// flush emits the current entry. With no app prefix, or no frame under
// it, the top app frame is the first frame whose image is not Apple's —
// the app's own executable or one of its frameworks — and, failing that,
// the first frame (SIF-49, SIF-73).
func (f *folder) flush() error {
	if f.cur == nil {
		return nil
	}
	e := f.cur
	if e.HasStack && e.TopAppFrame == "" {
		e.TopAppFrame = f.firstOwn
		if e.TopAppFrame == "" {
			e.TopAppFrame = f.firstFrame
		}
	}
	f.cur, f.curCrash, f.firstFrame, f.firstOwn = nil, false, "", ""
	f.count++
	return f.sink.Entry(e)
}

// systemImage says whether a frame's image is Apple's rather than the
// app's: the dynamic libraries (libobjc, libdispatch, libsystem_*,
// libswift*, libc++), dyld, and the system frameworks a UIKit app's
// stacks pass through. Anything else — the app executable, whatever it
// is called, and the app's own frameworks — counts as the app.
func systemImage(image string) bool {
	if strings.HasPrefix(image, "lib") || image == "dyld" {
		return true
	}
	return appleFrameworks[image]
}

var appleFrameworks = map[string]bool{
	"CoreFoundation": true, "Foundation": true, "UIKitCore": true, "UIKit": true, "GraphicsServices": true,
	"CFNetwork": true, "Security": true, "QuartzCore": true, "CoreGraphics": true, "CoreData": true,
	"CoreServices": true, "WebKit": true, "AVFoundation": true, "AVFAudio": true, "SwiftUI": true,
	"Combine": true, "Network": true, "CoreTelephony": true, "UserNotifications": true, "PushKit": true,
	"CallKit": true, "Intents": true, "CoreLocation": true, "StoreKit": true, "CoreMedia": true,
	"AudioToolbox": true, "CoreAudio": true, "ImageIO": true, "CoreImage": true, "Metal": true,
	"CoreText": true, "CoreVideo": true, "VideoToolbox": true, "AuthenticationServices": true,
	"BackgroundTasks": true, "CryptoKit": true, "LocalAuthentication": true, "MessageUI": true,
	"Contacts": true, "ContactsUI": true, "CoreBluetooth": true, "Accelerate": true, "CloudKit": true,
	"CoreSpotlight": true, "UniformTypeIdentifiers": true, "Photos": true, "PhotosUI": true,
	"CoreMotion": true, "MapKit": true, "SafariServices": true, "WebCore": true, "JavaScriptCore": true,
	"CoreML": true, "Vision": true, "NaturalLanguage": true, "OSLog": true, "os": true,
}
