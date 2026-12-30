//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// abiVersion asks the kernel which Landlock version it offers.
func abiVersion() (int, error) {
	v, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0, errno
	}
	return int(v), nil
}

func probe() (int, string) {
	v, err := abiVersion()
	switch {
	case errors.Is(err, unix.ENOSYS):
		return 0, "this kernel has no Landlock (it needs Linux 5.13 or later, built with Landlock)"
	case errors.Is(err, unix.EOPNOTSUPP):
		return 0, "Landlock is turned off in this kernel (it is enabled with landlock in the lsm= boot parameter)"
	case errors.Is(err, unix.EPERM):
		return 0, "Landlock is blocked here (a container's seccomp profile?)"
	case err != nil:
		return 0, "Landlock is not available: " + err.Error()
	}
	return v, ""
}

const (
	readRights = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR
	// The rights a rule on a file (not a folder) may have.
	fileRights = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_READ_FILE |
		unix.LANDLOCK_ACCESS_FS_TRUNCATE | unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	// Never given: making device files.
	deviceRights = unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK | unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	// Device files a process may read and write (Dev).
	devRights = unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE
)

// handled is every file system right Landlock version abi knows: what is not
// granted by a rule is denied.
func handled(abi int) uint64 {
	h := uint64(unix.LANDLOCK_ACCESS_FS_MAKE_SYM<<1 - 1) // version 1: EXECUTE … MAKE_SYM
	if abi >= 2 {
		h |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abi >= 3 {
		h |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	if abi >= 5 {
		h |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	return h
}

// enter restricts this process to p and replaces it with the program. It
// returns only on failure.
func enter(p Policy, path string, argv, env []string) error {
	// Landlock, no_new_privs and capabilities apply to the calling thread, and
	// execve keeps that thread's: stay on it until the exec.
	runtime.LockOSThread()
	abi, err := abiVersion()
	if err != nil {
		return fmt.Errorf("ask the kernel for Landlock: %w", err)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	dropCapabilities()

	h := handled(abi)
	attr := unix.LandlockRulesetAttr{Handled_access_fs: h}
	size := unsafe.Offsetof(attr.Handled_access_net) // versions 1 to 5: the file system only
	if abi >= 6 {
		// Nor signals to processes outside (Omini), nor its abstract sockets.
		attr.Scoped = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
		size = unsafe.Offsetof(attr.Quiet_access_fs)
	}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), size, 0)
	if errno != 0 {
		return fmt.Errorf("create the Landlock ruleset: %w", errno)
	}
	rules := func(paths []string, access uint64) error {
		for _, path := range paths {
			if err := addRule(int(fd), path, access&h); err != nil {
				return fmt.Errorf("allow %s: %w", path, err)
			}
		}
		return nil
	}
	write := h &^ deviceRights
	if err := rules(p.Read, readRights); err != nil {
		return err
	}
	if err := rules(p.Write, write); err != nil {
		return err
	}
	if err := rules(Dev, devRights); err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0); errno != 0 {
		return fmt.Errorf("enter the Landlock sandbox: %w", errno)
	}
	_ = unix.Close(int(fd))
	return syscall.Exec(path, argv, env)
}

// addRule allows access beneath path (or to the file at path). A path that
// does not exist is skipped.
func addRule(ruleset int, path string, access uint64) error {
	f, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.EACCES) {
			return nil
		}
		return err
	}
	defer unix.Close(f)
	var st unix.Stat_t
	if err := unix.Fstat(f, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &= fileRights
	}
	rule := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(f)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// dropCapabilities empties the capability bounding set, so that a program
// run as root (as in the Docker image) gets no capability: no raw sockets,
// no reading past file permissions. It needs CAP_SETPCAP; without it (not
// root) there is nothing to drop.
func dropCapabilities() {
	_ = unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0)
	last := 63
	if b, err := os.ReadFile("/proc/sys/kernel/cap_last_cap"); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			last = n
		}
	}
	for c := 0; c <= last; c++ {
		_ = unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(c), 0, 0, 0)
	}
}
