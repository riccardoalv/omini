package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestMutes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "omini.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0).UTC()
	hour := now.Add(time.Hour)
	if _, err := s.MuteNode(ctx, "dev:sw", &hour, now); err != nil {
		t.Fatal(err)
	}
	m, err := s.MuteNode(ctx, "mac:aa", nil, now)
	if err != nil || m.Until != nil || !m.MutedAt.Equal(now) {
		t.Fatalf("forever: %+v %v", m, err)
	}
	// Muted again: the new duration replaces the old.
	later := now.Add(8 * time.Hour)
	if _, err := s.MuteNode(ctx, "dev:sw", &later, now); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListMutes(ctx, now)
	if err != nil || len(list) != 2 || list[0].NodeID != "dev:sw" || !list[0].Until.Equal(later) || list[1].Until != nil {
		t.Fatalf("list: %+v %v", list, err)
	}
	if !list[0].Active(now) || list[0].Active(later) || !list[1].Active(later.Add(1000*time.Hour)) {
		t.Fatal("active")
	}

	// Kept across a restart.
	s.Close()
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if list, _ := s.ListMutes(ctx, now); len(list) != 2 {
		t.Fatalf("after reopening: %+v", list)
	}

	// A mute that ended is gone (and deleted).
	if list, _ := s.ListMutes(ctx, later); len(list) != 1 || list[0].NodeID != "mac:aa" {
		t.Fatalf("after the end: %+v", list)
	}
	if list, _ := s.ListMutes(ctx, now); len(list) != 1 {
		t.Fatalf("an ended mute came back: %+v", list)
	}

	// It follows a node that changes id.
	if err := s.RenameNode(ctx, "mac:aa", "dev:aa"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListMutes(ctx, now); len(list) != 1 || list[0].NodeID != "dev:aa" {
		t.Fatalf("renamed: %+v", list)
	}

	if err := s.UnmuteNode(ctx, "dev:aa"); err != nil {
		t.Fatal(err)
	}
	if err := s.UnmuteNode(ctx, "dev:aa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unmute twice: %v", err)
	}
	if list, _ := s.ListMutes(ctx, now); len(list) != 0 {
		t.Fatalf("after unmuting: %+v", list)
	}
}
