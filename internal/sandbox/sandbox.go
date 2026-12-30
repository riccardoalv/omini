// Package sandbox runs plugin processes with access to the files they need
// and nothing else of the machine Omini runs on: not Omini's database, its
// secret key, backups or the other plugins. It uses Landlock (Linux 5.13 and
// later), which works without root, also in a container.
//
// A process is sandboxed by running it through Omini's own binary: the
// command becomes `omini <marker> program args...`, with the policy in the
// environment. Main (called first thing in main) applies the policy to
// itself and replaces itself with the program, which inherits it and cannot
// lift it.
package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Policy is what a sandboxed process may touch. Paths that do not exist are
// skipped, so a folder the process writes must be created before. The
// network is not restricted: plugins talk to devices.
type Policy struct {
	Read  []string `json:"read,omitempty"`  // read and execute
	Write []string `json:"write,omitempty"` // read, execute, create, change and remove
}

// Mode is OMINI_PLUGIN_SANDBOX.
type Mode string

const (
	ModeAuto     Mode = "auto"     // sandbox when the kernel can, else run without and say so
	ModeRequired Mode = "required" // refuse to run plugins without the sandbox
	ModeOff      Mode = "off"      // never sandbox
)

// ParseMode reads OMINI_PLUGIN_SANDBOX ("" is auto).
func ParseMode(s string) (Mode, error) {
	switch m := Mode(strings.ToLower(strings.TrimSpace(s))); m {
	case "":
		return ModeAuto, nil
	case ModeAuto, ModeRequired, ModeOff:
		return m, nil
	default:
		return "", fmt.Errorf("OMINI_PLUGIN_SANDBOX must be auto, required or off, not %q", s)
	}
}

// Sandbox wraps commands so they run under a policy.
type Sandbox struct {
	Mode Mode
	// ABI is the Landlock version the kernel offers; 0 when it offers none.
	ABI int
	// Why is the reason the sandbox is not available ("" when it is).
	Why string
	exe string // the running binary, which applies the policy
}

// Status describes the sandbox for the UI and the diagnostics.
type Status struct {
	Mode    Mode   `json:"mode"`
	Enabled bool   `json:"enabled"`
	ABI     int    `json:"abi,omitempty"`
	Reason  string `json:"reason,omitempty"` // why it is not enabled
}

// New sets the sandbox up for this machine. exe is the binary that applies
// the policies (os.Executable(); tests pass theirs).
func New(mode Mode, exe string) *Sandbox {
	s := &Sandbox{Mode: mode, exe: exe}
	if mode == ModeOff {
		s.Why = "turned off (OMINI_PLUGIN_SANDBOX=off)"
		return s
	}
	s.ABI, s.Why = probe()
	return s
}

// Enabled tells whether commands are sandboxed.
func (s *Sandbox) Enabled() bool { return s != nil && s.Mode != ModeOff && s.ABI > 0 }

// Status reports the sandbox's state.
func (s *Sandbox) Status() Status {
	if s == nil {
		return Status{Mode: ModeOff, Reason: "not set up"}
	}
	st := Status{Mode: s.Mode, Enabled: s.Enabled(), ABI: s.ABI}
	if !st.Enabled {
		st.Reason = s.Why
	}
	return st
}

// ErrUnavailable is returned by Wrap when the sandbox is required but the
// kernel cannot provide it.
var ErrUnavailable = errors.New("plugins must run in a sandbox (OMINI_PLUGIN_SANDBOX=required)")

// Wrap makes cmd run under p. Call it once cmd's Path, Args and Env are
// set. Without the sandbox (off, or auto on a kernel without Landlock) cmd
// is left as it is.
func (s *Sandbox) Wrap(cmd *exec.Cmd, p Policy) error {
	if !s.Enabled() {
		if s != nil && s.Mode == ModeRequired {
			return fmt.Errorf("%w, but %s", ErrUnavailable, s.Why)
		}
		return nil
	}
	path := cmd.Path
	if !filepath.IsAbs(path) {
		abs, err := exec.LookPath(path)
		if err != nil {
			return err
		}
		if abs, err = filepath.Abs(abs); err != nil {
			return err
		}
		path = abs
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(append([]string(nil), env...), envPolicy+"="+string(raw))
	cmd.Args = append([]string{s.exe, marker, path}, cmd.Args[1:]...)
	cmd.Path = s.exe
	return nil
}

const (
	marker    = "__omini-sandbox"
	envPolicy = "OMINI_SANDBOX_POLICY"
)

// Main applies the policy and runs the program when this process was
// started by Wrap; otherwise it returns at once. Call it first in main (and
// in TestMain of packages that test sandboxed commands).
func Main() {
	if len(os.Args) < 3 || os.Args[1] != marker {
		return
	}
	var p Policy
	if err := json.Unmarshal([]byte(os.Getenv(envPolicy)), &p); err != nil {
		fail(fmt.Errorf("invalid policy: %w", err))
	}
	env := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, envPolicy+"=") {
			env = append(env, kv)
		}
	}
	fail(enter(p, os.Args[2], os.Args[2:], env)) // returns only on failure
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "omini sandbox:", err)
	os.Exit(126)
}

// System is what any program needs to run: binaries, libraries, the
// interpreter's standard library, and from /etc only what the C library and
// Python read (certificates, names, time zones), never all of /etc (a
// service's settings, OMINI_SECRET_KEY in a unit file).
var System = []string{
	"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/nix/store", "/run/current-system/sw",
	"/proc", "/sys/devices/system/cpu",
	"/etc/ssl", "/etc/pki", "/etc/ca-certificates", "/etc/ca-certificates.conf",
	"/etc/resolv.conf", "/etc/hosts", "/etc/host.conf", "/etc/nsswitch.conf", "/etc/gai.conf",
	"/etc/services", "/etc/protocols", "/etc/passwd", "/etc/group",
	"/etc/localtime", "/etc/timezone", "/etc/ld.so.cache", "/etc/ld.so.conf", "/etc/ld.so.conf.d",
	"/etc/mime.types", "/etc/os-release", "/etc/static",
	"/run/systemd/resolve",
}

// Dev are the device files a program may read and write.
var Dev = []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom"}
