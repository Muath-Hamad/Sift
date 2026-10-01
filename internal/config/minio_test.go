package config

import (
	"strings"
	"testing"
	"time"
)

// TestMinioImport is task 11.14: SIFT_MINIO_COMMAND turns the admin's
// import on, trimmed, empty meaning off; SIFT_MINIO_TIMEOUT bounds a run,
// 10m by default, and must be a positive duration; the settings page lists
// both, with a URL's user and password in the command masked.
func TestMinioImport(t *testing.T) {
	load := func(m map[string]string) (Config, error) {
		m["SIFT_ADMIN_PASSWORD"] = "x"
		return Load(env(m))
	}
	c, err := load(map[string]string{})
	if err != nil || c.MinioCommand != "" || c.MinioTimeout != 10*time.Minute {
		t.Fatalf("the defaults = %q, %s, %v", c.MinioCommand, c.MinioTimeout, err)
	}
	c, err = load(map[string]string{"SIFT_MINIO_COMMAND": `  mc cp --recursive minio/logs/ "$SIFT_IMPORT_DIR/"  `, "SIFT_MINIO_TIMEOUT": "45m"})
	if err != nil || c.MinioCommand != `mc cp --recursive minio/logs/ "$SIFT_IMPORT_DIR/"` || c.MinioTimeout != 45*time.Minute {
		t.Errorf("a command and a timeout = %q, %s, %v", c.MinioCommand, c.MinioTimeout, err)
	}
	for _, bad := range []string{"0", "-5m", "ten minutes"} {
		if _, err := load(map[string]string{"SIFT_MINIO_TIMEOUT": bad}); err == nil || !strings.HasPrefix(err.Error(), "SIFT_MINIO_TIMEOUT must be a positive duration") {
			t.Errorf("SIFT_MINIO_TIMEOUT=%q = %v", bad, err)
		}
	}

	c.MinioCommand = `mc cp https://AKIA1:s3cr3t/x@minio.example.com/logs/ "$SIFT_IMPORT_DIR/"`
	var cmd, timeout string
	for _, v := range c.Vars() {
		switch v.Name {
		case "SIFT_MINIO_COMMAND":
			cmd = v.Value
		case "SIFT_MINIO_TIMEOUT":
			timeout = v.Value
		}
	}
	if timeout != "45m" || strings.Contains(cmd, "s3cr3t") || strings.Contains(cmd, "AKIA1") || !strings.Contains(cmd, "minio.example.com/logs/") {
		t.Errorf("the settings page shows %q and %q", cmd, timeout)
	}
	for in, want := range map[string]string{
		"https://key:secret@minio.example.com": "https://•••:•••@minio.example.com",
		"mc cp minio/logs/ /tmp":               "mc cp minio/logs/ /tmp",
		"user@host and a:b":                    "user@host and a:b",
	} {
		if got := MaskCredentials(in); got != want {
			t.Errorf("MaskCredentials(%q) = %q, want %q", in, got, want)
		}
	}
}
