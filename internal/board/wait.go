package board

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// DefaultWaitInterval is how often Wait re-reads the board. Waiting happens
// inside a single blocking CLI call, so this interval trades wake-up latency
// for disk reads and never involves a model.
const DefaultWaitInterval = 10 * time.Second

// MaxWaitMessages caps one wait batch. It matches the Inbox limit so a single
// wake-up stays small enough to read comfortably.
const MaxWaitMessages = 50

// WaitInput describes a blocking wait for coordination messages.
//
// After is the id of the last message the caller has seen. An empty After
// starts at the oldest retained message, so the first call doubles as a
// catch-up; later calls should pass the previous NextAfter to avoid receiving
// old messages again.
type WaitInput struct {
	Agent    string
	Area     string
	After    string
	Limit    int
	Timeout  time.Duration
	Interval time.Duration
}

// WaitResult is the compact JSON shape printed by "agentdock wait".
type WaitResult struct {
	Messages  []Message `json:"messages"`
	NextAfter string    `json:"nextAfter"`
	TimedOut  bool      `json:"timedOut"`
}

// Wait blocks until a message addressed to Agent (directly or as a broadcast)
// appears after After, the context is cancelled, or the timeout expires.
//
// It polls the board file instead of a watcher so it works on every supported
// platform with only the standard library, and it uses View so polling never
// prunes or rewrites the board.
func (s *Store) Wait(ctx context.Context, input WaitInput) (WaitResult, error) {
	input.Agent = strings.TrimSpace(input.Agent)
	input.Area = cleanArea(input.Area)
	input.After = strings.TrimSpace(input.After)
	if input.Agent == "" {
		return WaitResult{}, fmt.Errorf("%w: agent is required", ErrInvalid)
	}
	if input.Limit <= 0 || input.Limit > MaxWaitMessages {
		input.Limit = 20
	}
	if input.Interval <= 0 {
		input.Interval = DefaultWaitInterval
	}

	var deadline time.Time
	if input.Timeout > 0 {
		deadline = time.Now().Add(input.Timeout)
	}

	for {
		state, err := s.View()
		if err != nil {
			return WaitResult{}, err
		}
		if messages := waitMessages(state, input, s.now()); len(messages) > 0 {
			return WaitResult{
				Messages:  messages,
				NextAfter: messages[len(messages)-1].ID,
			}, nil
		}
		// Read once more after the timer fires before declaring a timeout so
		// a message written during the last sleep is not lost.
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return WaitResult{Messages: []Message{}, NextAfter: input.After, TimedOut: true}, nil
		}

		sleep := input.Interval
		if !deadline.IsZero() {
			if remaining := time.Until(deadline); remaining < sleep {
				sleep = remaining
			}
		}
		timer := time.NewTimer(sleep)
		select {
		case <-ctx.Done():
			timer.Stop()
			return WaitResult{}, ctx.Err()
		case <-timer.C:
		}
	}
}

// waitMessages returns the oldest matching messages after the cursor, capped
// at Limit. Returning the oldest first lets a caller drain a large backlog in
// batches without skipping any message.
func waitMessages(state Board, input WaitInput, now time.Time) []Message {
	start := 0
	if input.After != "" {
		start = -1
		for i := range state.Messages {
			if state.Messages[i].ID == input.After {
				start = i + 1
				break
			}
		}
		// A cursor disappears when its message expires. Restart from the
		// beginning rather than skipping messages that are still retained.
		if start < 0 {
			start = 0
		}
	}

	messages := make([]Message, 0, input.Limit)
	for i := start; i < len(state.Messages) && len(messages) < input.Limit; i++ {
		message := state.Messages[i]
		if !message.ExpiresAt.IsZero() && !message.ExpiresAt.After(now) {
			continue
		}
		// A broadcast from the waiting agent should not wake it up again.
		if message.From == input.Agent {
			continue
		}
		if message.To != "" && message.To != input.Agent {
			continue
		}
		if input.Area != "" && message.Area != "" && !AreasOverlap(input.Area, message.Area) {
			continue
		}
		messages = append(messages, message)
	}
	return messages
}
