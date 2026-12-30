package plugins

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/sandbox"
)

func TestMain(m *testing.M) {
	sandbox.Main() // the test binary applies the sandbox, as omini does
	os.Exit(m.Run())
}

// A plugin that tries to read what is not its own: Omini's secret key and
// database, another plugin's state, another integration's state.
const nosy = `req=$(cat)
state=$(printf %%s "$req" | sed -n 's/.*"state_dir":"\([^"]*\)".*/\1/p')
leaked=""
for f in "%[1]s/secret.key" "%[1]s/omini.db" "%[1]s/plugins/other/state/1/token" "%[1]s/plugins/fake/state/2/token"; do
  if cat "$f" >/dev/null 2>&1; then leaked="$leaked $f"; fi
done
if echo evil > "%[1]s/planted" 2>/dev/null; then leaked="$leaked planted"; fi
if [ -n "$leaked" ]; then echo "{\"error\":\"leaked:$leaked\"}"; exit 0; fi
echo kept > "$state/s" && echo tmp > "$TMPDIR/t" || { echo '{"error":"cannot write its own files"}'; exit 0; }
echo "{\"devices\":[{\"key\":\"fw\",\"name\":\"$(cat "$state/s")-$(cat "$TMPDIR/t")\"}]}"
`

func TestPluginsRunInTheSandbox(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	box := sandbox.New(sandbox.ModeAuto, exe)
	if !box.Enabled() {
		t.Skip("no Landlock here:", box.Why)
	}
	data := t.TempDir()
	for _, f := range []string{"secret.key", "omini.db", "plugins/other/state/1/token", "plugins/fake/state/2/token"} {
		path := filepath.Join(data, f)
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		_ = os.WriteFile(path, []byte("secret"), 0o600)
	}
	dev := t.TempDir()
	_ = os.WriteFile(filepath.Join(dev, "plugin.yaml"), []byte(manifest), 0o644)
	_ = os.WriteFile(filepath.Join(dev, "main.sh"), []byte(fmt.Sprintf(nosy, data)), 0o644)
	collect := func(box *sandbox.Sandbox) (string, error) {
		m := &Manager{Dir: filepath.Join(data, "plugins"), DevDirs: []string{dev}, Interpreter: "/bin/sh", Sandbox: box}
		list, errs := m.Load()
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		devices, err := m.Integration(list[0]).Collect(integration.WithInstance(context.Background(), 1), integration.Config{"host": "x"})
		if err != nil {
			return "", err
		}
		return devices[0].Name, nil
	}

	// Without the sandbox the plugin reads everything (what the test checks).
	if _, err := collect(nil); err == nil || !strings.Contains(err.Error(), "secret.key") {
		t.Fatalf("unsandboxed: %v", err)
	}
	_ = os.Remove(filepath.Join(data, "planted"))
	// In it, only its own files.
	if name, err := collect(box); err != nil || name != "kept-tmp" {
		t.Fatalf("sandboxed: %q %v", name, err)
	}
	if _, err := os.Stat(filepath.Join(data, "planted")); err == nil {
		t.Fatal("the plugin wrote into the data folder")
	}
}

func TestRequiredSandboxRefusesToRunWithoutIt(t *testing.T) {
	dev := t.TempDir()
	_ = os.WriteFile(filepath.Join(dev, "plugin.yaml"), []byte(manifest), 0o644)
	_ = os.WriteFile(filepath.Join(dev, "main.sh"), []byte(script), 0o644)
	none := sandbox.New(sandbox.ModeRequired, "/nonexistent")
	if none.Enabled() {
		none = &sandbox.Sandbox{Mode: sandbox.ModeRequired, Why: "no Landlock"} // as on a kernel without it
	}
	m := &Manager{Dir: t.TempDir(), DevDirs: []string{dev}, Interpreter: "/bin/sh", Sandbox: none}
	list, _ := m.Load()
	if _, err := m.Integration(list[0]).Collect(context.Background(), integration.Config{"host": "x"}); err == nil ||
		!strings.Contains(err.Error(), "OMINI_PLUGIN_SANDBOX=required") {
		t.Fatalf("collect: %v", err)
	}
}

func TestTheSandboxNeverAllowsTheDataFolder(t *testing.T) {
	m := &Manager{Dir: "/srv/omini/data/plugins"}
	got := m.safe([]string{"/", "/srv", "/srv/omini", "/srv/omini/data", "relative/bin", "/usr", "/srv/omini/data/plugins/x/src", "/tmp", "/home"})
	if strings.Join(got, " ") != "/usr /srv/omini/data/plugins/x/src" {
		t.Fatalf("safe: %v", got)
	}
}

func TestPlainRequirements(t *testing.T) {
	for reqs, want := range map[string]bool{
		"":                                   true,
		"httpx>=0.27,<1\ncryptography>=42\n": true,
		"# comment\n\nbeautifulsoup4 >= 4.12, <5":                   true,
		"requests[socks]==2.32.3 ; python_version >= '3.10'  # why": true,
		"pkg~=1.4":                    true,
		"-r ../../secret.key":         false,
		"--index-url https://evil/":   false,
		"httpx\n-e .":                 false,
		"pkg @ https://x/pkg.whl":     false,
		"git+https://github.com/a/b":  false,
		"./local/pkg":                 false,
		"/data/omini.db":              false,
		"pkg ; os_name == '/etc/x'":   false,
		"pkg==1.0 --hash=sha256:abcd": false,
	} {
		if got := plainRequirements([]byte(reqs)); got != want {
			t.Errorf("plainRequirements(%q) = %v", reqs, got)
		}
	}
}

// With the sandbox, plain requirements are installed outside it without
// building anything; a package to build, or any other requirement, inside.
func TestDependenciesThatRunCodeAreInstalledInTheSandbox(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	box := sandbox.New(sandbox.ModeAuto, exe)
	if !box.Enabled() {
		t.Skip("no Landlock here:", box.Why)
	}
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "uv.log")
	// A fake uv: logs each call outside the sandbox; in it (UV_CACHE_DIR is
	// the plugin's own) it can only write in the environment, and does.
	uv := filepath.Join(bin, "uv")
	_ = os.WriteFile(uv, []byte(`#!/bin/sh
case "$1" in
  venv) mkdir -p "$5/bin" && touch "$5/bin/python"; echo "$*" >> `+log+`; exit 0 ;;
  build) mkdir -p "$6" && touch "$6/omini_sdk-0.1.0-py3-none-any.whl"; echo "$*" >> `+log+`; exit 0 ;;
esac
for a in "$@"; do case "$prev" in --python) venv=$(dirname "$(dirname "$a")") ;; esac; prev=$a; done
if echo "$*" | grep -q -- --no-build; then
  echo "$*" >> `+log+`
  if grep -q needs-build "$(echo "$*" | sed 's/.*-r //')" 2>/dev/null; then
    echo "error: Building source distributions is disabled, but attempted to build pkg"; exit 2
  fi
  exit 0
fi
# Not --no-build: must be the sandboxed install.
if echo x >> `+log+` 2>/dev/null; then echo "error: wrote outside the sandbox"; exit 3; fi
echo "$* cache=$UV_CACHE_DIR" > "$venv/sandboxed"
`), 0o755)
	data := t.TempDir()
	build := func(reqs string) (calls, sandboxed string) {
		t.Helper()
		_ = os.Remove(log)
		root := t.TempDir()
		_ = os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte(manifest), 0o644)
		_ = os.WriteFile(filepath.Join(root, "main.sh"), []byte(script), 0o644)
		_ = os.WriteFile(filepath.Join(root, "requirements.txt"), []byte(reqs), 0o644)
		m := &Manager{Dir: filepath.Join(data, "plugins"), UV: uv, Sandbox: box, SDK: fstest.MapFS{
			"python/pyproject.toml": {Data: []byte("[project]\nname='omini-sdk'\n")},
		}}
		m.init()
		p, err := m.open(root, filepath.Join(m.Dir, "fake"))
		if err != nil {
			t.Fatal(err)
		}
		if err := m.ensureEnv(context.Background(), p); err != nil {
			t.Fatalf("%q: %v", reqs, err)
		}
		b, _ := os.ReadFile(log)
		s, _ := os.ReadFile(filepath.Join(p.venv(), "sandboxed"))
		return string(b), string(s)
	}

	calls, inside := build("httpx>=0.27,<1\n")
	if !strings.Contains(calls, "pip install --no-build") || !strings.Contains(calls, "omini_sdk-0.1.0-py3-none-any.whl") || inside != "" {
		t.Fatalf("plain requirements: %q / %q", calls, inside)
	}
	for _, reqs := range []string{"needs-build==1.0\n", "git+https://github.com/a/b\n"} {
		calls, inside = build(reqs)
		if !strings.Contains(inside, "pip install") || !strings.Contains(inside, "cache="+filepath.Join(data, "plugins", "fake", ".cache", "uv")) {
			t.Fatalf("%q: not installed in the sandbox: %q / %q", reqs, calls, inside)
		}
	}
}
