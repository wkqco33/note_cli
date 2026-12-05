package local

import (
	"database/sql"
	"path/filepath"
	"testing"

	"note_cli/api"
)

func TestStorePrivateBoardLifecycle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "notes.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	created, err := store.CreateBoard(api.BoardCreate{
		Title:     "Secret",
		Content:   "Hidden body",
		Category:  "personal",
		Images:    []string{"file:///tmp/a.png"},
		IsPrivate: true,
		Pin:       "0123",
	})
	if err != nil {
		t.Fatalf("CreateBoard failed: %v", err)
	}
	if !created.IsPrivate || created.IsLocked || created.Content != "Hidden body" {
		t.Fatalf("unexpected created board: %+v", created)
	}

	// GetBoards & GetBoard mask content and images
	list, err := store.GetBoards()
	if err != nil || len(list) != 1 {
		t.Fatalf("GetBoards failed: %v", err)
	}
	if !list[0].IsLocked || list[0].Content != "" || len(list[0].Images) != 0 {
		t.Fatalf("expected masked board in list, got %+v", list[0])
	}

	locked, err := store.GetBoard(created.ID)
	if err != nil {
		t.Fatalf("GetBoard failed: %v", err)
	}
	if !locked.IsLocked || locked.Content != "" || len(locked.Images) != 0 {
		t.Fatalf("expected masked board from GetBoard, got %+v", locked)
	}

	// UnlockBoard wrong vs right PIN
	if _, err := store.UnlockBoard(created.ID, "9999"); err == nil {
		t.Fatal("expected UnlockBoard to fail on wrong PIN")
	}
	unlocked, err := store.UnlockBoard(created.ID, "0123")
	if err != nil {
		t.Fatalf("UnlockBoard failed: %v", err)
	}
	if unlocked.IsLocked || unlocked.Content != "Hidden body" || len(unlocked.Images) != 1 {
		t.Fatalf("unexpected unlocked board: %+v", unlocked)
	}

	// UpdateBoard requires CurrentPin and can change PIN
	newTitle := "Updated Secret"
	if _, err := store.UpdateBoard(created.ID, api.BoardUpdate{Title: &newTitle}); err == nil {
		t.Fatal("expected UpdateBoard without CurrentPin to fail")
	}
	curPin := "0123"
	newPin := "4567"
	updated, err := store.UpdateBoard(created.ID, api.BoardUpdate{
		Title:      &newTitle,
		CurrentPin: &curPin,
		Pin:        &newPin,
	})
	if err != nil {
		t.Fatalf("UpdateBoard failed: %v", err)
	}
	if updated.Title != newTitle {
		t.Fatalf("expected title %q, got %q", newTitle, updated.Title)
	}
	if _, err := store.UnlockBoard(created.ID, "0123"); err == nil {
		t.Fatal("expected old PIN to fail after change")
	}
	if _, err := store.UnlockBoard(created.ID, "4567"); err != nil {
		t.Fatalf("expected new PIN to succeed: %v", err)
	}

	// DeleteBoardWithPin
	if err := store.DeleteBoardWithPin(created.ID, "0123"); err == nil {
		t.Fatal("expected DeleteBoardWithPin to fail with wrong PIN")
	}
	if err := store.DeleteBoardWithPin(created.ID, "4567"); err != nil {
		t.Fatalf("DeleteBoardWithPin failed: %v", err)
	}
}

func TestStoreMigratesLegacyNotesSchema(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE notes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			content TEXT NOT NULL,
			category TEXT NOT NULL,
			images TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		INSERT INTO notes (title, content, category, images, created_at, updated_at)
		VALUES ('Old', 'Body', 'other', '[]', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
	`)
	_ = db.Close()
	if err != nil {
		t.Fatalf("seed legacy db failed: %v", err)
	}

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open legacy db failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	boards, err := store.GetBoards()
	if err != nil || len(boards) != 1 {
		t.Fatalf("GetBoards after migration failed: %v", err)
	}
	if boards[0].IsPrivate || boards[0].IsLocked || boards[0].Content != "Body" {
		t.Fatalf("unexpected migrated board: %+v", boards[0])
	}
}
