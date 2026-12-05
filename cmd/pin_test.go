package cmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"note_cli/api"
)

func TestValidatePin(t *testing.T) {
	for _, valid := range []string{"0000", "0123", "9999"} {
		if err := validatePin(valid); err != nil {
			t.Errorf("expected %q to be valid, got %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "123", "12345", "12a4", "abcd"} {
		if err := validatePin(invalid); err == nil {
			t.Errorf("expected %q to be invalid", invalid)
		}
	}
}

func TestResolvePinFlag(t *testing.T) {
	pinFile := filepath.Join(t.TempDir(), "pin.txt")
	if err := os.WriteFile(pinFile, []byte("0420\n"), 0600); err != nil {
		t.Fatalf("write pin file: %v", err)
	}

	pin, provided, err := resolvePinFlag("", false, pinFile, strings.NewReader(""))
	if err != nil || !provided || pin != "0420" {
		t.Fatalf("resolvePinFlag file failed: pin=%q provided=%v err=%v", pin, provided, err)
	}

	pin, provided, err = resolvePinFlag("", true, "", strings.NewReader("1234\n"))
	if err != nil || !provided || pin != "1234" {
		t.Fatalf("resolvePinFlag stdin failed: pin=%q provided=%v err=%v", pin, provided, err)
	}

	if _, _, err := resolvePinFlag("1234", true, "", strings.NewReader("")); err == nil {
		t.Fatal("expected error when multiple pin flags provided")
	}
}

type fakePinStore struct {
	pin string
}

func (f *fakePinStore) Close() error                                        { return nil }
func (f *fakePinStore) GetBoards() ([]api.BoardRead, error)                 { return nil, nil }
func (f *fakePinStore) CreateBoard(api.BoardCreate) (*api.BoardRead, error) { return nil, nil }
func (f *fakePinStore) GetBoard(int) (*api.BoardRead, error)                { return nil, nil }
func (f *fakePinStore) UpdateBoard(int, api.BoardUpdate) (*api.BoardRead, error) {
	return nil, nil
}
func (f *fakePinStore) DeleteBoard(int) error                            { return nil }
func (f *fakePinStore) DeleteBoardWithPin(int, string) error             { return nil }
func (f *fakePinStore) GetFiles() ([]api.FileRead, error)                { return nil, nil }
func (f *fakePinStore) UploadFile(string) (*api.FileRead, error)         { return nil, nil }
func (f *fakePinStore) DownloadFile(int, string, string) (string, error) { return "", nil }
func (f *fakePinStore) DownloadFileTemp(int, string) (string, error)     { return "", nil }
func (f *fakePinStore) DeleteFile(int) error                             { return nil }
func (f *fakePinStore) GetFileStream(int) (io.ReadCloser, int64, error)  { return nil, 0, nil }
func (f *fakePinStore) UnlockBoard(id int, pin string) (*api.BoardRead, error) {
	if pin != f.pin {
		return nil, errors.New("비밀번호가 일치하지 않습니다")
	}
	return &api.BoardRead{ID: id, Title: "S", Content: "OK", IsPrivate: true, IsLocked: false}, nil
}

func TestUnlockNoteWithPinInteractiveRetryAndNoInput(t *testing.T) {
	store := &fakePinStore{pin: "0123"}

	// Non-interactive without flag -> ErrInteractionRequired
	withInteractiveEnv(t, true, false, false)
	_, _, err := unlockNoteWithPin(store, 1, "", false, "", strings.NewReader(""))
	if !errors.Is(err, ErrInteractionRequired) {
		t.Fatalf("expected ErrInteractionRequired, got %v", err)
	}

	// Interactive: 1st attempt wrong, 2nd attempt right
	origPrompt := pinPromptFn
	defer func() { pinPromptFn = origPrompt }()
	attempts := 0
	pinPromptFn = func(string) (string, error) {
		attempts++
		if attempts == 1 {
			return "9999", nil
		}
		return "0123", nil
	}
	withInteractiveEnv(t, false, false, true)
	board, pin, err := unlockNoteWithPin(store, 1, "", false, "", strings.NewReader(""))
	if err != nil {
		t.Fatalf("expected unlock success on retry, got %v", err)
	}
	if pin != "0123" || board.Content != "OK" {
		t.Fatalf("unexpected result: pin=%q board=%+v", pin, board)
	}
}
