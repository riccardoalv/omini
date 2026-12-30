//go:build !linux

package sandbox

import "errors"

func probe() (int, string) { return 0, "Landlock is only available on Linux" }

func enter(Policy, string, []string, []string) error {
	return errors.New("Landlock is only available on Linux")
}
