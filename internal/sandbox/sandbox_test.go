package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	Main()
	os.Exit(m.Run())
}

func testSandbox(t *testing.T) *Sandbox {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := New(ModeAuto, exe)
	if !s.Enabled() {
		t.Skip("no Landlock here:", s.Why)
	}
	return s
}

// run runs a shell script under p and returns its output and error.
func run(t *testing.T, s *Sandbox, p Policy, script string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "/bin/sh", "-c", script)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	if err := s.Wrap(cmd, p); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func TestASandboxedProcessSeesOnlyWhatItIsAllowed(t *testing.T) {
	s := testSandbox(t)
	data := t.TempDir() // stands for Omini's data folder
	mine := filepath.Join(data, "plugins", "x")
	if err := os.MkdirAll(filepath.Join(mine, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(data, "secret.key"), []byte("the key"), 0o600)
	_ = os.WriteFile(filepath.Join(mine, "code"), []byte("the code\n"), 0o600)
	p := Policy{Read: append(append(append([]string(nil), System...), filepath.SplitList(os.Getenv("PATH"))...), mine), Write: []string{filepath.Join(mine, "state")}}

	// What it is allowed: read its code, write its state, programs, /dev/null.
	out, err := run(t, s, p, `cat "$M/code" && echo saved > "$M/state/s" && cat "$M/state/s" && echo x > /dev/null && echo ok`,
		"M="+mine)
	if err != nil || out != "the code\nsaved\nok" {
		t.Fatalf("allowed: %v %q", err, out)
	}
	// What it is not: Omini's files, writing its own code, the parent's
	// environment (OMINI_SECRET_KEY lives there).
	for name, script := range map[string]string{
		"secret key":     `cat "$D/secret.key"`,
		"data folder":    `ls "$D"`,
		"write its code": `echo evil > "$M/code"`,
		"new file":       `echo evil > "$D/new"`,
		"parent env":     `cat /proc/$PPID/environ`,
	} {
		if out, err := run(t, s, p, script, "D="+data, "M="+mine); err == nil {
			t.Errorf("%s: allowed (%q)", name, out)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(mine, "code")); string(b) != "the code\n" {
		t.Fatalf("code changed: %q", b)
	}
	// The policy itself is not left in the program's environment.
	if out, err := run(t, s, p, `env`); err != nil || strings.Contains(out, envPolicy) {
		t.Fatalf("env: %v %q", err, out)
	}
}

func TestModes(t *testing.T) {
	off := New(ModeOff, "/nonexistent")
	cmd := exec.CommandContext(context.Background(), "/bin/true")
	if err := off.Wrap(cmd, Policy{}); err != nil || cmd.Path != "/bin/true" || off.Status().Enabled {
		t.Fatalf("off: %v %s %+v", err, cmd.Path, off.Status())
	}
	// Required, without Landlock: commands are refused.
	req := &Sandbox{Mode: ModeRequired, Why: "no Landlock"}
	if err := req.Wrap(exec.CommandContext(context.Background(), "/bin/true"), Policy{}); err == nil ||
		!strings.Contains(err.Error(), "no Landlock") {
		t.Fatalf("required: %v", err)
	}
	for in, want := range map[string]Mode{"": ModeAuto, "AUTO": ModeAuto, "required": ModeRequired, "off": ModeOff} {
		if m, err := ParseMode(in); err != nil || m != want {
			t.Errorf("ParseMode(%q) = %q %v", in, m, err)
		}
	}
	if _, err := ParseMode("maybe"); err == nil {
		t.Error("ParseMode accepted maybe")
	}
}
