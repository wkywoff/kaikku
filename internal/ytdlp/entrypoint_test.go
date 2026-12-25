package ytdlp

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeContainer struct {
	dir string
	env []string
}

func newFakeContainer(t *testing.T) *fakeContainer {
	t.Helper()
	for _, tool := range []string{"sh", "flock", "timeout", "nice"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	c := &fakeContainer{dir: t.TempDir()}
	c.env = append(os.Environ(), "PATH="+filepath.Join(c.dir, "bin")+":"+os.Getenv("PATH"), "FAKE="+c.dir)
	for name, script := range map[string]string{
		"bin/kaikku-api":  `echo api >> "$FAKE/log"`,
		"bin/python3":     `echo "new venv" >> "$FAKE/log"`,
		"bin/restart":     `echo restart >> "$FAKE/log"`,
		"venv/bin/python": `test -e "$FAKE/installed"`,
		"venv/bin/pip": `case "$*" in
			*" list "*) echo "yt-dlp==$(cat "$FAKE/installed")" ;;
			*" install "*) echo "pip install" >> "$FAKE/log"; cp "$FAKE/latest" "$FAKE/installed" 2>/dev/null ;;
		esac`,
		"bin/sleep": `for _ in $(seq 50); do grep -q api "$FAKE/log" && break; /bin/sleep 0.1; done
			echo "sleep $1" >> "$FAKE/log"
			test "$1" = 60`,
	} {
		c.write(t, name, "#!/bin/sh\n"+script+"\n")
	}
	c.write(t, "log", "")
	c.install(t, "update-yt-dlp", map[string]string{
		"/opt/yt-dlp":             filepath.Join(c.dir, "venv"),
		"/tmp/update-yt-dlp.lock": filepath.Join(c.dir, "lock"),
		"/usr/bin/python3":        "python3",
		"kill -TERM 1":            "restart",
	})
	c.install(t, "entrypoint.sh", nil)
	return c
}

func (c *fakeContainer) write(t *testing.T, name, content string) {
	t.Helper()
	path := filepath.Join(c.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (c *fakeContainer) install(t *testing.T, name string, replace map[string]string) {
	t.Helper()
	b, err := os.ReadFile("../../docker/" + name)
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	for real, fake := range replace {
		if !strings.Contains(script, real) {
			t.Fatalf("docker/%s no longer has %q, which must not run in a test", name, real)
		}
		script = strings.ReplaceAll(script, real, fake)
	}
	c.write(t, "bin/"+name, script)
}

func (c *fakeContainer) startAPI(t *testing.T, env ...string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", filepath.Join(c.dir, "bin/entrypoint.sh"), "api")
	cmd.Env = append(c.env, env...)
	cmd.WaitDelay = 20 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("entrypoint: %v\n%s", err, out.String())
	}
	log, err := os.ReadFile(filepath.Join(c.dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(log)), "\n")
}

func TestEntrypoint_APIStartsBeforeTheUpdateCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		installed, latest string
		env               []string
		want              []string
	}{
		"yt-dlp is up to date":    {"2", "2", nil, []string{"api", "sleep 60", "pip install", "sleep 86400"}},
		"a new yt-dlp is out":     {"1", "2", nil, []string{"api", "sleep 60", "pip install", "restart", "sleep 86400"}},
		"PyPI is down":            {"1", "", nil, []string{"api", "sleep 60", "pip install", "sleep 86400"}},
		"one check is enough":     {"2", "2", []string{"YTDLP_UPDATE_HOURS=0"}, []string{"api", "sleep 60", "pip install"}},
		"no yt-dlp":               {"", "2", nil, []string{"new venv", "pip install", "api", "sleep 60", "pip install", "sleep 86400"}},
		"no yt-dlp, PyPI is down": {"", "", nil, []string{"new venv", "pip install", "api", "sleep 60", "new venv", "pip install", "sleep 86400"}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newFakeContainer(t)
			for name, version := range map[string]string{"installed": tc.installed, "latest": tc.latest} {
				if version != "" {
					c.write(t, name, version)
				}
			}
			if got := c.startAPI(t, tc.env...); !slices.Equal(got, tc.want) {
				t.Errorf("the container did %q, want %q", got, tc.want)
			}
		})
	}
}
