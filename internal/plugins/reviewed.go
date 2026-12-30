package plugins

import (
	"fmt"
	"strings"
)

// UnreviewedError is returned by Install when a version of a store plugin
// other than the reviewed one is asked for without confirming it.
type UnreviewedError struct {
	Name     string // the plugin's name in the store
	Version  string // the version asked for
	Reviewed string // the reviewed release
}

func (e *UnreviewedError) Error() string {
	return fmt.Sprintf("%s %s was not reviewed for the store (the reviewed release is %s): confirm to install it anyway",
		e.Name, e.Version, e.Reviewed)
}

// reviewedEntry returns the store entry of a repository when the store pins
// it to a reviewed commit.
func reviewedEntry(url string) *CatalogEntry {
	e, ok := CatalogFor(url)
	if !ok || e.ReviewedCommit == "" {
		return nil
	}
	return &e
}

func sameVersion(a, b string) bool { return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v") }

// pickReviewed decides what Install installs for a plugin pinned to its
// review: the reviewed commit for no version, the reviewed release or its
// commit; another version only when the user confirmed it (unreviewed),
// resolved as for any repository (ok false).
func pickReviewed(e CatalogEntry, version string, unreviewed bool) (sha, label string, ok bool, err error) {
	v := strings.ToLower(strings.TrimSpace(version))
	switch {
	case v == "", sameVersion(v, e.ReviewedVersion), len(v) >= 7 && strings.HasPrefix(e.ReviewedCommit, v):
		return e.ReviewedCommit, e.ReviewedVersion, true, nil
	case unreviewed:
		return "", "", false, nil
	default:
		return "", "", false, &UnreviewedError{Name: e.Name, Version: version, Reviewed: e.ReviewedVersion}
	}
}
