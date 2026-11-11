package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mjbraun/chiron/server/corpus"
	"github.com/mjbraun/chiron/server/primer"
)

// A primer's text, or one chapter of a built book, can be replaced by a
// revised markdown under the same id: the chapter's canon.md is the
// text, kept as a version beside the learner's state. A primer is read
// verbatim, so the revision is what the reader sees; a built book's
// chapter is authored from its canon, so the revision is what the next
// authoring writes from. Either way the unit's marks are stamped with
// the text they were anchored to, and the device finds their words
// again. Books imported as files are replaced whole (replace.go).

// TextVersions counts the copies a subject's text has been: 1 as
// written, one more for each chapter replaced, with the copies replaced.
type TextVersions struct {
	Version  int       `json:"version"`
	Versions []Version `json:"versions,omitempty"`
}

const maxUnitTextBytes = 4 << 20

func textVersionsPath(sub *Subject) string { return filepath.Join(sub.StateDir, "text-version.json") }

func readTextVersions(sub *Subject) TextVersions {
	var tv TextVersions
	if data, err := os.ReadFile(textVersionsPath(sub)); err == nil {
		json.Unmarshal(data, &tv)
	}
	if tv.Version == 0 {
		tv.Version = 1
	}
	return tv
}

func writeTextVersions(sub *Subject, tv TextVersions) error {
	data, err := json.MarshalIndent(tv, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(textVersionsPath(sub), data, 0o644)
}

// canonPath is where a unit's text is, whatever its slug.
func canonPath(sub *Subject, unit string) (string, error) {
	if _, ok := sub.Corpus.Units[unit]; !ok {
		return "", os.ErrNotExist
	}
	matches, _ := filepath.Glob(filepath.Join(sub.Corpus.Dir, "units", unit+"-*", "canon.md"))
	if len(matches) != 1 {
		return "", fmt.Errorf("unit %s: %d canon files", unit, len(matches))
	}
	return matches[0], nil
}

func (s *Server) unitText(w http.ResponseWriter, r *http.Request) (*Subject, string, string, bool) {
	sub, ok := s.subject(r.PathValue("subject"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown subject %q", r.PathValue("subject"))
		return nil, "", "", false
	}
	unit := r.PathValue("unit")
	path, err := canonPath(sub, unit)
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "no chapter %q", unit)
		return nil, "", "", false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "%v", err)
		return nil, "", "", false
	}
	return sub, unit, path, true
}

func (s *Server) handleUnitTextGet(w http.ResponseWriter, r *http.Request) {
	_, _, path, ok := s.unitText(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	http.ServeFile(w, r, path)
}

func (s *Server) handleUnitTextPut(w http.ResponseWriter, r *http.Request) {
	sub, unit, path, ok := s.unitText(w, r)
	if !ok {
		return
	}
	if sub.Kind == KindReading || sub.Kind == KindFeed {
		writeError(w, http.StatusUnprocessableEntity, "a book imported as a file is replaced whole, with a file")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxUnitTextBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read body: %v", err)
		return
	}
	if len(data) > maxUnitTextBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "a chapter is at most %d MB", maxUnitTextBytes>>20)
		return
	}
	if strings.TrimSpace(string(data)) == "" {
		writeError(w, http.StatusUnprocessableEntity, "the revision is empty")
		return
	}
	old, err := os.ReadFile(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read the chapter: %v", err)
		return
	}
	stat, _ := os.Stat(path)

	annotationsMu.Lock()
	defer annotationsMu.Unlock()
	tv := readTextVersions(sub)
	version := filepath.Join(sub.StateDir, "versions", unit, strconv.Itoa(tv.Version))
	if err := os.MkdirAll(version, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "keep the old copy: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(version, "canon.md"), old, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, "keep the old copy: %v", err)
		return
	}

	// The revision goes in, and the corpus is read again through it: a
	// revision the corpus cannot read leaves the old text as it was.
	write := func(text []byte) error {
		if sub.Kind == KindPrimer && sub.Primer != nil {
			return primer.WriteDoc(s.primersRoot(), sub.ID, sub.Primer.Title, string(text))
		}
		return os.WriteFile(path, text, 0o644)
	}
	if err := write(data); err != nil {
		writeError(w, http.StatusInternalServerError, "write the chapter: %v", err)
		return
	}
	c, err := corpus.Load(sub.Corpus.Dir)
	if err != nil {
		write(old)
		os.RemoveAll(version)
		writeError(w, http.StatusUnprocessableEntity, "the revision does not read as a chapter: %v", err)
		return
	}
	s.mu.Lock()
	sub.Corpus = c
	s.mu.Unlock()
	// The chapter built from the old text, and its rendered pages.
	os.Remove(chapterPath(sub, unit))
	os.RemoveAll(filepath.Join(sub.StateDir, "pages"))
	os.Remove(authorCachePath(sub.ID, unit))

	// The unit's marks were anchored to the old text; the ink stays with it.
	if a, err := readAnnotations(sub, unit); err == nil {
		kept, _ := json.Marshal(a)
		os.WriteFile(filepath.Join(version, "annotations.json"), kept, 0o644)
		a.Version++
		a.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		a.TextVersion = tv.Version
		a.InkB64 = ""
		if err := writeAnnotations(sub, unit, a); err != nil {
			writeError(w, http.StatusInternalServerError, "move the marks: %v", err)
			return
		}
	}

	at := time.Now().UTC()
	if stat != nil {
		at = stat.ModTime().UTC()
	}
	tv.Versions = append(tv.Versions, Version{N: tv.Version, At: at.Format(time.RFC3339), Size: int64(len(old)), Unit: unit})
	tv.Version++
	if err := writeTextVersions(sub, tv); err != nil {
		writeError(w, http.StatusInternalServerError, "keep the versions: %v", err)
		return
	}
	s.markActive(sub.ID)
	writeJSON(w, http.StatusOK, map[string]any{"subject": sub.ID, "unit": unit, "version": tv.Version, "versions": tv.Versions})
}
