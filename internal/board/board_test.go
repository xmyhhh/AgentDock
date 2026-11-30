package board

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestAreasOverlap(t *testing.T) {
	tests := []struct {
		left, right string
		overlap     bool
	}{
		{"internal/api", "internal/api/users", true},
		{"internal/api/users", "internal/api", true},
		{"internal/api", "internal/api2", false},
		{"cmd", "internal", false},
		{"internal\\api", "/internal/api/", true},
	}
	for _, test := range tests {
		if got := AreasOverlap(test.left, test.right); got != test.overlap {
			t.Errorf("AreasOverlap(%q, %q) = %v, want %v", test.left, test.right, got, test.overlap)
		}
	}
}

func TestStoreClaimsConflictHeartbeatAndMessageExpiry(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(t.TempDir(), ".agents", "board.json"))
	store.Now = func() time.Time { return now }

	entry, err := store.Claim(ClaimInput{Agent: "agent-a", Area: "internal/api", Task: "API handler"})
	if err != nil {
		t.Fatal(err)
	}
	if entry.ExpiresAt != now.Add(LeaseDuration) {
		t.Fatalf("claim expiry = %s, want %s", entry.ExpiresAt, now.Add(LeaseDuration))
	}
	if _, err := store.Claim(ClaimInput{Agent: "agent-b", Area: "internal/api/users", Task: "User API"}); err == nil {
		t.Fatal("expected overlapping claim to fail")
	} else {
		var conflict *ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("claim error = %T, want ConflictError", err)
		}
	}

	if _, err := store.Heartbeat("agent-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SendMessage(MessageInput{From: "agent-a", To: "agent-b", Text: "API ready"}); err != nil {
		t.Fatal(err)
	}
	inbox, err := store.Inbox("agent-b", "", 10)
	if err != nil || len(inbox) != 1 {
		t.Fatalf("inbox = %#v, err = %v", inbox, err)
	}

	now = now.Add(MessageRetention + time.Nanosecond)
	if _, err := store.Inbox("agent-b", "", 10); err != nil {
		t.Fatal(err)
	}
	b, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 0 {
		t.Fatalf("expired messages remain: %#v", b.Messages)
	}
}

func TestLegacyEntryGetsLease(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(t.TempDir(), ".agents", "board.json"))
	store.Now = func() time.Time { return now }
	if _, err := store.Claim(ClaimInput{Agent: "a", Area: "x", Task: "old"}); err != nil {
		t.Fatal(err)
	}
	b, err := store.Snapshot()
	if err != nil || len(b.Entries) != 1 {
		t.Fatalf("snapshot = %#v, err = %v", b, err)
	}
	if b.Entries[0].ExpiresAt.IsZero() {
		t.Fatal("entry should have a lease")
	}
}

func TestConcurrentClaimsKeepEveryEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".agents", "board.json")
	const agents = 12
	var wait sync.WaitGroup
	errorsOut := make(chan error, agents)
	for i := 0; i < agents; i++ {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			store := NewStore(path)
			_, err := store.Claim(ClaimInput{
				Agent: fmt.Sprintf("agent-%02d", i),
				Area:  fmt.Sprintf("module-%02d", i),
				Task:  "parallel work",
			})
			errorsOut <- err
		}(i)
	}
	wait.Wait()
	close(errorsOut)
	for err := range errorsOut {
		if err != nil {
			t.Fatal(err)
		}
	}
	b, err := NewStore(path).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Entries) != agents {
		t.Fatalf("entries = %d, want %d; a concurrent write was lost", len(b.Entries), agents)
	}
}

func TestConcurrentConflictingClaimsHaveOneWinner(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".agents", "board.json")
	const agents = 10
	var wait sync.WaitGroup
	outcomes := make(chan error, agents)
	for i := 0; i < agents; i++ {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			store := NewStore(path)
			_, err := store.Claim(ClaimInput{Agent: fmt.Sprintf("agent-%02d", i), Area: "internal/api", Task: "same area"})
			outcomes <- err
		}(i)
	}
	wait.Wait()
	close(outcomes)
	winners, conflicts := 0, 0
	for err := range outcomes {
		var conflict *ConflictError
		switch {
		case err == nil:
			winners++
		case errors.As(err, &conflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if winners != 1 || conflicts != agents-1 {
		t.Fatalf("winners = %d, conflicts = %d", winners, conflicts)
	}
	b, err := NewStore(path).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(b.Entries))
	}
}
