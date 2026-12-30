package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/riccardoalv/omini/internal/sandbox"
)

// What a plugin may touch when it runs (see internal/sandbox): its code, its
// Python environment, the state of this integration and its own temporary
// folder, plus the system's programs and libraries. Never the rest of
// Omini's data folder (database, secret key, backups, other plugins).

func (p *Plugin) tmp() string { return filepath.Join(p.home, "tmp") }

// runPolicy is the policy of a collection, test, apply or backup.
func (m *Manager) runPolicy(p *Plugin, interpreter, state string) sandbox.Policy {
	read := m.systemRead(interpreter)
	read = append(read, p.root)
	if m.Interpreter == "" {
		read = append(read, p.venv())
	}
	return sandbox.Policy{Read: read, Write: []string{state, p.tmp()}}
}

// buildPolicy is the policy of installing the plugin's dependencies, whose
// packages may run code of their own (setup.py).
func (m *Manager) buildPolicy(p *Plugin, sdkDir string) sandbox.Policy {
	read := m.systemRead(p.python())
	if uv, err := exec.LookPath(m.UV); err == nil {
		if real, err := filepath.EvalSymlinks(uv); err == nil {
			read = append(read, m.safe([]string{filepath.Dir(real)})...)
		}
	}
	read = append(read, p.root, sdkDir)
	return sandbox.Policy{Read: read, Write: []string{p.venv(), p.tmp(), p.uvCache()}}
}

// uvCache is the plugin's own uv cache when sandboxed: a shared one would
// let one plugin's packages change what another plugin installs.
func (p *Plugin) uvCache() string { return filepath.Join(p.home, ".cache", "uv") }

// systemRead is what every sandboxed plugin process reads: the system's
// folders, the programs on PATH, the interpreters' installations, custom
// certificates and uv's settings. A folder that holds Omini's data folder is
// left out (it would expose all of it).
func (m *Manager) systemRead(interpreter string) []string {
	read := append([]string(nil), sandbox.System...)
	read = append(read, filepath.SplitList(os.Getenv("PATH"))...)
	if real, err := filepath.EvalSymlinks(interpreter); err == nil {
		read = append(read, filepath.Dir(real))
		if filepath.Base(filepath.Dir(real)) == "bin" {
			// …/python-3.12/bin/python3.12 → …/python-3.12 (its standard library).
			read = append(read, filepath.Dir(filepath.Dir(real)))
		}
	}
	if f := os.Getenv("SSL_CERT_FILE"); f != "" {
		read = append(read, f)
	}
	read = append(read, filepath.SplitList(os.Getenv("SSL_CERT_DIR"))...)
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		read = append(read, filepath.Join(x, "uv"))
	} else if h, err := os.UserHomeDir(); err == nil {
		read = append(read, filepath.Join(h, ".config", "uv"))
	}
	read = append(read, "/etc/uv")
	return m.safe(read)
}

// safe drops relative paths and folders that hold Omini's data folder, the
// whole home or the system's temporary folder.
func (m *Manager) safe(paths []string) []string {
	data := filepath.Dir(m.Dir)
	home, _ := os.UserHomeDir()
	broad := map[string]bool{"/": true, "/home": true, "/root": true, "/tmp": true, "/var": true, home: true, os.TempDir(): true}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		if broad[p] || p == data || strings.HasPrefix(data, p+string(filepath.Separator)) {
			continue
		}
		out = append(out, p)
	}
	return out
}
