package parse

import "testing"

func TestFileBannerRoundTrips(t *testing.T) {
	name := "com.example.app.SignalNSE 2026-09-05--13-26-48-346.log"
	line := FileBanner(name)
	if line != "===== FILE: "+name+" =====" {
		t.Errorf("banner = %q", line)
	}
	if got, ok := FileBannerName(line); !ok || got != name {
		t.Errorf("FileBannerName(%q) = %q, %v", line, got, ok)
	}
	if got, ok := FileBannerName(line + "\r"); !ok || got != name {
		t.Errorf("with CR: %q, %v", got, ok)
	}
	for _, s := range []string{"", "===== FILE:  =====", "===== FILE: x", "FILE: x =====", "2026/09/05 13:26:53:658  💛 [A.m:1 f]: ===== FILE: x =====", "========= LOGGER =========="} {
		if _, ok := FileBannerName(s); ok {
			t.Errorf("%q taken for a banner", s)
		}
	}
}

func TestThreadIDMapsNamesStably(t *testing.T) {
	if ThreadID(SectionLogger, "") != MainThreadID || ThreadID(SectionLogger, "main") != MainThreadID {
		t.Error("empty and main must be MainThreadID")
	}
	if ThreadID(SectionLogger, "123") != 123 || ThreadID(SectionLogcat, "4567 89") != 89 {
		t.Error("numeric ids must be their value; a logcat pid tid keeps the tid")
	}
	nse, sae := ThreadID(SectionLogger, "NSE"), ThreadID(SectionLogger, "SAE")
	if nse == sae || nse == MainThreadID || sae == MainThreadID || nse&(1<<31) == 0 || sae&(1<<31) == 0 {
		t.Errorf("named threads: NSE %d SAE %d", nse, sae)
	}
	if ThreadID(SectionLogger, "NSE") != nse || ThreadID(SectionLogcat, "NSE") != nse {
		t.Error("a name must map the same way every time")
	}
}
