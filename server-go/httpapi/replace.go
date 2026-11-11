package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mjbraun/chiron/server/sources"
)

// A document on the shelf is replaced by a revised copy under the same
// id, so the shelf, the place in it and what the reader added stay with
// it. The copy replaced is kept whole as a version under versions/<n>/
// beside the document. For a PDF the device says where each old page
// went, and the ink follows; for a book or a page the reader's marks
// follow their chapters, and the device finds their words again in the
// new text. Ink on a chapter stays with the version it was drawn on: it
// is a drawing in the page's coordinates, which the new text does not
// share.

// A Version is a copy that was replaced: when it became the current one,
// and how big it was.
type Version struct {
	N        int    `json:"n"`
	At       string `json:"at"`
	Size     int64  `json:"size"`
	Pages    int    `json:"pages,omitempty"`
	Chapters int    `json:"chapters,omitempty"`
	// Unit names the chapter, for a version of one chapter of a book or
	// a primer's text.
	Unit string `json:"unit,omitempty"`
}

// currentSince is when the current copy became the current one.
func currentSince(importedAt, replacedAt string) string {
	if replacedAt != "" {
		return replacedAt
	}
	return importedAt
}

// parsePageMap reads "0,2,-1": the new page of each old page, -1 for a
// page that is gone. Empty means the pages are where they were.
func parsePageMap(s string) ([]int, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < -1 {
			return nil, fmt.Errorf("page map entry %q", f)
		}
		out = append(out, n)
	}
	return out, nil
}

// mapPage is where an old page is in the new copy, -1 if gone.
func mapPage(m []int, page int) int {
	if m == nil {
		return page
	}
	if page < 0 || page >= len(m) {
		return -1
	}
	return m[page]
}

// placeAfter is the page to read on in the new copy: where the page the
// reader was on went, or failing that where the nearest page before it
// went, so reading goes on from just before what changed.
func placeAfter(m []int, page int) int {
	if to := mapPage(m, page); to >= 0 {
		return to
	}
	for p := page - 1; p >= 0; p-- {
		if to := mapPage(m, p); to >= 0 {
			return to
		}
	}
	for p := page + 1; p < len(m); p++ {
		if to := mapPage(m, p); to >= 0 {
			return to
		}
	}
	return 0
}

func (s *Server) handleDocumentReplace(w http.ResponseWriter, r *http.Request) {
	d, ok := s.document(w, r)
	if !ok {
		return
	}
	pages, _ := strconv.Atoi(r.URL.Query().Get("pages"))
	pageMap, err := parsePageMap(r.URL.Query().Get("map"))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxDocumentBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read body: %v", err)
		return
	}
	if len(data) > maxDocumentBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "documents are at most %d MB", maxDocumentBytes>>20)
		return
	}
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		writeError(w, http.StatusUnprocessableEntity, "not a PDF")
		return
	}

	annotationsMu.Lock()
	defer annotationsMu.Unlock()
	dir := filepath.Dir(s.documentPath(d.ID))
	version := filepath.Join(dir, "versions", strconv.Itoa(d.Version))
	inkDir := filepath.Join(dir, "ink")
	// The copy replaced goes whole into its version: the file, its
	// record and every page's ink.
	if err := os.MkdirAll(version, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "keep the old copy: %v", err)
		return
	}
	record, _ := json.Marshal(d)
	if err := os.WriteFile(filepath.Join(version, "document.json"), record, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, "keep the old copy: %v", err)
		return
	}
	if err := os.Rename(s.documentFile(d.ID), filepath.Join(version, d.ID+".pdf")); err != nil {
		writeError(w, http.StatusInternalServerError, "keep the old copy: %v", err)
		return
	}
	old := readPageInks(inkDir)
	if len(old) > 0 {
		if err := os.Rename(inkDir, filepath.Join(version, "ink")); err != nil {
			writeError(w, http.StatusInternalServerError, "keep the old copy: %v", err)
			return
		}
	}

	if err := os.WriteFile(s.documentFile(d.ID), data, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, "keep document: %v", err)
		return
	}
	// The ink follows its pages; ink on a page that is gone stays with
	// the version.
	carried, detached := 0, 0
	for page, ink := range old {
		to := mapPage(pageMap, page)
		if to < 0 || (pages > 0 && to >= pages) {
			detached++
			continue
		}
		if err := writePageInk(s.inkPath(d.ID, to), ink); err != nil {
			writeError(w, http.StatusInternalServerError, "keep ink: %v", err)
			return
		}
		carried++
	}
	d.Versions = append(d.Versions, Version{N: d.Version, At: currentSince(d.ImportedAt, d.ReplacedAt), Size: d.Size, Pages: d.Pages})
	d.Version++
	d.ReplacedAt = time.Now().UTC().Format(time.RFC3339)
	d.Pages, d.Size = pages, int64(len(data))
	d.Page = placeAfter(pageMap, d.Page)
	if err := s.writeDocument(d); err != nil {
		writeError(w, http.StatusInternalServerError, "keep document: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"document": d,
		"ink":      map[string]int{"carried": carried, "detached": detached},
	})
}

// readingStaging is where a revised copy is laid out before it takes the
// live one's place, as a root holding <id>/corpus, <id>/assets and the
// file: the live copy is untouched until the revision is known to open.
func readingStaging(root, id string) string { return filepath.Join(readingDir(root, id), "staging") }

func (s *Server) replaceable(w http.ResponseWriter, id string) (*Reading, bool) {
	meta, err := readReadingMeta(s.readingsRoot(), id)
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "no imported book %q", id)
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read the book: %v", err)
		return nil, false
	}
	return meta, true
}

func (s *Server) handleReadingReplace(w http.ResponseWriter, r *http.Request) {
	meta, ok := s.replaceable(w, r.PathValue("id"))
	if !ok {
		return
	}
	if meta.Feed {
		writeError(w, http.StatusUnprocessableEntity, "a blog followed is refreshed, not replaced")
		return
	}
	if meta.URL != "" {
		writeError(w, http.StatusUnprocessableEntity, "a page is fetched again, not uploaded")
		return
	}
	root := s.readingsRoot()
	staging := readingStaging(root, meta.ID)
	os.RemoveAll(staging)
	if err := os.MkdirAll(readingDir(staging, meta.ID), 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "keep the book: %v", err)
		return
	}
	file := filepath.Join(readingDir(staging, meta.ID), "book.epub")
	f, err := os.Create(file)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "keep the book: %v", err)
		return
	}
	size, err := io.Copy(f, io.LimitReader(r.Body, maxReadingBytes+1))
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.RemoveAll(staging)
		writeError(w, http.StatusBadRequest, "read body: %v", err)
		return
	}
	if size > maxReadingBytes {
		os.RemoveAll(staging)
		writeError(w, http.StatusRequestEntityTooLarge, "books are at most %d MB", maxReadingBytes>>20)
		return
	}
	_, chapters, err := sources.EPUBBook(file)
	if err != nil {
		os.RemoveAll(staging)
		writeError(w, http.StatusUnprocessableEntity, "this is not a book the reader can open: %v", err)
		return
	}
	pictures, err := storeReadingAssets(staging, meta.ID, file, chapters)
	if err != nil {
		log.Printf("replaced book %s: pictures: %v", meta.ID, err)
	}
	chapters = withAssetPaths(chapters, pictures)
	if err := writeReadingCorpus(readingCorpus(staging, meta.ID), meta.Title, chapters); err != nil {
		os.RemoveAll(staging)
		writeError(w, http.StatusUnprocessableEntity, "lay the book out: %v", err)
		return
	}
	s.finishReplace(w, meta, size, len(readingUnits(chapters)))
}

func (s *Server) handleReadingRefetch(w http.ResponseWriter, r *http.Request) {
	meta, ok := s.replaceable(w, r.PathValue("id"))
	if !ok {
		return
	}
	if meta.Feed || meta.URL == "" {
		writeError(w, http.StatusUnprocessableEntity, "only a page is fetched again")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), pageFetchTimeout)
	defer cancel()
	client := sources.NewClient("")
	page, err := client.Page(ctx, meta.URL)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "this page did not come back to be read: %v", err)
		return
	}
	root := s.readingsRoot()
	staging := readingStaging(root, meta.ID)
	os.RemoveAll(staging)
	pictures := storePageAssets(ctx, client, staging, meta.ID, page.Images)
	chapters := withAssetPaths([]sources.EPUBChapter{{Title: meta.Title, Markdown: page.Markdown}}, pictures)
	if err := writeReadingCorpus(readingCorpus(staging, meta.ID), meta.Title, chapters); err != nil {
		os.RemoveAll(staging)
		writeError(w, http.StatusUnprocessableEntity, "lay the page out: %v", err)
		return
	}
	s.finishReplace(w, meta, int64(len(page.Markdown)), len(readingUnits(chapters)))
}

func (s *Server) finishReplace(w http.ResponseWriter, meta *Reading, size int64, chapters int) {
	followed, err := s.replaceReading(meta, size, chapters)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "put the revision in place: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reading": meta, "annotations": followed})
}

type followed struct {
	// Carried: the chapter is in the revision, by title or in its place.
	Carried int `json:"carried"`
	// Moved: the chapter is gone; its marks are parked on the last unit.
	Moved int `json:"moved"`
}

// A unitRef is a chapter as the annotations know it.
type unitRef struct{ id, title string }

func (s *Server) readingUnitRefs(id string) []unitRef {
	sub, ok := s.subject(id)
	if !ok {
		return nil
	}
	var out []unitRef
	for _, uid := range sub.Corpus.UnitOrder() {
		out = append(out, unitRef{uid, sub.Corpus.Units[uid].Title})
	}
	return out
}

// replaceReading puts the staged revision in the live copy's place: the
// live copy goes whole into its version (file, layout, pictures and
// annotations), the staged layout moves in, the subject is read again,
// and the annotations follow their chapters.
func (s *Server) replaceReading(meta *Reading, size int64, chapters int) (followed, error) {
	root := s.readingsRoot()
	dir := readingDir(root, meta.ID)
	staged := readingDir(readingStaging(root, meta.ID), meta.ID)
	version := filepath.Join(dir, "versions", strconv.Itoa(meta.Version))
	old := s.readingUnitRefs(meta.ID)

	annotationsMu.Lock()
	defer annotationsMu.Unlock()
	if err := os.MkdirAll(filepath.Join(version, "state"), 0o755); err != nil {
		return followed{}, err
	}
	record, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(version, "reading.json"), record, 0o644); err != nil {
		return followed{}, err
	}
	moves := []struct{ from, to string }{
		{filepath.Join(dir, "book.epub"), filepath.Join(version, "book.epub")},
		{readingCorpus(root, meta.ID), filepath.Join(version, "corpus")},
		{readingAssets(root, meta.ID), filepath.Join(version, "assets")},
		{filepath.Join(readingState(root, meta.ID), "annotations"), filepath.Join(version, "state", "annotations")},
	}
	for _, m := range moves {
		if _, err := os.Stat(m.from); err != nil {
			continue
		}
		if err := os.Rename(m.from, m.to); err != nil {
			return followed{}, err
		}
	}
	// Rendered chapters and pages are of the old text.
	os.RemoveAll(filepath.Join(readingState(root, meta.ID), "chapters"))
	os.RemoveAll(filepath.Join(readingState(root, meta.ID), "pages"))
	arrivals := []struct{ from, to string }{
		{filepath.Join(staged, "book.epub"), filepath.Join(dir, "book.epub")},
		{readingCorpus(readingStaging(root, meta.ID), meta.ID), readingCorpus(root, meta.ID)},
		{readingAssets(readingStaging(root, meta.ID), meta.ID), readingAssets(root, meta.ID)},
	}
	for _, m := range arrivals {
		if _, err := os.Stat(m.from); err != nil {
			continue
		}
		if err := os.Rename(m.from, m.to); err != nil {
			return followed{}, err
		}
	}
	os.RemoveAll(readingStaging(root, meta.ID))

	meta.Versions = append(meta.Versions, Version{N: meta.Version, At: currentSince(meta.ImportedAt, meta.ReplacedAt), Size: meta.Size, Chapters: meta.Chapters})
	meta.Version++
	meta.ReplacedAt = time.Now().UTC().Format(time.RFC3339)
	meta.Size, meta.Chapters = size, chapters
	if err := writeReadingMeta(root, meta); err != nil {
		return followed{}, err
	}
	if err := s.registerReading(meta); err != nil {
		return followed{}, err
	}
	return followChapters(filepath.Join(version, "state", "annotations"), filepath.Join(readingState(root, meta.ID), "annotations"),
		old, s.readingUnitRefs(meta.ID), meta.Version-1)
}

// followChapters writes the annotations of the old units under the new
// units they belong to: the unit with the same title, failing that the
// unit in the same place if no chapter's title claims it, failing that
// the last unit, where the marks of a chapter that is gone wait. Marks
// that land on the same unit are joined. Each copy says which text it
// was anchored to, and the ink stays behind with the version.
func followChapters(from, to string, old, now []unitRef, textVersion int) (followed, error) {
	var f followed
	if len(now) == 0 {
		return f, nil
	}
	byTitle := map[string]string{}
	for _, u := range now {
		if _, dup := byTitle[u.title]; !dup {
			byTitle[u.title] = u.id
		}
	}
	// A chapter still in the book is its own, whether or not it had
	// marks: another chapter's marks do not take its place.
	claimed := map[string]bool{}
	for _, u := range old {
		if id, ok := byTitle[u.title]; ok {
			claimed[id] = true
		}
	}
	taken := map[string]bool{}
	target := map[string]string{}
	parked := map[string]bool{}
	var ordered []string
	for _, u := range old {
		if _, err := os.Stat(filepath.Join(from, u.id+".json")); err != nil {
			continue
		}
		ordered = append(ordered, u.id)
		if id, ok := byTitle[u.title]; ok && !taken[id] {
			target[u.id], taken[id] = id, true
			f.Carried++
		}
	}
	for i, u := range old {
		if _, done := target[u.id]; done || !contains(ordered, u.id) {
			continue
		}
		if i < len(now) && !taken[now[i].id] && !claimed[now[i].id] {
			target[u.id], taken[now[i].id] = now[i].id, true
			f.Carried++
			continue
		}
		target[u.id], parked[u.id] = now[len(now)-1].id, true
		f.Moved++
	}
	joined := map[string]*Annotations{}
	var out []string
	// Title and place matches first, then the parked ones, so a chapter's
	// own marks come before marks that wait on it.
	for pass := 0; pass < 2; pass++ {
		for _, uid := range ordered {
			if (pass == 0) == parked[uid] {
				continue
			}
			data, err := os.ReadFile(filepath.Join(from, uid+".json"))
			if err != nil {
				continue
			}
			var a Annotations
			if err := json.Unmarshal(data, &a); err != nil {
				continue
			}
			dest := target[uid]
			j := joined[dest]
			if j == nil {
				j = &Annotations{Marks: json.RawMessage("[]")}
				joined[dest] = j
				out = append(out, dest)
			}
			j.Marks = joinMarks(j.Marks, a.Marks)
			j.Version = max(j.Version, a.Version)
			j.Position = max(j.Position, a.Position)
		}
	}
	now_ := time.Now().UTC().Format(time.RFC3339)
	for _, dest := range out {
		j := joined[dest]
		j.Version++
		j.UpdatedAt = now_
		j.TextVersion = textVersion
		path := filepath.Join(to, dest+".json")
		if err := os.MkdirAll(to, 0o755); err != nil {
			return f, err
		}
		data, _ := json.Marshal(j)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return f, err
		}
	}
	return f, nil
}

func contains(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// joinMarks is one list of marks from two.
func joinMarks(a, b json.RawMessage) json.RawMessage {
	var la, lb []json.RawMessage
	json.Unmarshal(compactJSON(a), &la)
	json.Unmarshal(compactJSON(b), &lb)
	out, _ := json.Marshal(append(la, lb...))
	return out
}
