package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestTrashClearsItself(t *testing.T) {
	t.Parallel()
	library, handler := newServer(t)
	old := uploadAsset(t, handler, makeMedia(t, "old.jpg", "-Model=Old"))
	recent := uploadAsset(t, handler, makeMedia(t, "recent.jpg", "-Model=Recent"))
	kept := uploadAsset(t, handler, makeMedia(t, "kept.jpg", "-Model=Kept"))
	for _, asset := range []*Asset{&old, &recent, &kept} { // answers don't say where files are
		found, err := library.find(asset.ID)
		if err != nil || !exists(library.OriginalPath(found)) {
			t.Fatalf("no file: %v", err)
		}
		*asset = found
	}
	trash := func(id, value string) {
		t.Helper()
		expect(t, call(handler, "PATCH", "/api/assets/"+id, strings.NewReader(`{"trashed":`+value+`}`)), http.StatusOK)
	}
	daysAgo := func(id, days string) {
		t.Helper()
		if err := changedOne(library.db.Exec(`UPDATE assets SET trashed_at = datetime('now', ?) WHERE id = ?`, "-"+days+" days", id)); err != nil {
			t.Fatal(err)
		}
	}
	left := func(id string) int {
		asset, err := alex(library).Get(id)
		if err != nil || asset.DaysLeft == nil {
			return 0
		}
		return *asset.DaysLeft
	}

	for _, asset := range []Asset{old, recent, kept} {
		trash(asset.ID, "true")
	}
	if left(old.ID) != 30 {
		t.Errorf("starts with %d days", left(old.ID))
	}
	daysAgo(old.ID, "31")
	daysAgo(recent.ID, "29")
	daysAgo(kept.ID, "31")
	trash(kept.ID, "false")
	if left(recent.ID) != 1 || left(kept.ID) != 0 {
		t.Errorf("%d and %d days left, want 1 and none", left(recent.ID), left(kept.ID))
	}

	if count, err := library.clearOldTrash(0); err != nil || count != 0 {
		t.Errorf("deleted %d although that is turned off (%v)", count, err)
	}
	if count, err := library.clearOldTrash(30); err != nil || count != 1 {
		t.Errorf("deleted %d, want only the old one (%v)", count, err)
	}
	if _, err := alex(library).Get(old.ID); err == nil || exists(library.OriginalPath(old)) {
		t.Error("the old one is still there")
	}
	for _, asset := range []Asset{recent, kept} {
		if _, err := alex(library).Get(asset.ID); err != nil || !exists(library.OriginalPath(asset)) {
			t.Errorf("%s is gone too", asset.Name)
		}
	}
	trash(kept.ID, "true")
	if left(kept.ID) != 30 {
		t.Errorf("starts over with %d days", left(kept.ID))
	}
}
