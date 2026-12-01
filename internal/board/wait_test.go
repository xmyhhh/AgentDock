package board

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func newWaitStore(t *testing.T) *Store {
	t.Helper()
	return NewStore(filepath.Join(t.TempDir(), ".agents", "board.json"))
}

func sendTo(t *testing.T, store *Store, from, to, area, text string) Message {
	t.Helper()
	message, err := store.SendMessage(MessageInput{From: from, To: to, Area: area, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func TestWaitReturnsOldestBatchInOrder(t *testing.T) {
	store := newWaitStore(t)
	var ids []string
	for i := 0; i < 5; i++ {
		ids = append(ids, sendTo(t, store, "peer", "me", "", "msg").ID)
	}

	result, err := store.Wait(context.Background(), WaitInput{Agent: "me", Limit: 2, Interval: time.Millisecond, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if result.TimedOut || len(result.Messages) != 2 {
		t.Fatalf("first batch = %#v, want 2 messages", result)
	}
	if result.Messages[0].ID != ids[0] || result.Messages[1].ID != ids[1] {
		t.Fatalf("first batch ids = %s, %s; want %s, %s", result.Messages[0].ID, result.Messages[1].ID, ids[0], ids[1])
	}
	if result.NextAfter != ids[1] {
		t.Fatalf("nextAfter = %q, want %q", result.NextAfter, ids[1])
	}

	result, err = store.Wait(context.Background(), WaitInput{Agent: "me", After: result.NextAfter, Limit: 2, Interval: time.Millisecond, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Messages) != 2 || result.Messages[0].ID != ids[2] || result.NextAfter != ids[3] {
		t.Fatalf("second batch = %#v", result)
	}

	result, err = store.Wait(context.Background(), WaitInput{Agent: "me", After: result.NextAfter, Limit: 2, Interval: time.Millisecond, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Messages) != 1 || result.Messages[0].ID != ids[4] {
		t.Fatalf("third batch = %#v", result)
	}
}

func TestWaitFiltersRecipientsAreaAndExpired(t *testing.T) {
	store := newWaitStore(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	store.Now = func() time.Time { return now }

	expired := sendTo(t, store, "peer", "me", "", "expired")

	now = now.Add(MessageRetention + time.Nanosecond)
	broadcast := sendTo(t, store, "peer", "", "", "broadcast")
	direct := sendTo(t, store, "peer", "me", "internal/api/users", "direct")
	sendTo(t, store, "peer", "other", "", "not mine")
	sendTo(t, store, "peer", "me", "cmd", "wrong area")
	sendTo(t, store, "me", "", "", "own broadcast")
	noArea := sendTo(t, store, "peer", "me", "", "no area")

	result, err := store.Wait(context.Background(), WaitInput{
		Agent: "me", Area: "internal/api", Limit: 10, Interval: time.Millisecond, Timeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{broadcast.ID, direct.ID, noArea.ID}
	if len(result.Messages) != len(want) {
		t.Fatalf("messages = %#v, want %d", result.Messages, len(want))
	}
	for i, id := range want {
		if result.Messages[i].ID != id {
			t.Fatalf("message %d = %s, want %s", i, result.Messages[i].ID, id)
		}
	}
	if len(result.Messages) > 0 && result.Messages[0].ID == expired.ID {
		t.Fatal("expired message was returned")
	}
}

func TestWaitMissingCursorRestartsFromBeginning(t *testing.T) {
	store := newWaitStore(t)
	first := sendTo(t, store, "peer", "me", "", "first")
	sendTo(t, store, "peer", "me", "", "second")

	result, err := store.Wait(context.Background(), WaitInput{
		Agent: "me", After: "missing-id", Limit: 1, Interval: time.Millisecond, Timeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Messages) != 1 || result.Messages[0].ID != first.ID {
		t.Fatalf("result = %#v, want oldest retained message", result)
	}
}

func TestWaitWakesOnNewMessage(t *testing.T) {
	store := newWaitStore(t)
	started := time.Now()
	results := make(chan WaitResult, 1)
	errs := make(chan error, 1)
	go func() {
		result, err := store.Wait(context.Background(), WaitInput{
			Agent: "me", Interval: 10 * time.Millisecond, Timeout: 2 * time.Second,
		})
		if err != nil {
			errs <- err
			return
		}
		results <- result
	}()

	time.Sleep(50 * time.Millisecond)
	sent := sendTo(t, store, "peer", "me", "", "wake up")

	select {
	case err := <-errs:
		t.Fatal(err)
	case result := <-results:
		if len(result.Messages) != 1 || result.Messages[0].ID != sent.ID {
			t.Fatalf("result = %#v", result)
		}
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("wake took %s", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait did not wake up")
	}
}

func TestWaitTimesOut(t *testing.T) {
	store := newWaitStore(t)
	result, err := store.Wait(context.Background(), WaitInput{
		Agent: "me", Timeout: 50 * time.Millisecond, Interval: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.TimedOut || len(result.Messages) != 0 {
		t.Fatalf("result = %#v, want timeout with no messages", result)
	}
}

func TestWaitHonorsContextCancellation(t *testing.T) {
	store := newWaitStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	_, err := store.Wait(ctx, WaitInput{Agent: "me", Interval: 5 * time.Millisecond})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestViewDoesNotPruneOrRewrite(t *testing.T) {
	store := newWaitStore(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	store.Now = func() time.Time { return now }
	sent := sendTo(t, store, "peer", "me", "", "keep me")

	now = now.Add(MessageRetention + time.Nanosecond)
	state, err := store.View()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Messages) != 1 || state.Messages[0].ID != sent.ID {
		t.Fatalf("view = %#v, want the expired message left in place", state.Messages)
	}
}

func TestWaitReadsWhileWriterAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".agents", "board.json")
	waiter := NewStore(path)
	writer := NewStore(path)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 10; i++ {
			if _, err := writer.SendMessage(MessageInput{From: "writer", To: "me", Text: "update"}); err != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	result, err := waiter.Wait(context.Background(), WaitInput{
		Agent: "me", Limit: 50, Interval: 5 * time.Millisecond, Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Messages) == 0 {
		t.Fatal("wait did not observe a concurrent write")
	}
	<-done
}
