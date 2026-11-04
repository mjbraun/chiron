// Package writing is Chiron's writing side: pieces the writer drafts, the
// revisions kept of them, and the copyediting passes run over them. The
// model in a pass flags mechanical problems and never supplies wording;
// the writer writes every word.
package writing

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// A Piece is one thing the writer is writing.
type Piece struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
	// Prompt is the piece's own: its audience and what it must land.
	Prompt    string `json:"prompt"`
	Version   int    `json:"version"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// A Change is what a save carries: the version it was made from and the
// fields it sets.
type Change struct {
	BaseVersion int     `json:"base_version"`
	Text        *string `json:"text,omitempty"`
	Title       *string `json:"title,omitempty"`
	Prompt      *string `json:"prompt,omitempty"`
}

// A Revision is the text as it was: kept when a pass reads it, or when
// the writer marks a major revision.
type Revision struct {
	N       int    `json:"n"`
	At      string `json:"at"`
	Version int    `json:"version"`
	Major   bool   `json:"major,omitempty"`
	Note    string `json:"note,omitempty"`
	Text    string `json:"text,omitempty"`
}

const (
	RunRunning = "running"
	RunDone    = "done"
	RunFailed  = "failed"
)

// A Run is one pass over one revision.
type Run struct {
	ID         string    `json:"id"`
	Pass       string    `json:"pass"`
	PassName   string    `json:"pass_name"`
	Revision   int       `json:"revision"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	StartedAt  string    `json:"started_at"`
	FinishedAt string    `json:"finished_at,omitempty"`
	Findings   []Finding `json:"findings"`
	// Dropped counts findings whose words the draft does not hold.
	Dropped int `json:"dropped,omitempty"`
	// Generated is who answered and when, as every model call records it.
	Generated any `json:"generated,omitempty"`
	// Source is "review" for a review someone gave, pasted in; a pass
	// leaves it empty. Note is the note that keeps the review whole.
	Source string `json:"source,omitempty"`
	Note   string `json:"note,omitempty"`
}

// A Finding is one problem a pass flagged, anchored by the words it is
// about: the Occurrence-th time Quote appears in the text, from zero. A
// finding about the whole piece quotes nothing.
type Finding struct {
	ID         string `json:"id"`
	Quote      string `json:"quote"`
	Occurrence int    `json:"occurrence"`
	Problem    string `json:"problem"`
	Dismissed  bool   `json:"dismissed,omitempty"`
	// Fixes the writer can apply with a tap: small, mechanical, within
	// the quoted words.
	Fixes []Fix `json:"fixes,omitempty"`
	// Thread is the writer's answers to the finding and the editor's
	// replies, oldest first; Withdrawn when the editor took it back.
	Thread    []Reply `json:"thread,omitempty"`
	Withdrawn bool    `json:"withdrawn,omitempty"`
}

const (
	ReplyWriter = "writer"
	ReplyEditor = "editor"

	VerdictStands    = "stands"
	VerdictWithdrawn = "withdrawn"
	VerdictNarrowed  = "narrowed"
)

// A Reply is one turn of a finding's thread. The editor's carries its
// verdict on the finding.
type Reply struct {
	Who     string `json:"who"`
	Text    string `json:"text"`
	At      string `json:"at"`
	Verdict string `json:"verdict,omitempty"`
}

// A Ruling is what the writer said about a finding, and what came of it:
// passes after are told, so they do not raise it again.
type Ruling struct {
	Pass    string `json:"pass"`
	Quote   string `json:"quote"`
	Problem string `json:"problem"`
	Said    string `json:"said"`
	Verdict string `json:"verdict"`
}

var (
	ErrConflict = errors.New("the piece changed since that version")
	ErrNotFound = errors.New("no such piece")
)

var idOK = regexp.MustCompile(`^piece-[0-9a-f]{8}$`)
var runOK = regexp.MustCompile(`^run-[0-9a-z-]+$`)

// ValidID reports whether id names a piece.
func ValidID(id string) bool { return idOK.MatchString(id) }

// A Store keeps pieces under Dir, one directory each.
type Store struct {
	Dir string
	mu  sync.Mutex
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func (s *Store) dir(id string) string { return filepath.Join(s.Dir, id) }

func (s *Store) piecePath(id string) string { return filepath.Join(s.dir(id), "piece.json") }

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func (s *Store) Create(title string) (*Piece, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, errors.New("a piece needs a title")
	}
	var raw [4]byte
	rand.Read(raw[:])
	at := now()
	p := &Piece{ID: "piece-" + hex.EncodeToString(raw[:]), Title: title, Version: 1, CreatedAt: at, UpdatedAt: at}
	s.mu.Lock()
	defer s.mu.Unlock()
	return p, writeJSON(s.piecePath(p.ID), p)
}

func (s *Store) Get(id string) (*Piece, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	var p Piece
	if err := readJSON(s.piecePath(id), &p); err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &p, nil
}

// List is every piece, oldest first.
func (s *Store) List() []*Piece {
	entries, _ := os.ReadDir(s.Dir)
	var out []*Piece
	for _, e := range entries {
		if p, err := s.Get(e.Name()); err == nil {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out
}

// Update applies a change made from BaseVersion. A change made from an
// older version is refused with ErrConflict and the server's copy.
func (s *Store) Update(id string, c Change) (*Piece, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if c.BaseVersion != p.Version {
		return p, ErrConflict
	}
	if c.Text != nil {
		p.Text = *c.Text
	}
	if c.Title != nil {
		if t := strings.TrimSpace(*c.Title); t != "" {
			p.Title = t
		}
	}
	if c.Prompt != nil {
		p.Prompt = *c.Prompt
	}
	p.Version++
	p.UpdatedAt = now()
	return p, writeJSON(s.piecePath(id), p)
}

func (s *Store) Delete(id string) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(s.dir(id)); err != nil {
		return ErrNotFound
	}
	return os.RemoveAll(s.dir(id))
}

func (s *Store) revisionPath(id string, n int) string {
	return filepath.Join(s.dir(id), "revisions", fmt.Sprintf("%04d.json", n))
}

// Keep keeps the current text as a revision. Text the latest revision
// already holds is that revision; marking it major names it.
func (s *Store) Keep(id, note string, major bool) (*Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	revs := s.revisions(id)
	if n := len(revs); n > 0 {
		last, err := s.revision(id, revs[n-1].N)
		if err == nil && last.Text == p.Text {
			if major {
				last.Major = true
				if note != "" {
					last.Note = note
				}
				return last, writeJSON(s.revisionPath(id, last.N), last)
			}
			return last, nil
		}
	}
	r := &Revision{N: len(revs) + 1, At: now(), Version: p.Version, Major: major, Note: note, Text: p.Text}
	return r, writeJSON(s.revisionPath(id, r.N), r)
}

// Revisions lists the revisions kept, oldest first, without their text.
func (s *Store) Revisions(id string) []Revision {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisions(id)
}

func (s *Store) revisions(id string) []Revision {
	files, _ := filepath.Glob(filepath.Join(s.dir(id), "revisions", "*.json"))
	sort.Strings(files)
	var out []Revision
	for _, f := range files {
		var r Revision
		if readJSON(f, &r) == nil {
			r.Text = ""
			out = append(out, r)
		}
	}
	return out
}

func (s *Store) Revision(id string, n int) (*Revision, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision(id, n)
}

func (s *Store) revision(id string, n int) (*Revision, error) {
	var r Revision
	if err := readJSON(s.revisionPath(id, n), &r); err != nil {
		return nil, ErrNotFound
	}
	return &r, nil
}

func (s *Store) runPath(id, run string) string {
	return filepath.Join(s.dir(id), "runs", run+".json")
}

// SaveRun keeps a run, giving a new one its id.
func (s *Store) SaveRun(id string, r *Run) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ID == "" {
		var raw [3]byte
		rand.Read(raw[:])
		r.ID = "run-" + time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(raw[:])
	}
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	return writeJSON(s.runPath(id, r.ID), r)
}

func (s *Store) Run(id, run string) (*Run, error) {
	if !ValidID(id) || !runOK.MatchString(run) {
		return nil, ErrNotFound
	}
	var r Run
	if err := readJSON(s.runPath(id, run), &r); err != nil {
		return nil, ErrNotFound
	}
	return &r, nil
}

// Runs lists a piece's runs, newest first.
func (s *Store) Runs(id string) []Run {
	files, _ := filepath.Glob(filepath.Join(s.dir(id), "runs", "*.json"))
	var out []Run
	for _, f := range files {
		var r Run
		if readJSON(f, &r) == nil {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt > out[j].StartedAt
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// SetDismissed dismisses a finding, or brings it back.
func (s *Store) SetDismissed(id, run, finding string, dismissed bool) (*Run, error) {
	r, err := s.Run(id, run)
	if err != nil {
		return nil, err
	}
	for i := range r.Findings {
		if r.Findings[i].ID == finding {
			r.Findings[i].Dismissed = dismissed
			return r, s.SaveRun(id, r)
		}
	}
	return nil, fmt.Errorf("no finding %q in %s", finding, run)
}

func removeFile(path string) error { return os.Remove(path) }

// DeleteRun forgets a run. A run still going is saved again when it
// finishes, so it is a finished run that is deleted.
func (s *Store) DeleteRun(id, run string) error {
	if _, err := s.Run(id, run); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return removeFile(s.runPath(id, run))
}

// AddReplies adds turns to a finding's thread. An editor's withdrawal
// marks the finding withdrawn; a later verdict that it stands undoes that.
func (s *Store) AddReplies(id, run, finding string, replies ...Reply) (*Run, error) {
	r, err := s.Run(id, run)
	if err != nil {
		return nil, err
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		if f.ID != finding {
			continue
		}
		for _, rep := range replies {
			if rep.At == "" {
				rep.At = now()
			}
			f.Thread = append(f.Thread, rep)
			if rep.Who == ReplyEditor && rep.Verdict != "" {
				f.Withdrawn = rep.Verdict == VerdictWithdrawn
			}
		}
		return r, s.SaveRun(id, r)
	}
	return nil, fmt.Errorf("no finding %q in %s", finding, run)
}

// Rulings are the findings, across a piece's runs, that the writer has
// answered: what they said last, and the editor's last verdict.
func (s *Store) Rulings(id string) []Ruling {
	var out []Ruling
	for _, r := range s.Runs(id) {
		for _, f := range r.Findings {
			ru := Ruling{Pass: r.PassName, Quote: f.Quote, Problem: f.Problem, Verdict: VerdictStands}
			for _, t := range f.Thread {
				switch {
				case t.Who == ReplyWriter:
					ru.Said = t.Text
				case t.Verdict != "":
					ru.Verdict = t.Verdict
				}
			}
			if ru.Said != "" {
				out = append(out, ru)
			}
		}
	}
	return out
}
