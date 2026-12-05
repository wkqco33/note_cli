package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUnlockBoardAndDeleteWithPin(t *testing.T) {
	var gotUnlockPin string
	var gotDeleteHeader string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/boards/7/unlock":
			var req BoardUnlockRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode unlock req: %v", err)
			}
			gotUnlockPin = req.Pin
			_ = json.NewEncoder(w).Encode(BoardRead{
				ID:        7,
				Title:     "Secret",
				Content:   "Unlocked content",
				IsPrivate: true,
				IsLocked:  false,
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/boards/7":
			gotDeleteHeader = r.Header.Get("X-Board-Pin")
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newTestClient(server.URL + "/api/v1")

	board, err := client.UnlockBoard(7, "0123")
	if err != nil {
		t.Fatalf("UnlockBoard failed: %v", err)
	}
	if gotUnlockPin != "0123" {
		t.Fatalf("expected pin 0123, got %q", gotUnlockPin)
	}
	if board.IsLocked || board.Content != "Unlocked content" {
		t.Fatalf("unexpected unlocked board: %+v", board)
	}

	if err := client.DeleteBoardWithPin(7, "0123"); err != nil {
		t.Fatalf("DeleteBoardWithPin failed: %v", err)
	}
	if gotDeleteHeader != "0123" {
		t.Fatalf("expected X-Board-Pin 0123, got %q", gotDeleteHeader)
	}
}
