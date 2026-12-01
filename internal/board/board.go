// Package board stores the small, shared coordination state used by AgentDock.
// It intentionally uses only the standard library so the server can be built
// as one static binary on Windows, macOS, and Linux.
package board

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	Version          = 1
	LeaseDuration    = 48 * time.Hour
	MessageRetention = 48 * time.Hour
	DefaultLockWait  = 3 * time.Second
	MaxTaskRunes     = 80
	MaxMessageRunes  = 400
)

var (
	ErrNotFound = errors.New("agent or message not found")
	ErrInvalid  = errors.New("invalid board input")
	errLockBusy = errors.New("board lock is busy")
)

// Entry is a renewable lease on a project area. One agent has one entry;
// claiming again updates that entry instead of creating a duplicate.
type Entry struct {
	ID        string    `json:"id"`
	Agent     string    `json:"agent"`
	Area      string    `json:"area"`
	Task      string    `json:"task"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updatedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Message struct {
	ID        string    `json:"id"`
	From      string    `json:"from"`
	To        string    `json:"to,omitempty"`
	Area      string    `json:"area,omitempty"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Board struct {
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	Entries   []Entry   `json:"entries,omitempty"`
	Messages  []Message `json:"messages,omitempty"`
}

type ClaimInput struct {
	Agent  string
	Area   string
	Task   string
	Status string
}

type MessageInput struct {
	From string
	To   string
	Area string
	Text string
}

type PruneResult struct {
	Entries  int `json:"entriesRemoved"`
	Messages int `json:"messagesRemoved"`
}

type ConflictError struct {
	Entries []Entry
}

func (e *ConflictError) Error() string {
	return "area is already claimed by another active agent"
}

// Store is safe for multiple processes. The lock is a small O_CREATE|O_EXCL
// file, which works on all supported platforms without cgo or a third-party
// locking library.
type Store struct {
	Path     string
	LockWait time.Duration
	Now      func() time.Time
	mu       sync.Mutex
}

func NewStore(path string) *Store {
	return &Store{Path: path, LockWait: DefaultLockWait, Now: time.Now}
}

func (s *Store) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

func (s *Store) lockPath() string {
	// Keep compatibility with the original ZeroIV board script when the
	// standard board.json path is selected.
	if filepath.Base(s.Path) == "board.json" {
		return filepath.Join(filepath.Dir(s.Path), "board.lock")
	}
	return s.Path + ".lock"
}

func (s *Store) Snapshot() (Board, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	unlock, err := s.acquireLock()
	if err != nil {
		return Board{}, err
	}
	defer unlock()

	b, err := s.load()
	if err != nil {
		return Board{}, err
	}
	removed := prune(&b, s.now())
	if removed.Entries > 0 || removed.Messages > 0 {
		if err := s.save(b); err != nil {
			return Board{}, err
		}
	}
	return b, nil
}

// View reads the board under the same lock writers use, without pruning or
// rewriting it. Callers that only inspect state use this so frequent polling
// does not turn every read into a write.
func (s *Store) View() (Board, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	unlock, err := s.acquireLock()
	if err != nil {
		return Board{}, err
	}
	defer unlock()

	return s.load()
}

func (s *Store) Claim(input ClaimInput) (Entry, error) {
	input.Agent = strings.TrimSpace(input.Agent)
	input.Area = cleanArea(input.Area)
	input.Task = strings.TrimSpace(input.Task)
	input.Status = strings.TrimSpace(input.Status)
	if input.Agent == "" || input.Area == "" || input.Task == "" {
		return Entry{}, fmt.Errorf("%w: agent, area, and task are required", ErrInvalid)
	}
	if utf8.RuneCountInString(input.Task) > MaxTaskRunes {
		return Entry{}, fmt.Errorf("%w: task is limited to %d characters", ErrInvalid, MaxTaskRunes)
	}
	if input.Status == "" {
		input.Status = "doing"
	}
	if input.Status != "doing" && input.Status != "blocked" && input.Status != "review" {
		return Entry{}, fmt.Errorf("%w: status must be doing, blocked, or review", ErrInvalid)
	}

	var result Entry
	err := s.update(func(b *Board, now time.Time) error {
		for _, entry := range b.Entries {
			if entry.Agent != input.Agent && AreasOverlap(entry.Area, input.Area) {
				return &ConflictError{Entries: []Entry{entry}}
			}
		}

		for i := range b.Entries {
			if b.Entries[i].Agent == input.Agent {
				b.Entries[i].Area = input.Area
				b.Entries[i].Task = input.Task
				b.Entries[i].Status = input.Status
				b.Entries[i].UpdatedAt = now
				b.Entries[i].ExpiresAt = now.Add(LeaseDuration)
				result = b.Entries[i]
				return nil
			}
		}

		result = Entry{
			ID:        newID(),
			Agent:     input.Agent,
			Area:      input.Area,
			Task:      input.Task,
			Status:    input.Status,
			UpdatedAt: now,
			ExpiresAt: now.Add(LeaseDuration),
		}
		b.Entries = append(b.Entries, result)
		return nil
	})
	return result, err
}

func (s *Store) Check(area string) ([]Entry, error) {
	area = cleanArea(area)
	if area == "" {
		return nil, fmt.Errorf("%w: area is required", ErrInvalid)
	}
	b, err := s.Snapshot()
	if err != nil {
		return nil, err
	}
	var conflicts []Entry
	for _, entry := range b.Entries {
		if AreasOverlap(entry.Area, area) {
			conflicts = append(conflicts, entry)
		}
	}
	return conflicts, nil
}

func (s *Store) Release(agent string) (bool, error) {
	agent = strings.TrimSpace(agent)
	if agent == "" {
		return false, fmt.Errorf("%w: agent is required", ErrInvalid)
	}
	removed := false
	err := s.update(func(b *Board, _ time.Time) error {
		kept := b.Entries[:0]
		for _, entry := range b.Entries {
			if entry.Agent == agent {
				removed = true
				continue
			}
			kept = append(kept, entry)
		}
		b.Entries = kept
		return nil
	})
	return removed, err
}

func (s *Store) Heartbeat(agent string) (Entry, error) {
	agent = strings.TrimSpace(agent)
	if agent == "" {
		return Entry{}, fmt.Errorf("%w: agent is required", ErrInvalid)
	}
	var result Entry
	err := s.update(func(b *Board, now time.Time) error {
		for i := range b.Entries {
			if b.Entries[i].Agent == agent {
				b.Entries[i].UpdatedAt = now
				b.Entries[i].ExpiresAt = now.Add(LeaseDuration)
				result = b.Entries[i]
				return nil
			}
		}
		return ErrNotFound
	})
	return result, err
}

func (s *Store) SendMessage(input MessageInput) (Message, error) {
	input.From = strings.TrimSpace(input.From)
	input.To = strings.TrimSpace(input.To)
	input.Area = cleanArea(input.Area)
	input.Text = strings.TrimSpace(input.Text)
	if input.From == "" || input.Text == "" {
		return Message{}, fmt.Errorf("%w: from and text are required", ErrInvalid)
	}
	if utf8.RuneCountInString(input.Text) > MaxMessageRunes {
		return Message{}, fmt.Errorf("%w: message is limited to %d characters", ErrInvalid, MaxMessageRunes)
	}
	now := s.now()
	message := Message{ID: newID(), From: input.From, To: input.To, Area: input.Area, Text: input.Text, CreatedAt: now, ExpiresAt: now.Add(MessageRetention)}
	err := s.update(func(b *Board, _ time.Time) error {
		b.Messages = append(b.Messages, message)
		return nil
	})
	return message, err
}

func (s *Store) Inbox(agent, area string, limit int) ([]Message, error) {
	agent = strings.TrimSpace(agent)
	area = cleanArea(area)
	if agent == "" {
		return nil, fmt.Errorf("%w: agent is required", ErrInvalid)
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	b, err := s.Snapshot()
	if err != nil {
		return nil, err
	}
	result := make([]Message, 0, limit)
	for i := len(b.Messages) - 1; i >= 0 && len(result) < limit; i-- {
		message := b.Messages[i]
		if message.To != "" && message.To != agent {
			continue
		}
		if area != "" && message.Area != "" && !AreasOverlap(area, message.Area) {
			continue
		}
		result = append(result, message)
	}
	return result, nil
}

func (s *Store) Prune() (PruneResult, error) {
	var result PruneResult
	err := s.update(func(b *Board, now time.Time) error {
		result = prune(b, now)
		return nil
	})
	return result, err
}

func (s *Store) update(fn func(*Board, time.Time) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	unlock, err := s.acquireLock()
	if err != nil {
		return err
	}
	defer unlock()

	b, err := s.load()
	if err != nil {
		return err
	}
	now := s.now()
	removed := prune(&b, now)
	err = fn(&b, now)
	if err != nil {
		if removed.Entries > 0 || removed.Messages > 0 {
			if saveErr := s.save(b); saveErr != nil {
				return fmt.Errorf("%w (also failed to persist expiry cleanup: %v)", err, saveErr)
			}
		}
		return err
	}
	return s.save(b)
}

func (s *Store) load() (Board, error) {
	raw, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Board{Version: Version, Entries: []Entry{}, Messages: []Message{}}, nil
	}
	if err != nil {
		return Board{}, err
	}
	var b Board
	if err := json.Unmarshal(raw, &b); err != nil {
		return Board{}, fmt.Errorf("decode board: %w", err)
	}
	if b.Version == 0 {
		b.Version = Version
	}
	if b.Version != Version {
		return Board{}, fmt.Errorf("unsupported board version %d", b.Version)
	}
	if b.Entries == nil {
		b.Entries = []Entry{}
	}
	if b.Messages == nil {
		b.Messages = []Message{}
	}
	for i := range b.Entries {
		if b.Entries[i].ExpiresAt.IsZero() && !b.Entries[i].UpdatedAt.IsZero() {
			b.Entries[i].ExpiresAt = b.Entries[i].UpdatedAt.Add(LeaseDuration)
		}
	}
	return b, nil
}

func (s *Store) save(b Board) error {
	b.Version = Version
	b.UpdatedAt = s.now()
	if err := os.MkdirAll(filepath.Dir(s.Path), 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".agentdock-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	encoder := json.NewEncoder(tmp)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// os.Rename replaces the destination on Windows as well as Unix. The
	// temporary file lives in the same directory, so the replacement never
	// crosses a filesystem boundary.
	return os.Rename(tmpName, s.Path)
}

func (s *Store) acquireLock() (func(), error) {
	if err := os.MkdirAll(filepath.Dir(s.lockPath()), 0755); err != nil {
		return nil, err
	}
	wait := s.LockWait
	if wait <= 0 {
		wait = DefaultLockWait
	}
	deadline := time.Now().Add(wait)
	for {
		file, err := openLock(s.lockPath())
		if err == nil {
			_ = file.Truncate(0)
			_, _ = file.Seek(0, 0)
			_, _ = file.WriteString(fmt.Sprintf("pid=%d\ncreated=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339Nano)))
			return func() { _ = file.Close() }, nil
		}
		if !errors.Is(err, errLockBusy) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("board lock is busy: %s", s.lockPath())
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func prune(b *Board, now time.Time) PruneResult {
	result := PruneResult{}
	entries := b.Entries[:0]
	for _, entry := range b.Entries {
		if !entry.ExpiresAt.IsZero() && !entry.ExpiresAt.After(now) {
			result.Entries++
			continue
		}
		entries = append(entries, entry)
	}
	b.Entries = entries
	messages := b.Messages[:0]
	for _, message := range b.Messages {
		if !message.ExpiresAt.IsZero() && !message.ExpiresAt.After(now) {
			result.Messages++
			continue
		}
		messages = append(messages, message)
	}
	b.Messages = messages
	return result
}

func AreasOverlap(left, right string) bool {
	left = cleanArea(left)
	right = cleanArea(right)
	if left == "" || right == "" {
		return false
	}
	return left == right || strings.HasPrefix(left, right+"/") || strings.HasPrefix(right, left+"/")
}

func cleanArea(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	value = strings.Trim(value, "/")
	for strings.Contains(value, "//") {
		value = strings.ReplaceAll(value, "//", "/")
	}
	return value
}

func newID() string {
	var bytes [6]byte
	if _, err := rand.Read(bytes[:]); err == nil {
		return hex.EncodeToString(bytes[:])
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}
