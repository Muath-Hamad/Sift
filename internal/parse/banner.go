package parse

import (
	"hash/fnv"
	"strings"
)

// A zip may carry several logs (an iOS report holds up to five: rolled
// main-app files, the share extension, the notification service extension;
// anatomy §1). For a platform whose Registration says MultiLog, ingest
// writes them into one log.txt, each behind a banner line naming the
// member, so a parser can attribute what follows to a file — and to a
// process — without ingest learning any platform's grammar. A lone log is
// never prefixed, so a single-log upload stays byte for byte the log.
const (
	bannerPrefix = "===== FILE: "
	bannerSuffix = " ====="
)

// FileBanner is the line written before a member's text.
func FileBanner(name string) string {
	return bannerPrefix + name + bannerSuffix
}

// FileBannerName reports whether line is a file banner and, if so, names
// the member.
func FileBannerName(line string) (name string, ok bool) {
	line = strings.TrimSuffix(line, "\r")
	if len(line) <= len(bannerPrefix)+len(bannerSuffix) || !strings.HasPrefix(line, bannerPrefix) || !strings.HasSuffix(line, bannerSuffix) {
		return "", false
	}
	return line[len(bannerPrefix) : len(line)-len(bannerSuffix)], true
}

// MainThreadID is the sidecar's thread id for "main" and for entries with
// no thread at all.
const MainThreadID uint32 = 0xFFFFFFFF

// ThreadID maps an entry's thread string to the sidecar's numeric field,
// the same way for the writer and for a filter. "main" and "" are
// MainThreadID; a numeric string is its value; a logcat thread "pid tid"
// keeps the tid; any other name — an iOS process such as NSE — is a
// stable hash with the top bit set, so it never collides with a real tid.
func ThreadID(section Section, thread string) uint32 {
	if thread == "main" || thread == "" {
		return MainThreadID
	}
	s := thread
	if section == SectionLogcat {
		if i := strings.LastIndexByte(s, ' '); i >= 0 {
			s = s[i+1:]
		}
	}
	var n uint32
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return nameThreadID(thread)
		}
		n = n*10 + uint32(c-'0')
	}
	return n
}

func nameThreadID(name string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(name))
	id := h.Sum32() | 1<<31
	if id == MainThreadID {
		id ^= 1
	}
	return id
}
