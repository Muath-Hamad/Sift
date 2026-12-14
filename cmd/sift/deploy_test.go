package main

import (
	"github.com/Muath-Hamad/sift/internal/config"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// composeService returns the lines of docker-compose.yml's sift service,
// trimmed, without comments. compose itself cannot run under `make test`
// and the repo takes no YAML dependency, so the checks are on lines.
func composeService(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("../../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	for _, raw := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		line := raw
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		switch {
		case indent == 2 && strings.TrimSpace(line) == "sift:":
			in = true
			continue
		case indent <= 2:
			in = false
		}
		if in {
			out = append(out, strings.TrimSpace(line))
		}
	}
	if len(out) == 0 {
		t.Fatal("docker-compose.yml has no sift service")
	}
	return out
}

// TestComposeListensOn8080WhateverEnvSays pins 8.5 (SIF-81): SIFT_PORT in
// .env picks the host port only. The container side of the mapping is
// 8080, and an `environment` entry (which wins over env_file) keeps Sift
// listening on 8080 inside, so the mapping and the listener always agree.
func TestComposeListensOn8080WhateverEnvSays(t *testing.T) {
	lines := composeService(t)
	var ports, envFile bool
	envOverride := false
	for i, l := range lines {
		switch {
		case strings.HasPrefix(l, "ports:"):
			ports = true
			if !strings.Contains(l, `"${SIFT_PORT:-8080}:8080"`) {
				t.Errorf("ports = %q, want the host port from SIFT_PORT mapped to 8080 in the container", l)
			}
		case strings.HasPrefix(l, "env_file:"):
			envFile = true
		case l == "environment:":
			for _, e := range lines[i+1:] {
				if e == `SIFT_PORT: "8080"` || e == `- SIFT_PORT=8080` {
					envOverride = true
				}
				if strings.HasSuffix(e, ":") && !strings.Contains(e, " ") {
					break // the next key of the service
				}
			}
		}
	}
	if !ports {
		t.Error("the sift service publishes no port")
	}
	if !envFile {
		t.Error("the sift service no longer reads .env")
	}
	if !envOverride {
		t.Error(`the sift service must set SIFT_PORT: "8080" under environment, so a SIFT_PORT in .env cannot move the listener`)
	}
}

// TestEnvExampleListsEverySetting (task 10.7): every variable Sift reads
// has a line in .env.example, so an operator who copies it sees them all,
// the app's name included.
func TestEnvExampleListsEverySetting(t *testing.T) {
	b, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range config.Defaults.Vars() {
		if !strings.Contains(string(b), v.Name+"=") {
			t.Errorf(".env.example has no line for %s", v.Name)
		}
	}
}

// TestEnvExampleQuotesBcryptHashes pins 8.6 (SIF-82): an unquoted
// bcrypt:$2a$… value is mangled by compose's $-interpolation and by
// `make run`'s `. ./.env`, so every bcrypt example value in .env.example
// is in single quotes (comments may mention the prefix freely).
func TestEnvExampleQuotesBcryptHashes(t *testing.T) {
	b, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	examples := 0
	for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "#"))
		name, value, ok := strings.Cut(line, "=")
		if !ok || !strings.HasPrefix(name, "SIFT_") || strings.ContainsAny(name, " \t") {
			continue
		}
		if !strings.Contains(value, "bcrypt:$") {
			continue
		}
		examples++
		if !strings.HasPrefix(value, "'bcrypt:$") {
			t.Errorf("%s: a bcrypt hash must be single-quoted, got %q", name, value)
		}
	}
	if examples == 0 {
		t.Error(".env.example should show the quoted bcrypt form")
	}
}

// TestBuildsStampTheCommit pins 8.9 (n25): both the Makefile and the
// Dockerfile hand the commit and its time to internal/web through
// -ldflags, because the image's build context has no .git; and `make
// size` prints decimal megabytes, never MiB labelled "MB".
func TestBuildsStampTheCommit(t *testing.T) {
	for _, f := range []string{"../../Makefile", "../../Dockerfile"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"github.com/Muath-Hamad/sift/internal/web", ".buildCommit=", ".buildCommitTime="} {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s does not stamp %s…", f, want)
			}
		}
	}
	mk, _ := os.ReadFile("../../Makefile")
	if strings.Contains(string(mk), "1048576") || !strings.Contains(string(mk), "1 MB = 1000000 bytes") {
		t.Error("make size should print decimal MB (1 MB = 1000000 bytes) and say so")
	}
	if !strings.Contains(string(mk), "--build-arg COMMIT=$(COMMIT) --build-arg COMMIT_TIME=$(COMMIT_TIME)") {
		t.Error("make image should pass the commit and its time to the Dockerfile")
	}
}

// TestReadmeOperatingRecipesWorkOnAFreshMachine pins 9.5 (SIF-108): the
// TestLintNeedsStaticcheck (task 10.6): `make lint` used to print
// "staticcheck not installed; skipped" and pass. It now stops first, with
// the install command, when staticcheck cannot be found; its
// configuration turns off only ST1005, with the reason.
func TestLintNeedsStaticcheck(t *testing.T) {
	mk, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	// the lint target's commands: the tab-indented lines under "lint:"
	var recipe []string
	in := false
	for _, l := range strings.Split(string(mk), "\n") {
		switch {
		case l == "lint:":
			in = true
		case in && strings.HasPrefix(l, "\t"):
			recipe = append(recipe, l)
		case in:
			in = false
		}
	}
	r := strings.Join(recipe, "\n")
	if len(recipe) == 0 || strings.Contains(strings.ToLower(r), "skip") || !strings.Contains(r, "exit 1") || !strings.Contains(r, `-tags e2e ./e2e/...`) {
		t.Errorf("the lint recipe should stop without staticcheck and check the e2e code too:\n%s", r)
	}
	conf, err := os.ReadFile("../../staticcheck.conf")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(conf), `checks = ["inherit", "-ST1005"]`) || !strings.Contains(string(conf), "sentences") {
		t.Errorf("staticcheck.conf should turn off ST1005 alone, with the reason:\n%s", conf)
	}

	makeBin, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make is not on PATH")
	}
	cmd := exec.Command(makeBin, "-s", "lint", "STATICCHECK="+filepath.Join(t.TempDir(), "no-staticcheck"))
	cmd.Dir = "../.."
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("make lint passed without staticcheck:\n%s", out)
	}
	if !strings.Contains(string(out), "make lint needs staticcheck, which is not installed. Install it with: go install honnef.co/go/tools/cmd/staticcheck@latest") {
		t.Errorf("make lint without staticcheck said:\n%s", out)
	}
}

// restore recipe lets compose create the volume before the one-shot copy
// (so a machine that never ran the stack ends with a volume compose owns
// and a container `start` can start), delete-everything names the volume
// a hand-made restore leaves behind, the Git Bash note is there, the
// TLS-proxy build stamps the version and the commit like `make build`,
// and the backup and dist directories stay out of git and the image.
func TestReadmeOperatingRecipesWorkOnAFreshMachine(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	r := string(readme)
	restore := strings.Index(r, "- **Restore**")
	del := strings.Index(r, "- **Delete**")
	if restore < 0 || del < restore {
		t.Fatal("the README's Restore and Delete bullets are missing or out of order")
	}
	if create, stop := strings.Index(r[restore:del], "docker compose create"), strings.Index(r[restore:del], "docker compose stop"); create < 0 || stop < create {
		t.Error("the restore recipe should run `docker compose create` before `docker compose stop`, so the volume is compose's on a fresh machine")
	}
	for _, want := range []string{"MSYS_NO_PATHCONV=1", "docker volume rm <project>_sift-data", `-X main.version=$(git describe --tags --always --dirty)`, ".buildCommit=$(git rev-parse HEAD)", ".buildCommitTime=$(git log -1 --format=%cI)",
		"- **Reclaim space**", "docker compose stop && docker compose run --rm sift -reclaim && docker compose start", "512 MB"} {
		if !strings.Contains(r, want) {
			t.Errorf("README lacks %q", want)
		}
	}
	for f, wants := range map[string][]string{"../../.gitignore": {"/dist/", "/sift-backup/"}, "../../.dockerignore": {"dist", "sift-backup"}} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range wants {
			found := false
			for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
				if strings.TrimSpace(line) == w {
					found = true
				}
			}
			if !found {
				t.Errorf("%s does not list %s", f, w)
			}
		}
	}
}

// TestDockerfileExposesTheComposePort keeps the image and compose on one
// container port.
func TestDockerfileExposesTheComposePort(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\nEXPOSE 8080") {
		t.Error("the Dockerfile should EXPOSE 8080, the port compose maps to")
	}
}

// TestTheImageCarriesMC pins 13.6 (SIF-150): Import from MinIO's usual
// command runs mc, and Sift's image is where it runs, so the build stage
// builds mc at a pinned version (MinIO archived it; there is no @latest
// to trust) and the final stage puts it on PATH. The README's TLS-proxy
// recipe, which replaces the build stage, carries it too.
func TestTheImageCarriesMC(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	d := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !regexp.MustCompile(`\nARG MC_VERSION=v\d+\.\d+\.\d+-\d{14}-[0-9a-f]{12}\n`).MatchString(d) {
		t.Error("the Dockerfile should pin mc with ARG MC_VERSION=<pseudo-version>, the checksum database's fixed name for a commit")
	}
	// Built in its own module, so its go.sum vouches for its dependencies and
	// only mc itself is looked up in sum.golang.org; `go install mc@v` looks
	// up every one, and one dropped lookup failed a build (SIF-150).
	if !strings.Contains(d, "go mod download github.com/minio/mc@${MC_VERSION}") ||
		!strings.Contains(d, `cd "$(go env GOMODCACHE)/github.com/minio/mc@${MC_VERSION}"`) ||
		!strings.Contains(d, `go build -trimpath -ldflags="-s -w" -o /out/mc .`) {
		t.Error("the build stage should download mc at ${MC_VERSION} and build it inside its own module, where its go.sum is used")
	}
	if regexp.MustCompile(`(?m)^(RUN|\s*&&).*go install`).MatchString(d) {
		t.Error("the build stage should not `go install` mc: that checks every dependency against sum.golang.org, one request each")
	}
	last := strings.LastIndex(d, "\nFROM ")
	if last < 0 || !strings.Contains(d[last:], "\nCOPY --from=build /out/mc /usr/bin/mc\n") {
		t.Error("the final stage should copy mc to /usr/bin/mc")
	}
	if mc, src := strings.Index(d, "minio/mc@"), strings.Index(d, "\nCOPY . ."); mc < 0 || src < mc {
		t.Error("mc should be built before Sift's source is copied, so a change to Sift does not rebuild it")
	}
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "COPY mc /usr/bin/mc") {
		t.Error("the README's TLS-proxy image should copy mc to /usr/bin/mc")
	}
	if ver := regexp.MustCompile(`MC_VERSION=(\S+)`).FindStringSubmatch(d); ver == nil || strings.Count(string(readme), "github.com/minio/mc@"+ver[1]) < 2 {
		t.Errorf("the README's two mc builds should use the version the Dockerfile pins")
	}
}
