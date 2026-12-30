package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const envMarker = ".omini-env" // hash of what the environment was built from

func (p *Plugin) venv() string   { return filepath.Join(p.home, ".venv") }
func (p *Plugin) python() string { return filepath.Join(p.venv(), "bin", "python") }

func (m *Manager) buildEnv(ctx context.Context, p *Plugin) error {
	if m.Interpreter != "" {
		return nil
	}
	return m.ensureEnv(ctx, p)
}

// ensureEnv builds the plugin's virtual environment when it is missing or
// outdated (new requirements or a new SDK).
func (m *Manager) ensureEnv(ctx context.Context, p *Plugin) error {
	lock, _ := m.envMu.LoadOrStore(p.Manifest.ID, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()

	reqs, _ := os.ReadFile(filepath.Join(p.root, "requirements.txt"))
	want, err := m.envHash(reqs)
	if err != nil {
		return err
	}
	if have, err := os.ReadFile(filepath.Join(p.venv(), envMarker)); err == nil && string(have) == want {
		if _, err := os.Stat(p.python()); err == nil {
			return nil
		}
	}
	if _, err := exec.LookPath(m.UV); err != nil {
		return fmt.Errorf("plugins need uv to create their Python environment: install it (https://docs.astral.sh/uv/) or set OMINI_UV")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	_ = os.RemoveAll(p.venv())
	// The folders the sandbox lets it write must exist before it starts.
	for _, dir := range []string{p.home, p.tmp(), p.uvCache()} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
	}
	// In the plugin's folder: the only one its sandbox lets it read.
	sdkDir, err := os.MkdirTemp(p.home, ".sdk-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(sdkDir)
	if err := copyFS(m.SDK, "python", sdkDir); err != nil {
		return fmt.Errorf("unpack the SDK: %w", err)
	}

	// Creating the environment runs no code of the plugin: outside the
	// sandbox (uv may download Python into its shared folder).
	if out, err := m.uv(ctx, nil, "", "venv", "--quiet", "--python", ">=3.10", p.venv()); err != nil {
		return fmt.Errorf("create the Python environment: %w: %s", err, out)
	}
	if err := m.installDeps(ctx, p, sdkDir, reqs); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(p.venv(), envMarker), []byte(want), 0o640)
}

// installDeps installs the SDK and the plugin's requirements. Without the
// sandbox, as one uv command. With it, packages that are only unpacked
// (wheels, --no-build: no code of theirs runs) are installed outside it, from
// uv's shared cache, when the requirements are plain names and versions; a
// package that must be built (setup.py), or any other requirement line (an
// option, a URL, a file), is installed in the plugin's sandbox with a cache
// of its own.
func (m *Manager) installDeps(ctx context.Context, p *Plugin, sdkDir string, reqs []byte) error {
	sdk := sdkDir
	if m.Sandbox.Enabled() {
		// The SDK as a wheel, built outside: it is Omini's code.
		dist := filepath.Join(sdkDir, "dist")
		if out, err := m.uv(ctx, nil, "", "build", "--quiet", "--wheel", sdkDir, "-o", dist); err != nil {
			return fmt.Errorf("build the SDK: %w: %s", err, out)
		}
		wheels, _ := filepath.Glob(filepath.Join(dist, "*.whl"))
		if len(wheels) != 1 {
			return fmt.Errorf("build the SDK: %d wheels in %s", len(wheels), dist)
		}
		sdk = wheels[0]
	}
	args := []string{"pip", "install", "--quiet", "--python", p.python(), sdk}
	if len(bytes.TrimSpace(reqs)) > 0 {
		args = append(args, "-r", filepath.Join(p.root, "requirements.txt"))
	}
	if m.Sandbox.Enabled() && plainRequirements(reqs) {
		unpacked := append([]string{"pip", "install", "--no-build"}, args[2:]...)
		out, err := m.uv(ctx, nil, "", unpacked...)
		if err == nil {
			return nil
		}
		if !strings.Contains(out, "Building source distributions is disabled") {
			return fmt.Errorf("install the plugin's dependencies: %w: %s", err, out)
		}
		// A package needs building: in the sandbox, below.
	}
	if out, err := m.uv(ctx, p, sdkDir, args...); err != nil {
		return fmt.Errorf("install the plugin's dependencies: %w: %s", err, out)
	}
	return nil
}

// requirementLine is a requirement by name: extras, versions, a marker and
// a comment, nothing that points to a file, a URL or another index.
var requirementLine = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(\[[A-Za-z0-9._, -]*\])?\s*` +
	`([<>=!~]=?\s*[A-Za-z0-9.*+!_-]+(\s*,\s*[<>=!~]=?\s*[A-Za-z0-9.*+!_-]+)*)?\s*(;[^#/:@\\]*)?(#.*)?$`)

// plainRequirements tells whether requirements.txt holds only requirements
// by name (and blank lines and comments): safe to read outside the sandbox.
func plainRequirements(reqs []byte) bool {
	for line := range strings.SplitSeq(string(reqs), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !requirementLine.MatchString(line) {
			return false
		}
	}
	return true
}

// uv runs uv; with a plugin, in that plugin's sandbox (which also reads the
// SDK's copy in sdkDir).
func (m *Manager) uv(ctx context.Context, sandboxed *Plugin, sdkDir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, m.UV, args...)
	cmd.Env = append(childEnv(), "UV_NO_PROGRESS=1")
	if p := sandboxed; p != nil {
		cmd.Dir = p.home
		cmd.Env = append(cmd.Env, "TMPDIR="+p.tmp())
		if m.Sandbox.Enabled() {
			cmd.Env = append(cmd.Env, "UV_CACHE_DIR="+p.uvCache())
		}
		if err := m.Sandbox.Wrap(cmd, m.buildPolicy(p, sdkDir)); err != nil {
			return "", err
		}
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimSpace(tail(out.String(), 2000)), err
}

// envHash identifies an environment: the requirements and the SDK version.
func (m *Manager) envHash(reqs []byte) (string, error) {
	h := sha256.New()
	h.Write(reqs)
	err := fs.WalkDir(m.SDK, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, err := m.SDK.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, _ = io.WriteString(h, path)
		_, err = io.Copy(h, f)
		return err
	})
	return hex.EncodeToString(h.Sum(nil)), err
}

func copyFS(src fs.FS, root, dest string) error {
	return fs.WalkDir(src, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		target := filepath.Join(dest, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o640)
	})
}

// childEnv is the environment of plugin processes: enough to run Python and
// reach the network, never Omini's own settings (secret key...).
func childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "PATH", k == "HOME", k == "TZ", k == "LANG", k == "TMPDIR",
			strings.HasPrefix(k, "LC_"), strings.HasSuffix(k, "_PROXY"), strings.HasSuffix(k, "_proxy"),
			k == "SSL_CERT_FILE", k == "SSL_CERT_DIR", k == "NIX_SSL_CERT_FILE",
			strings.HasPrefix(k, "UV_"), k == "XDG_CACHE_HOME", k == "XDG_DATA_HOME":
			env = append(env, kv)
		}
	}
	return env
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

var errNoOutput = errors.New("the plugin wrote no answer")
