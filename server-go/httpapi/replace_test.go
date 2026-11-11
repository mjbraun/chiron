package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// A document on the shelf can be replaced by a revised copy under the
// same id: the shelf, the place in it and what the reader added stay
// with it, and the copy it replaces is kept as a version.

func putFile(t *testing.T, s *Server, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("PUT", path, bytes.NewReader(body))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestARevisedPDFKeepsItsIdWithItsInkAndItsPlace(t *testing.T) {
	s := newServer(t, "")
	old := "%PDF-1.4 the first draft\n"
	w := upload(t, s, "A paper", old)
	var doc Document
	json.Unmarshal(w.Body.Bytes(), &doc)
	if doc.Version != 1 {
		t.Fatalf("a fresh upload is version 1: %+v", doc)
	}
	do(t, s, "PUT", "/documents/"+doc.ID+"/ink/0", `{"ink_b64":"Zmlyc3Q=","base_version":0}`, "")
	do(t, s, "PUT", "/documents/"+doc.ID+"/ink/2", `{"ink_b64":"dGhpcmQ=","base_version":0}`, "")
	do(t, s, "PUT", "/documents/"+doc.ID+"/position", `{"page":2,"position":0.5}`, "")

	// The revision has a page added after the first and the last page
	// rewritten: old page 0 is new page 0, old 1 is new 2, old 2 is gone.
	revised := "%PDF-1.7 the second draft, longer\n"
	w = putFile(t, s, "/documents/"+doc.ID+"/file?pages=4&map=0,2,-1", []byte(revised))
	if w.Code != http.StatusOK {
		t.Fatalf("replace: %d %s", w.Code, w.Body)
	}
	var out struct {
		Document Document `json:"document"`
		Ink      struct {
			Carried  int `json:"carried"`
			Detached int `json:"detached"`
		} `json:"ink"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	d := out.Document
	if d.ID != doc.ID || d.Version != 2 || d.Pages != 4 || d.Size != int64(len(revised)) || d.ImportedAt != doc.ImportedAt || d.ReplacedAt == "" {
		t.Fatalf("replaced document: %+v", d)
	}
	if len(d.Versions) != 1 || d.Versions[0].N != 1 || d.Versions[0].Pages != 3 || d.Versions[0].Size != doc.Size || d.Versions[0].At != doc.ImportedAt {
		t.Fatalf("versions: %+v", d.Versions)
	}
	if out.Ink.Carried != 1 || out.Ink.Detached != 1 {
		t.Fatalf("ink summary: %+v", out.Ink)
	}
	if d.Page != 2 {
		t.Fatalf("the reader was on the page that is gone, and goes on from where the page before it went: page %d", d.Page)
	}

	w = do(t, s, "GET", "/documents/"+doc.ID+"/file", "", "")
	if w.Body.String() != revised {
		t.Fatalf("the file is the revision: %q", w.Body)
	}
	version := filepath.Join(s.documentsDir(), doc.ID, "versions", "1")
	if kept, _ := os.ReadFile(filepath.Join(version, doc.ID+".pdf")); string(kept) != old {
		t.Fatalf("version 1 keeps the old file: %q", kept)
	}
	if _, err := os.Stat(filepath.Join(version, "ink", "2.json")); err != nil {
		t.Fatalf("version 1 keeps the ink that was on its pages: %v", err)
	}

	w = do(t, s, "GET", "/documents/"+doc.ID+"/ink", "", "")
	var ink struct {
		Pages map[string]PageInk `json:"pages"`
	}
	json.Unmarshal(w.Body.Bytes(), &ink)
	if len(ink.Pages) != 1 || ink.Pages["0"].InkB64 != "Zmlyc3Q=" {
		t.Fatalf("ink on the first page stays, ink on the page that is gone is set aside: %+v", ink.Pages)
	}

	w = do(t, s, "GET", "/subjects", "", "")
	var shelf struct {
		Subjects []struct {
			ID      string `json:"id"`
			Pages   int    `json:"pages"`
			Version int    `json:"version"`
		} `json:"subjects"`
	}
	json.Unmarshal(w.Body.Bytes(), &shelf)
	found := false
	for _, r := range shelf.Subjects {
		if r.ID == doc.ID {
			found = true
			if r.Pages != 4 || r.Version != 2 {
				t.Fatalf("row: %+v", r)
			}
		}
	}
	if !found {
		t.Fatalf("the document is still on the shelf: %s", w.Body)
	}

	w = putFile(t, s, "/documents/"+doc.ID+"/file?pages=1", []byte("not a pdf"))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("not a PDF: %d %s", w.Code, w.Body)
	}
	w = do(t, s, "GET", "/documents/"+doc.ID, "", "")
	json.Unmarshal(w.Body.Bytes(), &d)
	if d.Version != 2 || d.Pages != 4 {
		t.Fatalf("a refused replacement changes nothing: %+v", d)
	}
}

// epubOf is an EPUB with the chapters given, each a title and a paragraph.
func epubOf(t *testing.T, title string, chapters [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	var manifest, spine, nav strings.Builder
	entries := map[string]string{
		"mimetype": "application/epub+zip",
		"META-INF/container.xml": `<?xml version="1.0"?>
<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0">
  <rootfiles><rootfile full-path="OEBPS/package.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`,
	}
	for i, ch := range chapters {
		name := fmt.Sprintf("ch%02d.xhtml", i+1)
		fmt.Fprintf(&manifest, `<item id="c%d" href="%s" media-type="application/xhtml+xml"/>`, i+1, name)
		fmt.Fprintf(&spine, `<itemref idref="c%d"/>`, i+1)
		fmt.Fprintf(&nav, `<li><a href="%s">%s</a></li>`, name, ch[0])
		entries["OEBPS/"+name] = "<html><body><h1>" + ch[0] + "</h1><p>" + ch[1] + "</p></body></html>"
	}
	entries["OEBPS/package.opf"] = `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>` + title + `</dc:title></metadata>
  <manifest><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` + manifest.String() + `</manifest>
  <spine>` + spine.String() + `</spine>
</package>`
	entries["OEBPS/nav.xhtml"] = `<html xmlns:epub="http://www.idpf.org/2007/ops"><body><nav epub:type="toc"><ol>` + nav.String() + `</ol></nav></body></html>`
	for name, body := range entries {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// unitCanon is the text of a unit of a laid-out reading, whatever its slug.
func unitCanon(t *testing.T, corpusDir, unit string) string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(corpusDir, "units", unit+"-*", "canon.md"))
	if len(matches) != 1 {
		t.Fatalf("unit %s: %v", unit, matches)
	}
	return matches[0]
}

func importEPUB(t *testing.T, s *Server, epub []byte) Reading {
	t.Helper()
	r := httptest.NewRequest("POST", "/readings", bytes.NewReader(epub))
	r.Header.Set("Content-Type", "application/epub+zip")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	var meta Reading
	json.Unmarshal(w.Body.Bytes(), &meta)
	return meta
}

func unitAnnotations(t *testing.T, s *Server, subject, unit string) (Annotations, int) {
	t.Helper()
	w := do(t, s, "GET", "/annotations/"+subject+"/"+unit, "", "")
	var a Annotations
	json.Unmarshal(w.Body.Bytes(), &a)
	return a, w.Code
}

func markIDs(t *testing.T, marks json.RawMessage) []string {
	t.Helper()
	var list []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(marks, &list); err != nil {
		t.Fatalf("marks %s: %v", marks, err)
	}
	var ids []string
	for _, m := range list {
		ids = append(ids, m.ID)
	}
	return ids
}

// The pad of words that makes a chapter a chapter rather than a cover.
var filler = strings.Repeat("Lending is older than money and younger than debt, and every lender has learned the same lesson at a different price. ", 4)

func TestARevisedBookKeepsItsIdAndItsMarksFollowTheirChapters(t *testing.T) {
	s := newServer(t, "")
	s.cfg.ReadingsDir = t.TempDir()
	lending := "A loan is money now against money later, and the later is the whole risk. " + filler
	who := "Banks lend because deposits cost less than loans earn. " + filler
	collateral := "Collateral is the lender's answer to not knowing. " + filler
	first := epubOf(t, "A Borrowed Book", [][2]string{{"What Lending Is", lending}, {"Who Lends, and Why", who}, {"Collateral", collateral}})
	meta := importEPUB(t, s, first)
	if meta.Version != 1 || meta.Chapters != 3 {
		t.Fatalf("imported: %+v", meta)
	}
	do(t, s, "PUT", "/annotations/"+meta.ID+"/u1", `{"marks":[{"id":"m1","kind":"question","start":10,"end":19,"text":"money now","question":"Why later?"}],"ink_b64":"AAA=","position":0.2,"base_version":0}`, "")
	do(t, s, "PUT", "/annotations/"+meta.ID+"/u2", `{"marks":[{"id":"m2","kind":"highlight","start":0,"end":10,"text":"Banks lend"}],"base_version":0}`, "")
	do(t, s, "PUT", "/annotations/"+meta.ID+"/u3", `{"marks":[{"id":"m3","kind":"highlight","start":0,"end":10,"text":"Collateral"}],"base_version":0}`, "")

	// The revision puts a preface first, cuts the second chapter and
	// adds to the first.
	revised := epubOf(t, "A Borrowed Book", [][2]string{{"Preface", "Why this book, and for whom. " + filler}, {"What Lending Is", lending + " And a little more."}, {"Collateral", collateral}})
	w := putFile(t, s, "/readings/"+meta.ID+"/file", revised)
	if w.Code != http.StatusOK {
		t.Fatalf("replace: %d %s", w.Code, w.Body)
	}
	var out struct {
		Reading     Reading `json:"reading"`
		Annotations struct {
			Carried int `json:"carried"`
			Moved   int `json:"moved"`
		} `json:"annotations"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	m := out.Reading
	if m.ID != meta.ID || m.Version != 2 || m.Chapters != 3 || m.ImportedAt != meta.ImportedAt || m.ReplacedAt == "" {
		t.Fatalf("replaced reading: %+v", m)
	}
	if len(m.Versions) != 1 || m.Versions[0].N != 1 || m.Versions[0].Chapters != 3 || m.Versions[0].At != meta.ImportedAt {
		t.Fatalf("versions: %+v", m.Versions)
	}
	if out.Annotations.Carried != 2 || out.Annotations.Moved != 1 {
		t.Fatalf("annotations summary: %+v", out.Annotations)
	}

	// The book now reads as the revision.
	s.mu.Lock()
	sub := s.subjects[meta.ID]
	s.mu.Unlock()
	if order := sub.Corpus.UnitOrder(); len(order) != 3 || sub.Corpus.Units[order[0]].Title != "Preface" || sub.Corpus.Units[order[1]].Title != "What Lending Is" {
		t.Fatalf("contents: %v", order)
	}
	canon, _ := os.ReadFile(unitCanon(t, readingCorpus(s.readingsRoot(), meta.ID), "u2"))
	if !strings.Contains(string(canon), "a little more") {
		t.Fatalf("the second unit is the revised chapter: %s", canon)
	}

	// The marks followed their chapters by title; the cut chapter's
	// marks are parked on the last unit, since the unit at their old
	// position is taken. Every moved copy says which text it was
	// anchored to, and the ink stays with the version it was drawn on.
	if _, code := unitAnnotations(t, s, meta.ID, "u1"); code != http.StatusNotFound {
		t.Fatalf("the preface is new and has no marks: %d", code)
	}
	a2, _ := unitAnnotations(t, s, meta.ID, "u2")
	if ids := markIDs(t, a2.Marks); len(ids) != 1 || ids[0] != "m1" || a2.TextVersion != 1 || a2.InkB64 != "" || a2.Position != 0.2 {
		t.Fatalf("u2 annotations: %+v", a2)
	}
	a3, _ := unitAnnotations(t, s, meta.ID, "u3")
	if ids := markIDs(t, a3.Marks); len(ids) != 2 || ids[0] != "m3" || ids[1] != "m2" || a3.TextVersion != 1 {
		t.Fatalf("u3 annotations: %+v", a3)
	}
	version := filepath.Join(readingDir(s.readingsRoot(), meta.ID), "versions", "1")
	if kept, _ := os.ReadFile(filepath.Join(version, "book.epub")); !bytes.Equal(kept, first) {
		t.Fatal("version 1 keeps the old book")
	}
	old, _ := os.ReadFile(filepath.Join(version, "state", "annotations", "u1.json"))
	var kept Annotations
	json.Unmarshal(old, &kept)
	if kept.InkB64 != "AAA=" {
		t.Fatalf("version 1 keeps the ink drawn on it: %s", old)
	}
	if _, err := os.Stat(filepath.Join(version, "corpus", "syllabus.yaml")); err != nil {
		t.Fatalf("version 1 keeps its layout: %v", err)
	}

	w = putFile(t, s, "/readings/"+meta.ID+"/file", []byte("not a book"))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("not a book: %d %s", w.Code, w.Body)
	}
	if a2b, _ := unitAnnotations(t, s, meta.ID, "u2"); a2b.Version != a2.Version {
		t.Fatal("a refused replacement changes nothing")
	}
	w = putFile(t, s, "/readings/"+meta.ID+"/file", revised)
	if w.Code != http.StatusOK {
		t.Fatalf("a second replacement: %d %s", w.Code, w.Body)
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Reading.Version != 3 || len(out.Reading.Versions) != 2 || out.Reading.Versions[1].N != 2 {
		t.Fatalf("versions pile up: %+v", out.Reading)
	}
	a2, _ = unitAnnotations(t, s, meta.ID, "u2")
	if ids := markIDs(t, a2.Marks); len(ids) != 1 || a2.TextVersion != 2 {
		t.Fatalf("u2 after the second replacement: %+v", a2)
	}
}

// A chapter that is still in the book is its own even when nothing was
// marked on it: the marks of a chapter that is gone do not take its place
// because it happens to be where theirs was.
func TestACutChaptersMarksDoNotLandOnAChapterThatStays(t *testing.T) {
	s := newServer(t, "")
	s.cfg.ReadingsDir = t.TempDir()
	lending := "A loan is money now against money later. " + filler
	who := "Banks lend because deposits cost less than loans earn. " + filler
	collateral := "Collateral is the lender's answer to not knowing. " + filler
	meta := importEPUB(t, s, epubOf(t, "A Borrowed Book", [][2]string{{"What Lending Is", lending}, {"Who Lends, and Why", who}, {"Collateral", collateral}}))
	do(t, s, "PUT", "/annotations/"+meta.ID+"/u2", `{"marks":[{"id":"m2","kind":"highlight","start":0,"end":10,"text":"Banks lend"}],"base_version":0}`, "")
	w := putFile(t, s, "/readings/"+meta.ID+"/file", epubOf(t, "A Borrowed Book", [][2]string{{"Preface", "Why this book. " + filler}, {"What Lending Is", lending}, {"Collateral", collateral}}))
	if w.Code != http.StatusOK {
		t.Fatalf("replace: %d %s", w.Code, w.Body)
	}
	if _, code := unitAnnotations(t, s, meta.ID, "u2"); code != http.StatusNotFound {
		t.Fatalf("What Lending Is, now u2, has no marks of its own and takes none: %d", code)
	}
	a3, _ := unitAnnotations(t, s, meta.ID, "u3")
	if ids := markIDs(t, a3.Marks); len(ids) != 1 || ids[0] != "m2" {
		t.Fatalf("the cut chapter's marks wait on the last unit: %+v", a3)
	}
}

func TestAPageFetchedAgainKeepsItsIdAndItsMarks(t *testing.T) {
	s := newServer(t, "")
	s.cfg.ReadingsDir = t.TempDir()
	var mu sync.Mutex
	text := "First the draft, which said one thing. " + filler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprint(w, "<html><head><title>Notes</title></head><body><article><h1>Notes</h1><p>"+text+"</p></article></body></html>")
	}))
	t.Cleanup(srv.Close)
	w := do(t, s, "POST", "/readings/page", `{"url":"`+srv.URL+`/notes/"}`, "")
	if w.Code != http.StatusOK {
		t.Fatalf("page: %d %s", w.Code, w.Body)
	}
	var meta Reading
	json.Unmarshal(w.Body.Bytes(), &meta)
	do(t, s, "PUT", "/annotations/"+meta.ID+"/u1", `{"marks":[{"id":"m1","kind":"highlight","start":0,"end":5,"text":"First"}],"ink_b64":"AAA=","base_version":0}`, "")

	mu.Lock()
	text = "Then the revision, which said another. " + filler
	mu.Unlock()
	w = do(t, s, "POST", "/readings/"+meta.ID+"/refetch", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("refetch: %d %s", w.Code, w.Body)
	}
	var out struct {
		Reading Reading `json:"reading"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Reading.ID != meta.ID || out.Reading.Version != 2 || out.Reading.URL != meta.URL || out.Reading.Chapters != 1 {
		t.Fatalf("refetched: %+v", out.Reading)
	}
	canon, _ := os.ReadFile(unitCanon(t, readingCorpus(s.readingsRoot(), meta.ID), "u1"))
	if !strings.Contains(string(canon), "the revision") {
		t.Fatalf("the page is the revision: %s", canon)
	}
	a, _ := unitAnnotations(t, s, meta.ID, "u1")
	if ids := markIDs(t, a.Marks); len(ids) != 1 || ids[0] != "m1" || a.TextVersion != 1 || a.InkB64 != "" {
		t.Fatalf("u1 annotations: %+v", a)
	}

	// A page is fetched, not uploaded; a book is uploaded, not fetched.
	if w := putFile(t, s, "/readings/"+meta.ID+"/file", epubBytes(t)); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a file for a page: %d %s", w.Code, w.Body)
	}
	book := importEPUB(t, s, epubBytes(t))
	if w := do(t, s, "POST", "/readings/"+book.ID+"/refetch", "", ""); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a refetch of a book: %d %s", w.Code, w.Body)
	}
}

// A primer's text, and one chapter of a built book, are replaced by a
// revised markdown: the old text is kept as a version, the chapter built
// from it is dropped, and the unit's marks say which text they were
// anchored to.

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(to, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAPrimersTextIsReplacedByARevision(t *testing.T) {
	s := newServer(t, "")
	s.chain = &cannedChain{payload: primerPayload()}
	rep := capture(t, s, `{"text":"User-agent: *\nContent-Signal: search=yes, ai-input=no","source_url":"https://lexweekly.example/robots.txt","source_app":"Safari","prompt":"what is Content-Signal?"}`)
	s.renders.Wait()
	id := rep.Subject
	do(t, s, "PUT", "/annotations/"+id+"/p1", `{"marks":[{"id":"m1","kind":"question","start":5,"end":12,"text":"robots","question":"Which?"}],"ink_b64":"AAA=","base_version":0}`, "")

	w := do(t, s, "GET", "/subjects/"+id+"/units/p1/text", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "markdown") || !strings.Contains(w.Body.String(), "## ") {
		t.Fatalf("the text, to edit: %d %s %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	old := w.Body.String()

	w = putFile(t, s, "/subjects/"+id+"/units/p1/text", []byte("## Robots, revised\n\nThe robots file says what a crawler may read, and now what a model may learn from.\n"))
	if w.Code != http.StatusOK {
		t.Fatalf("replace: %d %s", w.Code, w.Body)
	}
	var out struct {
		Version  int       `json:"version"`
		Versions []Version `json:"versions"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Version != 2 || len(out.Versions) != 1 || out.Versions[0].N != 1 || out.Versions[0].Unit != "p1" || out.Versions[0].Size != int64(len(old)) {
		t.Fatalf("versions: %+v", out)
	}
	w = do(t, s, "GET", "/subjects/"+id+"/units/p1/text", "", "")
	if !strings.Contains(w.Body.String(), "what a model may learn from") {
		t.Fatalf("the text is the revision: %s", w.Body)
	}
	// Read verbatim: the revision is what the reader sees.
	w = do(t, s, "POST", "/exchange", `{"subject":"`+id+`","phase":"start"}`, "")
	if !strings.Contains(w.Body.String(), "what a model may learn from") || strings.Contains(w.Body.String(), "Content-Signal is") {
		t.Fatalf("the chapter is the revision: %s", clip(w.Body.String(), 300))
	}
	a, _ := unitAnnotations(t, s, id, "p1")
	if ids := markIDs(t, a.Marks); len(ids) != 1 || a.TextVersion != 1 || a.InkB64 != "" {
		t.Fatalf("the marks are stamped with the old text, the ink stays with it: %+v", a)
	}
	s.mu.Lock()
	sub := s.subjects[id]
	s.mu.Unlock()
	version := filepath.Join(sub.StateDir, "versions", "p1", "1")
	if kept, _ := os.ReadFile(filepath.Join(version, "canon.md")); string(kept) != old {
		t.Fatalf("version 1 keeps the old text: %q", kept)
	}
	if kept, _ := os.ReadFile(filepath.Join(version, "annotations.json")); !strings.Contains(string(kept), "AAA=") {
		t.Fatalf("version 1 keeps the ink: %s", kept)
	}
	rows := shelf(t, s)
	if rows[id].Version != 2 {
		t.Fatalf("row: %+v", rows[id])
	}
	if w := putFile(t, s, "/subjects/"+id+"/units/p1/text", []byte("  \n")); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an empty revision: %d", w.Code)
	}
	if w := putFile(t, s, "/subjects/"+id+"/units/p9/text", []byte("x")); w.Code != http.StatusNotFound {
		t.Fatalf("no such chapter: %d", w.Code)
	}
}

func TestAChapterOfABuiltBookIsReplacedByARevision(t *testing.T) {
	dir := t.TempDir()
	copyTree(t, filepath.Join("..", "..", "corpus"), dir)
	root, _ := filepath.Abs(filepath.Join("..", "..", "server"))
	cfg := &Config{
		Subjects:   []SubjectSpec{{ID: "ai", Title: "How AI Works", CorpusDir: dir, StateDir: t.TempDir()}},
		PrimersDir: t.TempDir(),
		Session:    SessionConfig{MasteryGate: 0.8, ExtensionTrigger: 0.9, CheckItems: 9, CallbackFraction: 0.4, ChunkMinutes: 22, BreakMinutes: 5, LongBreakEveryChunks: 4},
	}
	s, err := New(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.renders.Wait)
	s.mu.Lock()
	sub := s.subjects["ai"]
	s.mu.Unlock()
	// A chapter built from the old text, and marks on it.
	os.MkdirAll(filepath.Dir(chapterPath(sub, "u1")), 0o755)
	os.WriteFile(chapterPath(sub, "u1"), []byte(`{"unit":"u1"}`), 0o644)
	do(t, s, "PUT", "/annotations/ai/u1", `{"marks":[{"id":"m1","kind":"highlight","start":0,"end":5,"text":"model"}],"base_version":0}`, "")

	w := do(t, s, "GET", "/subjects/ai/units/u1/text", "", "")
	old := w.Body.String()
	if w.Code != http.StatusOK || old == "" {
		t.Fatalf("the chapter's text: %d", w.Code)
	}
	// A revision the corpus cannot read (a sentence dropped into the
	// front matter) is refused, and the text is as it was.
	broken := strings.Replace(old, "\n", "\nA sentence where the front matter is.\n", 1)
	if w := putFile(t, s, "/subjects/ai/units/u1/text", []byte(broken)); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a revision that does not read: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "GET", "/subjects/ai/units/u1/text", "", ""); w.Body.String() != old {
		t.Fatal("a refused revision leaves the text as it was")
	}
	if rows := shelf(t, s); rows["ai"].Version != 1 || len(rows["ai"].Versions) != 0 {
		t.Fatalf("and no version is kept: %+v", rows["ai"])
	}
	// The revision proper goes after the front matter.
	cut := strings.Index(old[3:], "\n---\n") + 3 + len("\n---\n")
	revised := old[:cut] + "\nA sentence the reader added, revising the chapter.\n" + old[cut:]
	w = putFile(t, s, "/subjects/ai/units/u1/text", []byte(revised))
	if w.Code != http.StatusOK {
		t.Fatalf("replace: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(chapterPath(sub, "u1")); err == nil {
		t.Fatal("the chapter built from the old text is dropped, to be authored again from the revision")
	}
	w = do(t, s, "GET", "/subjects/ai/units/u1/text", "", "")
	if !strings.Contains(w.Body.String(), "A sentence the reader added") {
		t.Fatalf("the text is the revision: %s", clip(w.Body.String(), 200))
	}
	a, _ := unitAnnotations(t, s, "ai", "u1")
	if a.TextVersion != 1 {
		t.Fatalf("the marks are stamped with the old text: %+v", a)
	}
	if kept, _ := os.ReadFile(filepath.Join(sub.StateDir, "versions", "u1", "1", "canon.md")); string(kept) != old {
		t.Fatal("version 1 keeps the old text")
	}
	rows := shelf(t, s)
	if rows["ai"].Version != 2 || len(rows["ai"].Versions) != 1 || rows["ai"].Versions[0].Unit != "u1" {
		t.Fatalf("row: %+v", rows["ai"])
	}
	// Other chapters are as they were, and the corpus still reads.
	if w := do(t, s, "GET", "/subjects/ai/units/u2/text", "", ""); w.Code != http.StatusOK {
		t.Fatalf("u2: %d", w.Code)
	}

	// A book imported as a file is replaced whole, not by the chapter.
	s.cfg.ReadingsDir = t.TempDir()
	book := importEPUB(t, s, epubBytes(t))
	if w := putFile(t, s, "/subjects/"+book.ID+"/units/u1/text", []byte("# x\n\ntext")); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a reading's chapter: %d %s", w.Code, w.Body)
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
