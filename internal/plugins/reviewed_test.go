package plugins

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A community plugin of the store is installed at the commit that was
// reviewed: not its latest release, not where its tag points now.
func TestTheStoreInstallsTheReviewedCommit(t *testing.T) {
	gh := newFakeReleases(t, map[string]*fakeRepo{
		"rev": {latest: "v1.2.0", commits: map[string]string{"v1.0.0": sha('a'), "v1.1.0": sha('b'), "v1.2.0": sha('c')}},
	})
	entry := CatalogEntry{
		ID: "rev", Name: "Rev", URL: "https://github.com/someone/rev", Publisher: "community", Trust: "experimental",
		ReviewedVersion: "v1.1.0", ReviewedCommit: sha('b'),
	}
	setRemote([]CatalogEntry{entry})
	defer setRemote(nil)
	m := &Manager{Dir: t.TempDir(), Interpreter: "/bin/sh", GitHub: gh.srv.URL, Codeload: gh.srv.URL, HTTP: gh.srv.Client()}
	ctx := context.Background()

	// No version, the reviewed release or its commit: the reviewed commit.
	for _, v := range []string{"", "v1.1.0", "1.1.0", sha('b')[:7]} {
		p, err := m.Install(ctx, entry.URL, v, false)
		if err != nil {
			t.Fatalf("install %q: %v", v, err)
		}
		if p.Source.Commit != sha('b') || p.Source.Version != "v1.1.0" || p.Manifest.Version != "1.1.0" {
			t.Fatalf("install %q: %+v %s", v, p.Source, p.Manifest.Version)
		}
	}

	// A newer release is not offered as an update, only reported.
	if u := m.Updates(ctx, true)[0]; u.Update || u.Reason != ReasonUnreviewed || u.Latest != "v1.2.0" {
		t.Fatalf("update past the review: %+v", u)
	}
	if got := m.UpdateAll(ctx, nil); len(got) != 0 {
		t.Fatalf("update all installed an unreviewed release: %+v", got)
	}

	// Another version needs the user's confirmation.
	_, err := m.Install(ctx, entry.URL, "v1.2.0", false)
	var unrev *UnreviewedError
	if !errors.As(err, &unrev) || unrev.Reviewed != "v1.1.0" || !strings.Contains(err.Error(), "not reviewed") {
		t.Fatalf("unconfirmed unreviewed version: %v", err)
	}
	p, err := m.Install(ctx, entry.URL, "v1.0.0", true)
	if err != nil || p.Source.Commit != sha('a') || p.Source.Version != "v1.0.0" {
		t.Fatalf("confirmed version: %+v %v", p, err)
	}

	// Behind the review: "update all" brings it to the reviewed commit.
	if u := m.Updates(ctx, false)[0]; !u.Update || u.Latest != "v1.1.0" {
		t.Fatalf("update to the review: %+v", u)
	}
	if got := m.UpdateAll(ctx, nil); len(got) != 1 || got[0].Error != "" || got[0].To != "v1.1.0" {
		t.Fatalf("update all: %+v", got)
	}
	if p, _ := m.Get("rev"); p.Source.Commit != sha('b') {
		t.Fatalf("after update all: %+v", p.Source)
	}

	// The reviewed commit changed for the same version (its tag was moved
	// after a first review): an update too.
	entry.ReviewedCommit = sha('c')
	setRemote([]CatalogEntry{entry})
	if u := m.Updates(ctx, false)[0]; !u.Update {
		t.Fatalf("same version, another reviewed commit: %+v", u)
	}
}

func TestAReviewedCommunityPluginNeedsItsCommit(t *testing.T) {
	const base = `"id":"x","name":"X","url":"https://github.com/a/b","publisher":"community","trust":"experimental"`
	for raw, want := range map[string]string{
		`[{` + base + `}]`: "needs reviewed_version and reviewed_commit",
		`[{` + base + `,"reviewed_version":"1.0.0"}]`:                             "needs reviewed_version and reviewed_commit",
		`[{` + base + `,"reviewed_version":"1.0.0","reviewed_commit":"1a2b3c4"}]`: "full commit id",
	} {
		if _, err := ParseIndex([]byte(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", raw, err, want)
		}
	}
	ok := `[{` + base + `,"reviewed_version":"1.0.0","reviewed_commit":"` + sha('a') + `"},` +
		`{"id":"y","name":"Y","url":"https://github.com/a/c","publisher":"community","trust":"unverified"}]`
	if _, err := ParseIndex([]byte(ok)); err != nil {
		t.Fatal(err)
	}
}
