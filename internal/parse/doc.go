// Package parse defines the platform-neutral parser contract: the
// Parser interface, Detect, the registry, and the Report and Entry
// shapes every platform fills. Concrete grammars live in the android
// and ios subpackages. This package imports nothing else under
// internal/ — text in, structs out. See docs/03-system-architecture.md §6 and §18.
package parse
