package writing

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kinds of note: what the writer works from, the material behind the
// piece, another draft of it, and a review someone gave.
const (
	NoteNotes  = "notes"
	NoteSource = "source"
	NoteDraft  = "draft"
	NoteReview = "review"
)

var noteKinds = map[string]bool{NoteNotes: true, NoteSource: true, NoteDraft: true, NoteReview: true}

// A Note is kept beside a piece's draft: beats, an outline, research, a
// source, another draft, a review.
type Note struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Text    string `json:"text,omitempty"`
	Size    int    `json:"size"`
	AddedAt string `json:"added_at"`
}

// MaxNoteBytes bounds one note: a long draft or a source's full text.
const MaxNoteBytes = 2 << 20

var noteOK = regexp.MustCompile(`^note-[0-9a-f]{12}$`)

func (s *Store) notePath(id, note string) string {
	return filepath.Join(s.dir(id), "notes", note+".json")
}

func (s *Store) AddNote(id string, n Note) (*Note, error) {
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	n.Title = strings.TrimSpace(n.Title)
	if n.Kind == "" {
		n.Kind = NoteNotes
	}
	switch {
	case n.Title == "":
		return nil, errors.New("a note needs a title")
	case strings.TrimSpace(n.Text) == "":
		return nil, errors.New("a note needs text")
	case !noteKinds[n.Kind]:
		return nil, errors.New("a note is notes, source, draft or review")
	case len(n.Text) > MaxNoteBytes:
		return nil, errors.New("a note is at most 2 MB")
	}
	var raw [6]byte
	rand.Read(raw[:])
	n.ID = "note-" + hex.EncodeToString(raw[:])
	n.Size = len(n.Text)
	// To the nanosecond: notes added together keep the order they came in.
	n.AddedAt = time.Now().UTC().Format(time.RFC3339Nano)
	s.mu.Lock()
	defer s.mu.Unlock()
	return &n, writeJSON(s.notePath(id, n.ID), n)
}

// Notes lists a piece's notes, oldest first, without their text.
func (s *Store) Notes(id string) []Note {
	if !ValidID(id) {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(s.dir(id), "notes", "*.json"))
	var out []Note
	for _, f := range files {
		var n Note
		if readJSON(f, &n) == nil {
			n.Text = ""
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AddedAt != out[j].AddedAt {
			return out[i].AddedAt < out[j].AddedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// NotesWithText is every note of a piece with its text, oldest first.
func (s *Store) NotesWithText(id string) []Note {
	var out []Note
	for _, n := range s.Notes(id) {
		if full, err := s.Note(id, n.ID); err == nil {
			out = append(out, *full)
		}
	}
	return out
}

func (s *Store) Note(id, note string) (*Note, error) {
	if !ValidID(id) || !noteOK.MatchString(note) {
		return nil, ErrNotFound
	}
	var n Note
	if err := readJSON(s.notePath(id, note), &n); err != nil {
		return nil, ErrNotFound
	}
	return &n, nil
}

func (s *Store) DeleteNote(id, note string) error {
	if _, err := s.Note(id, note); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return removeFile(s.notePath(id, note))
}

// ReviewFindings turns a review pasted in as text into findings, without
// a model: each comment (a top-level bullet, or a paragraph) is kept in
// the reviewer's words and pinned to the first phrase it quotes that the
// draft holds, or to the piece as a whole. A heading on its own line is
// not a comment.
func ReviewFindings(draft, review string) []Finding {
	return PinComments(draft, ReviewComments(review), nil)
}

// A Pin is where a comment points in the draft, and any fix the comment
// itself states.
type Pin struct {
	Quote string
	Fixes []Fix
}

// PinComments makes findings of a review's comments, in the reviewer's
// words. A comment is pinned to the quote given for it by number (from
// one) when the draft holds that quote, with the fixes the comment
// states; otherwise to the first phrase it
// quotes that the draft holds, or the opening of the line its heading
// named, or the piece as a whole.
func PinComments(draft string, comments []Comment, pins map[int]Pin) []Finding {
	norm := strings.ToLower(normalize(draft).s)
	var raw []RawFinding
	for i, c := range comments {
		q := ""
		var fixes []Fix
		if given := normQuote(pins[i+1].Quote); given != "" && strings.Contains(norm, strings.ToLower(given)) {
			q = pins[i+1].Quote
			// A fix is the reviewer's, stated in the comment, or none.
			fixes = CheckFixes(q, pins[i+1].Fixes, c.Text)
		}
		if q == "" {
			q = pin(draft, c.Text)
		}
		if q == "" && c.Line > 0 {
			q = lineOpening(draft, c.Line)
		}
		raw = append(raw, RawFinding{Quote: q, Problem: c.Text, Fixes: fixes})
	}
	found, _ := Anchor(draft, raw)
	return found
}

// A Comment is one remark of a review, in the reviewer's words, with the
// line of the draft its heading named (0 for none).
type Comment struct {
	Text string
	Line int
}

var lineHeading = regexp.MustCompile(`(?i)^lines? (\d+)`)

// ReviewComments splits a review into its comments: each top-level bullet
// or paragraph. Headings are not comments, but a "Line N" heading is
// remembered for the comments under it.
func ReviewComments(review string) []Comment {
	var out []Comment
	var cur []string
	line := 0
	flush := func() {
		if len(cur) == 0 {
			return
		}
		text := strings.Join(cur, "\n")
		cur = nil
		if heading(text) {
			line = 0
			if m := lineHeading.FindStringSubmatch(text); m != nil {
				line, _ = strconv.Atoi(m[1])
			}
			return
		}
		if strings.EqualFold(strings.TrimSpace(text), "no errors.") {
			return
		}
		out = append(out, Comment{Text: text, Line: line})
	}
	for _, line := range strings.Split(review, "\n") {
		body := strings.TrimSpace(line)
		if body == "" {
			flush()
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if b, ok := bulleted(body); ok && indent == 0 {
			flush()
			cur = []string{b}
			continue
		}
		cur = append(cur, body)
	}
	flush()
	return out
}

func bulleted(s string) (string, bool) {
	for _, p := range []string{"- ", "* ", "• "} {
		if strings.HasPrefix(s, p) {
			return strings.TrimSpace(s[len(p):]), true
		}
	}
	return s, false
}

// lineOpening is the first sentence of the draft's nth line, counting
// from one.
func lineOpening(draft string, n int) string {
	lines := strings.Split(draft, "\n")
	if n < 1 || n > len(lines) {
		return ""
	}
	l := strings.TrimSpace(lines[n-1])
	if i := strings.IndexAny(l, ".!?"); i >= 0 {
		l = l[:i+1]
	}
	return l
}

// heading: one short line that ends without a sentence's punctuation.
func heading(text string) bool {
	if strings.Contains(text, "\n") || len(text) > 60 {
		return false
	}
	return !strings.ContainsAny(text[len(text)-1:], ".!?:)\"”")
}

// pin is the first phrase a comment quotes that the draft holds, as the
// draft spells it; matching ignores case, whitespace and curly quotes.
func pin(draft, comment string) string {
	norm := normalize(draft)
	lower := strings.ToLower(norm.s)
	if len(lower) != len(norm.s) {
		lower = norm.s
	}
	for _, m := range quoted.FindAllStringSubmatch(comment, -1) {
		q := strings.ToLower(normQuote(m[1] + m[2]))
		if q == "" {
			continue
		}
		if i := strings.Index(lower, q); i >= 0 {
			return draft[norm.start[i]:norm.end[i+len(q)-1]]
		}
	}
	return ""
}
