// Package ios parses the owner's build of Signal iOS
// 5.21.x. The grammar is docs/reference/ios-debuglog-anatomy.md, written
// from real device output, and the oracle every test here asserts against
// is testdata/ios/debuglog-mock-5.21.27.txt. Nothing in this package is
// derived from the Android grammar. Task 2i.0b adds detection; the parser
// itself lands with tasks 2i.1–2i.5. See docs/04-tasks.md §Phase 2i.
package ios
