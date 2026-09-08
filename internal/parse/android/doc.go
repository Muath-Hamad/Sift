// Package android parses Signal-format Android debug logs: the banner
// splitter, the prefix section parsers, the LOGGER and LOGCAT line
// grammars, and entry folding. The oracle is
// testdata/android/debuglog-mock-5.24.7.40.txt. See docs/03-system-architecture.md §6.
package android
