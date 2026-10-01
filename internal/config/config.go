package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Config is the effective configuration after defaults and validation.
type Config struct {
	Port         int
	Bind         string
	DataDir      string
	SessionTTL   time.Duration
	CookieSecure bool
	MaxUploadMB  int
	ParseWorkers int
	LogLevel     slog.Level

	// AdminPassword is either the plaintext password or a value prefixed
	// with "bcrypt:" followed by a bcrypt hash. It is never logged.
	AdminPassword string

	// ViewerAccess says who may read (task 1.2): "admin" keeps every page
	// behind the admin login; "open" lets anyone who reaches the service
	// read; "password" lets viewers sign in with ViewerPassword. Writes
	// always need the admin. ViewerPassword takes the same forms as
	// AdminPassword and is never logged.
	ViewerAccess   string
	ViewerPassword string

	// AppPackagePrefix (Android) and IOSAppPrefix (iOS) identify the app's
	// own stack frames; the first frame under the prefix becomes an
	// entry's top_app_frame. IOSAppPrefix is empty until the iOS format
	// reference settles its default.
	AppPackagePrefix string
	IOSAppPrefix     string

	// AppName is the name a report's header puts before its app version
	// ("Signal 5.24.7.40 (9309)"), on both platforms (task 10.7). The
	// owner's app is a fork with its own name, which may change again.
	AppName string
	// MinioCommand fetches debug logs from the team's MinIO for the admin's
	// import (task 11.14), the one exception to Sift's no-outbound-calls
	// rule; empty turns the import off. Sift runs it with the date range
	// and an empty folder in SIFT_IMPORT_* variables, then reads what it
	// left there as uploads. MinioTimeout bounds one run.
	MinioCommand string
	MinioTimeout time.Duration
}

// Defaults are the values used when a variable is unset or empty.
// They are exported so the settings page can show them.
var Defaults = Config{
	Port:             8080,
	Bind:             "0.0.0.0",
	DataDir:          "/data",
	SessionTTL:       720 * time.Hour,
	CookieSecure:     false,
	MaxUploadMB:      64,
	ParseWorkers:     2,
	LogLevel:         slog.LevelInfo,
	AppPackagePrefix: "org.thoughtcrime.securesms",
	ViewerAccess:     "admin",
	AppName:          "Signal",
	MinioTimeout:     10 * time.Minute,
}

// Load reads configuration through getenv, which lets tests supply their
// own environment. Every error is a complete sentence naming the variable.
func Load(getenv func(string) string) (Config, error) {
	c := Defaults
	var err error

	if c.Port, err = intVar(getenv, "SIFT_PORT", c.Port, 1, 65535); err != nil {
		return Config{}, err
	}
	if v := getenv("SIFT_BIND"); v != "" {
		if net.ParseIP(v) == nil {
			return Config{}, fmt.Errorf("SIFT_BIND must be an IP address to listen on, got %q", v)
		}
		c.Bind = v
	}
	if v := getenv("SIFT_DATA_DIR"); v != "" {
		c.DataDir = v
	}
	if v := getenv("SIFT_SESSION_TTL"); v != "" {
		d, perr := time.ParseDuration(v)
		if perr != nil || d <= 0 {
			return Config{}, fmt.Errorf("SIFT_SESSION_TTL must be a positive duration such as 720h or 30m, got %q", v)
		}
		c.SessionTTL = d
	}
	if c.CookieSecure, err = boolVar(getenv, "SIFT_COOKIE_SECURE", c.CookieSecure); err != nil {
		return Config{}, err
	}
	if c.MaxUploadMB, err = intVar(getenv, "SIFT_MAX_UPLOAD_MB", c.MaxUploadMB, 1, 4096); err != nil {
		return Config{}, err
	}
	if c.ParseWorkers, err = intVar(getenv, "SIFT_PARSE_WORKERS", c.ParseWorkers, 1, 64); err != nil {
		return Config{}, err
	}
	if v := getenv("SIFT_LOG_LEVEL"); v != "" {
		lvl, ok := levels[strings.ToLower(v)]
		if !ok {
			return Config{}, fmt.Errorf("SIFT_LOG_LEVEL must be one of debug, info, warn, error, got %q", v)
		}
		c.LogLevel = lvl
	}
	if v := strings.TrimSpace(getenv("SIFT_APP_NAME")); v != "" {
		c.AppName = v
	}
	if v := getenv("SIFT_APP_PACKAGE_PREFIX"); v != "" {
		c.AppPackagePrefix = v
	}
	c.IOSAppPrefix = getenv("SIFT_IOS_APP_PREFIX")
	c.MinioCommand = strings.TrimSpace(getenv("SIFT_MINIO_COMMAND"))
	if v := getenv("SIFT_MINIO_TIMEOUT"); v != "" {
		d, perr := time.ParseDuration(v)
		if perr != nil || d <= 0 {
			return Config{}, fmt.Errorf("SIFT_MINIO_TIMEOUT must be a positive duration such as 10m or 1h, got %q", v)
		}
		c.MinioTimeout = d
	}

	c.AdminPassword = getenv("SIFT_ADMIN_PASSWORD")
	if c.AdminPassword == "" {
		return Config{}, fmt.Errorf("SIFT_ADMIN_PASSWORD is not set; Sift refuses to start without an admin password")
	}
	if rest, ok := strings.CutPrefix(c.AdminPassword, "bcrypt:"); ok && !strings.HasPrefix(rest, "$2") {
		return Config{}, fmt.Errorf("SIFT_ADMIN_PASSWORD starts with bcrypt: but what follows is not a bcrypt hash (expected $2a$… or $2b$…). In .env, put the whole value in single quotes: unquoted, the $ signs in a hash are expanded away")
	}

	if v := getenv("SIFT_VIEWER_ACCESS"); v != "" {
		c.ViewerAccess = strings.ToLower(v)
	}
	switch c.ViewerAccess {
	case "admin", "open", "password":
	default:
		return Config{}, fmt.Errorf("SIFT_VIEWER_ACCESS must be admin, open or password, got %q", getenv("SIFT_VIEWER_ACCESS"))
	}
	c.ViewerPassword = getenv("SIFT_VIEWER_PASSWORD")
	switch {
	case c.ViewerAccess == "password" && c.ViewerPassword == "":
		return Config{}, fmt.Errorf("SIFT_VIEWER_ACCESS is password but SIFT_VIEWER_PASSWORD is not set")
	case c.ViewerAccess != "password" && c.ViewerPassword != "":
		return Config{}, fmt.Errorf("SIFT_VIEWER_PASSWORD is set but SIFT_VIEWER_ACCESS is %s; set it to password to use it", c.ViewerAccess)
	}
	if rest, ok := strings.CutPrefix(c.ViewerPassword, "bcrypt:"); ok && !strings.HasPrefix(rest, "$2") {
		return Config{}, fmt.Errorf("SIFT_VIEWER_PASSWORD starts with bcrypt: but what follows is not a bcrypt hash (expected $2a$… or $2b$…). In .env, put the whole value in single quotes: unquoted, the $ signs in a hash are expanded away")
	}
	if c.ViewerPassword != "" && samePassword(c.ViewerPassword, c.AdminPassword) {
		return Config{}, fmt.Errorf("SIFT_VIEWER_PASSWORD must differ from SIFT_ADMIN_PASSWORD, or every viewer is the admin")
	}

	return c, nil
}

// samePassword reports whether the viewer's configured password would sign
// in as the admin: the same text, a plain password that the other side's
// bcrypt hash accepts, or two bcrypt hashes that are the same string. Two
// different hashes can't be compared, so they count as different.
func samePassword(viewer, admin string) bool {
	if viewer == admin {
		return true
	}
	vHash, vBcrypt := strings.CutPrefix(viewer, "bcrypt:")
	aHash, aBcrypt := strings.CutPrefix(admin, "bcrypt:")
	switch {
	case vBcrypt && !aBcrypt:
		return bcrypt.CompareHashAndPassword([]byte(vHash), []byte(admin)) == nil
	case aBcrypt && !vBcrypt:
		return bcrypt.CompareHashAndPassword([]byte(aHash), []byte(viewer)) == nil
	}
	return false
}

// FromEnv loads configuration from the process environment.
func FromEnv() (Config, error) { return Load(os.Getenv) }

// Addr is the listen address, host:port.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Bind, strconv.Itoa(c.Port))
}

// Var is one effective environment variable: the name Sift actually reads
// and the value it ended up with. Unset marks a variable with no value at
// all, which the settings page dims.
type Var struct {
	Name  string
	Value string
	Unset bool
}

// Vars lists the effective configuration in the order of the Environment
// table in README.md (listen address first, then storage, access, limits,
// the app's name and the two app-frame prefixes; TestVarsFollowTheREADMETable pins it),
// with the passwords redacted. It is
// the single source of the names shown by String and by GET /settings
// (§15), so the page can never drift from what Load actually reads.
func (c Config) Vars() []Var {
	redact := func(pw string) string {
		switch {
		case pw == "":
			return ""
		case strings.HasPrefix(pw, "bcrypt:"):
			return "•••• (bcrypt)"
		}
		return "•••• (plain)"
	}
	vars := []Var{
		{Name: "SIFT_PORT", Value: strconv.Itoa(c.Port)},
		{Name: "SIFT_BIND", Value: c.Bind},
		{Name: "SIFT_DATA_DIR", Value: c.DataDir},
		{Name: "SIFT_ADMIN_PASSWORD", Value: redact(c.AdminPassword)},
		{Name: "SIFT_VIEWER_ACCESS", Value: c.ViewerAccess},
		{Name: "SIFT_VIEWER_PASSWORD", Value: redact(c.ViewerPassword)},
		{Name: "SIFT_SESSION_TTL", Value: duration(c.SessionTTL)},
		{Name: "SIFT_COOKIE_SECURE", Value: strconv.FormatBool(c.CookieSecure)},
		{Name: "SIFT_MAX_UPLOAD_MB", Value: strconv.Itoa(c.MaxUploadMB)},
		{Name: "SIFT_PARSE_WORKERS", Value: strconv.Itoa(c.ParseWorkers)},
		{Name: "SIFT_LOG_LEVEL", Value: levelName(c.LogLevel)},
		{Name: "SIFT_APP_NAME", Value: c.AppName},
		{Name: "SIFT_APP_PACKAGE_PREFIX", Value: c.AppPackagePrefix},
		{Name: "SIFT_IOS_APP_PREFIX", Value: c.IOSAppPrefix},
		{Name: "SIFT_MINIO_COMMAND", Value: MaskCredentials(c.MinioCommand)},
		{Name: "SIFT_MINIO_TIMEOUT", Value: duration(c.MinioTimeout)},
	}
	for i := range vars {
		if vars[i].Value == "" {
			vars[i].Value, vars[i].Unset = "(unset)", true
		}
	}
	return vars
}

// String renders the effective configuration for logs and the settings
// page. The password is always redacted; the form (plain or bcrypt) is kept
// because it is useful and not secret.
func (c Config) String() string {
	var b strings.Builder
	for i, v := range c.Vars() {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%s=%s", v.Name, v.Value)
	}
	return b.String()
}

// duration prints a whole number of hours or minutes the way the variable
// was written, so the default reads 720h rather than 720h0m0s.
func duration(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	default:
		return d.String()
	}
}

var levels = map[string]slog.Level{
	"debug": slog.LevelDebug,
	"info":  slog.LevelInfo,
	"warn":  slog.LevelWarn,
	"error": slog.LevelError,
}

func levelName(l slog.Level) string {
	for name, lvl := range levels {
		if lvl == l {
			return name
		}
	}
	return l.String()
}

func intVar(getenv func(string) string, name string, def, min, max int) (int, error) {
	v := getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("%s must be a whole number between %d and %d, got %q", name, min, max, v)
	}
	return n, nil
}

func boolVar(getenv func(string) string, name string, def bool) (bool, error) {
	v := getenv(name)
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return false, fmt.Errorf("%s must be true or false, got %q", name, v)
	}
	return b, nil
}

// credentialsRe is the user:password@ of a URL, as in an mc host given
// inline: https://KEY:SECRET@minio.example.com. A secret key may hold a
// slash, so the password runs to the @.
var credentialsRe = regexp.MustCompile(`://[^/\s:@'"]+:[^\s@'"]+@`)

// MaskCredentials hides a URL's user:password@ in a command shown on a
// page (task 11.14); the rest of the command stays readable.
func MaskCredentials(cmd string) string {
	return credentialsRe.ReplaceAllString(cmd, "://•••:•••@")
}
