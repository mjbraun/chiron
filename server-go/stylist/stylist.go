// Package stylist keeps the questions an app's members put to its
// stylist: a conversation about what to wear and buy, answered by a model
// that searches the web. A question is a turn; the app asks for its answer
// until the research is done.
package stylist

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	Working = "working"
	Done    = "done"
	Failed  = "failed"
)

var ErrNotFound = errors.New("no such turn")

// Turn is one question and what came of it.
type Turn struct {
	ID string `json:"id"`
	// User is who asked: an owner reads any turn, anyone else their own.
	User string `json:"user"`
	// Member is the household member the conversation is about.
	Member    string `json:"member"`
	Status    string `json:"status"`
	Text      string `json:"text,omitempty"`
	Error     string `json:"error,omitempty"`
	CreatedAt string `json:"created_at"`
}

// Message is one line of the conversation, the member's ("user") or the
// stylist's ("assistant").
type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// Store is one app's turns, a file each.
type Store struct {
	dir string
}

func Open(dir string) *Store {
	return &Store{dir: dir}
}

var idPattern = regexp.MustCompile(`^turn-[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

func (s *Store) path(id string) string {
	return filepath.Join(s.dir, id+".json")
}

// Create keeps a new turn, working.
func (s *Store) Create(user, member string) (*Turn, error) {
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	t := &Turn{
		ID:   "turn-" + now.Format("20060102-150405") + "-" + hex.EncodeToString(suffix),
		User: user, Member: member, Status: Working, CreatedAt: now.Format(time.RFC3339),
	}
	return t, s.Save(t)
}

func (s *Store) Save(t *Turn) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path(t.ID) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(t.ID))
}

func (s *Store) Get(id string) (*Turn, error) {
	if !idPattern.MatchString(id) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	var t Turn
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// Prompt is the conversation as the model reads it: the question alone
// when it is the first, otherwise every line in order under who said it.
// A conversation has only the member's and the stylist's lines and ends
// with the member's question.
func Prompt(messages []Message) (string, error) {
	if len(messages) == 0 {
		return "", errors.New("no question")
	}
	last := messages[len(messages)-1]
	if last.Role != "user" || strings.TrimSpace(last.Text) == "" {
		return "", errors.New("the conversation does not end with a question")
	}
	if len(messages) == 1 {
		return strings.TrimSpace(last.Text), nil
	}
	var b strings.Builder
	b.WriteString("The conversation so far, ending with the member's newest message. Answer that message.\n")
	for _, m := range messages {
		switch m.Role {
		case "user":
			b.WriteString("\nMember: ")
		case "assistant":
			b.WriteString("\nStylist: ")
		default:
			return "", fmt.Errorf("a line is %q's, neither the member's nor the stylist's", m.Role)
		}
		b.WriteString(strings.TrimSpace(m.Text))
		b.WriteString("\n")
	}
	return b.String(), nil
}
