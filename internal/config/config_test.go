package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoad(t *testing.T) {
	const pw = "hunter2"

	tests := []struct {
		name    string
		env     map[string]string
		want    func(t *testing.T, c Config)
		wantErr string // substring of the error sentence
	}{
		{
			name: "defaults",
			env:  map[string]string{"SIFT_ADMIN_PASSWORD": pw},
			want: func(t *testing.T, c Config) {
				if c.Port != 8080 || c.Bind != "0.0.0.0" || c.DataDir != "/data" {
					t.Errorf("port/bind/datadir = %d/%s/%s", c.Port, c.Bind, c.DataDir)
				}
				if c.SessionTTL != 720*time.Hour || c.CookieSecure || c.MaxUploadMB != 64 || c.ParseWorkers != 2 {
					t.Errorf("ttl/secure/upload/workers = %s/%t/%d/%d", c.SessionTTL, c.CookieSecure, c.MaxUploadMB, c.ParseWorkers)
				}
				if c.LogLevel != slog.LevelInfo || c.AppPackagePrefix != "org.thoughtcrime.securesms" || c.IOSAppPrefix != "" {
					t.Errorf("level/prefix/ios = %s/%s/%q", c.LogLevel, c.AppPackagePrefix, c.IOSAppPrefix)
				}
				if c.ViewerAccess != "admin" || c.ViewerPassword != "" {
					t.Errorf("viewer access/password = %q/%q, want admin and none (task 1.2)", c.ViewerAccess, c.ViewerPassword)
				}
				if c.Addr() != "0.0.0.0:8080" {
					t.Errorf("Addr() = %s", c.Addr())
				}
			},
		},
		{
			name: "overrides",
			env: map[string]string{
				"SIFT_ADMIN_PASSWORD":     "bcrypt:$2a$10$abcdefghijklmnopqrstuv",
				"SIFT_PORT":               "9090",
				"SIFT_BIND":               "127.0.0.1",
				"SIFT_DATA_DIR":           "/tmp/sift",
				"SIFT_SESSION_TTL":        "30m",
				"SIFT_COOKIE_SECURE":      "true",
				"SIFT_MAX_UPLOAD_MB":      "128",
				"SIFT_PARSE_WORKERS":      "4",
				"SIFT_LOG_LEVEL":          "DEBUG",
				"SIFT_APP_PACKAGE_PREFIX": "com.example",
				"SIFT_IOS_APP_PREFIX":     "Example",
				"SIFT_VIEWER_ACCESS":      "Password",
				"SIFT_VIEWER_PASSWORD":    "look-only",
			},
			want: func(t *testing.T, c Config) {
				if c.Port != 9090 || c.Bind != "127.0.0.1" || c.DataDir != "/tmp/sift" {
					t.Errorf("port/bind/datadir = %d/%s/%s", c.Port, c.Bind, c.DataDir)
				}
				if c.SessionTTL != 30*time.Minute || !c.CookieSecure || c.MaxUploadMB != 128 || c.ParseWorkers != 4 {
					t.Errorf("ttl/secure/upload/workers = %s/%t/%d/%d", c.SessionTTL, c.CookieSecure, c.MaxUploadMB, c.ParseWorkers)
				}
				if c.LogLevel != slog.LevelDebug || c.AppPackagePrefix != "com.example" || c.IOSAppPrefix != "Example" {
					t.Errorf("level/prefix/ios = %s/%s/%q", c.LogLevel, c.AppPackagePrefix, c.IOSAppPrefix)
				}
				if c.ViewerAccess != "password" || c.ViewerPassword != "look-only" {
					t.Errorf("viewer access/password = %q/%q", c.ViewerAccess, c.ViewerPassword)
				}
				if c.Addr() != "127.0.0.1:9090" {
					t.Errorf("Addr() = %s", c.Addr())
				}
			},
		},
		{name: "invalid port text", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_PORT": "abc"}, wantErr: "SIFT_PORT must be a whole number between 1 and 65535"},
		{name: "invalid port range", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_PORT": "70000"}, wantErr: "SIFT_PORT must be"},
		{name: "invalid duration", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_SESSION_TTL": "3 days"}, wantErr: "SIFT_SESSION_TTL must be a positive duration"},
		{name: "negative duration", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_SESSION_TTL": "-1h"}, wantErr: "SIFT_SESSION_TTL must be a positive duration"},
		{name: "missing password", env: map[string]string{}, wantErr: "SIFT_ADMIN_PASSWORD is not set"},
		{name: "bad bcrypt prefix", env: map[string]string{"SIFT_ADMIN_PASSWORD": "bcrypt:nothash"}, wantErr: "not a bcrypt hash"},
		// an unquoted hash in .env loses its $2a$10$ to the shell; the
		// sentence says what to do (task 9.10, N22)
		{name: "hash mangled by the shell", env: map[string]string{"SIFT_ADMIN_PASSWORD": "bcrypt:a0N9qo8uLOickgx2ZMRZoMye"}, wantErr: "single quotes"},
		{name: "invalid bind", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_BIND": "localhost"}, wantErr: "SIFT_BIND must be an IP address"},
		{name: "invalid bool", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_COOKIE_SECURE": "yes"}, wantErr: "SIFT_COOKIE_SECURE must be true or false"},
		{name: "invalid workers", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_PARSE_WORKERS": "0"}, wantErr: "SIFT_PARSE_WORKERS must be a whole number between 1 and 64"},
		{name: "unknown viewer access", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_VIEWER_ACCESS": "anyone"}, wantErr: "SIFT_VIEWER_ACCESS must be admin, open or password"},
		{name: "password mode without a password", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_VIEWER_ACCESS": "password"}, wantErr: "SIFT_VIEWER_PASSWORD is not set"},
		{name: "viewer password in admin mode", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_VIEWER_PASSWORD": "x"}, wantErr: "SIFT_VIEWER_PASSWORD is set but SIFT_VIEWER_ACCESS is admin"},
		{name: "viewer password equals the admin's", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_VIEWER_ACCESS": "password", "SIFT_VIEWER_PASSWORD": pw}, wantErr: "must differ from SIFT_ADMIN_PASSWORD"},
		{name: "bad viewer bcrypt", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_VIEWER_ACCESS": "password", "SIFT_VIEWER_PASSWORD": "bcrypt:nope"}, wantErr: "SIFT_VIEWER_PASSWORD starts with bcrypt:"},
		{name: "invalid level", env: map[string]string{"SIFT_ADMIN_PASSWORD": pw, "SIFT_LOG_LEVEL": "verbose"}, wantErr: "SIFT_LOG_LEVEL must be one of"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(env(tc.env))
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected an error containing %q, got none (config %+v)", tc.wantErr, c)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %q does not contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			tc.want(t, c)
		})
	}
}

func TestStringRedactsPassword(t *testing.T) {
	for _, pw := range []string{"hunter2", "bcrypt:$2a$10$abcdefghijklmnopqrstuv"} {
		c, err := Load(env(map[string]string{"SIFT_ADMIN_PASSWORD": pw}))
		if err != nil {
			t.Fatal(err)
		}
		s := c.String()
		if strings.Contains(s, "hunter2") || strings.Contains(s, "$2a$") {
			t.Errorf("String() leaks the password: %s", s)
		}
		if !strings.Contains(s, "SIFT_ADMIN_PASSWORD=••••") {
			t.Errorf("String() should show a redacted password, got: %s", s)
		}
	}
}

func TestErrorsAreSentences(t *testing.T) {
	// Every validation error should name the variable and say what is expected.
	_, err := Load(env(map[string]string{"SIFT_ADMIN_PASSWORD": "x", "SIFT_MAX_UPLOAD_MB": "-5"}))
	if err == nil || !strings.HasPrefix(err.Error(), "SIFT_MAX_UPLOAD_MB must") {
		t.Errorf("want a sentence starting with the variable name, got %v", err)
	}
}

// TestFromEnvReadsTheProcessEnvironment (task 7.6): the production entry
// point is Load over os.Getenv.
func TestFromEnvReadsTheProcessEnvironment(t *testing.T) {
	t.Setenv("SIFT_ADMIN_PASSWORD", "from-env")
	t.Setenv("SIFT_PORT", "9191")
	c, err := FromEnv()
	if err != nil || c.Port != 9191 || c.AdminPassword != "from-env" {
		t.Errorf("FromEnv = %+v, %v", c, err)
	}
	t.Setenv("SIFT_PORT", "nope")
	if _, err := FromEnv(); err == nil {
		t.Error("FromEnv accepted a bad port")
	}
}

// TestDurationRendersTheShortestUnit: the settings page shows "720h", not
// "720h0m0s", and a duration that is not whole minutes keeps Go's form.
func TestDurationRendersTheShortestUnit(t *testing.T) {
	for d, want := range map[time.Duration]string{720 * time.Hour: "720h", 30 * time.Minute: "30m", 90 * time.Minute: "90m", 90 * time.Second: "1m30s", 2 * time.Hour: "2h"} {
		if got := duration(d); got != want {
			t.Errorf("duration(%s) = %q, want %q", d, got, want)
		}
	}
}

// A viewer password that would sign in as the admin is refused in every
// combination that can be checked (acceptance finding n5).
func TestViewerPasswordThatVerifiesAsAdmin(t *testing.T) {
	hash := func(pw string) string {
		h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		return "bcrypt:" + string(h)
	}
	adminHash, otherHash := hash("hunter2"), hash("look-only")
	tests := []struct {
		name, admin, viewer string
		refused             bool
	}{
		{"plain equals plain", "hunter2", "hunter2", true},
		{"plain viewer, bcrypt admin of it", adminHash, "hunter2", true},
		{"bcrypt viewer of the plain admin", "hunter2", adminHash, true},
		{"the same bcrypt string", adminHash, adminHash, true},
		{"plain differs", "hunter2", "look-only", false},
		{"plain viewer, bcrypt admin of another", adminHash, "look-only", false},
		{"bcrypt viewer of another", "hunter2", otherHash, false},
		{"two different hashes", adminHash, otherHash, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(env(map[string]string{
				"SIFT_ADMIN_PASSWORD":  tc.admin,
				"SIFT_VIEWER_ACCESS":   "password",
				"SIFT_VIEWER_PASSWORD": tc.viewer,
			}))
			switch {
			case tc.refused && (err == nil || !strings.Contains(err.Error(), "SIFT_VIEWER_PASSWORD must differ from SIFT_ADMIN_PASSWORD")):
				t.Fatalf("want the must-differ sentence, got %v", err)
			case !tc.refused && err != nil:
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
