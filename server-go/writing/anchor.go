package writing

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RawFinding is what a pass's model returns for one problem: the draft's
// words it is about, and what is wrong with them.
type RawFinding struct {
	Quote   string `json:"quote"`
	Problem string `json:"problem"`
	Fixes   []Fix  `json:"fixes,omitempty"`
}

// A Fix turns a few of a finding's words into a few others: a misspelt
// name, a capital, a number, a word to cut. It is applied only when the
// writer says so.
type Fix struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// MaxFixWords bounds both sides of a fix, and a fix adds at most two
// words to what it replaces. Past that, a change is rephrasing, and the
// writer does that.
const MaxFixWords = 5

// CheckFixes keeps the fixes that are small, change something, and act on
// words the quote holds. When source is given (a review's comment), a fix
// must use the source's own words.
func CheckFixes(quote string, fixes []Fix, source string) []Fix {
	var ok []Fix
	for _, f := range fixes {
		switch {
		case f.From == "" || f.From == f.To || !strings.Contains(quote, f.From):
		case strings.ContainsAny(f.To, "\n\r"):
		case len(strings.Fields(f.From)) > MaxFixWords || len(strings.Fields(f.To)) > MaxFixWords,
			len(strings.Fields(f.To)) > len(strings.Fields(f.From))+2:
		case source != "" && !inSource(f.To, source+" "+f.From):
		default:
			ok = append(ok, f)
		}
	}
	// Each fix takes the next occurrence of its words; more fixes than
	// occurrences means two of them disagree about the same words.
	n := map[string]int{}
	for _, f := range ok {
		n[f.From]++
	}
	var out []Fix
	for _, f := range ok {
		if n[f.From] <= strings.Count(quote, f.From) {
			out = append(out, f)
		}
	}
	return out
}

// inSource: every word of a fix is the source's (or one of the words it
// replaces), give or take the possessive and the punctuation the draft
// puts around it.
func inSource(to, source string) bool {
	src := strings.ToLower(source)
	for _, w := range strings.Fields(to) {
		w = strings.ToLower(strings.Trim(w, ".,;:!?()\"'“”‘’"))
		w = strings.TrimSuffix(strings.TrimSuffix(w, "'s"), "’s")
		if w != "" && !strings.Contains(src, w) {
			return false
		}
	}
	return true
}

// Struck stands where a pass offered wording of its own.
const Struck = "[wording struck: Chiron shows none]"

// normalized is text with every run of whitespace one space and curly
// quotes straight, with where each of its bytes came from in the text.
type normalized struct {
	s          string
	start, end []int
}

func normalize(text string) normalized {
	var b strings.Builder
	var n normalized
	put := func(r rune, from, to int) {
		w := utf8.RuneLen(r)
		if w < 0 {
			w = 1
		}
		b.WriteRune(r)
		for range w {
			n.start = append(n.start, from)
			n.end = append(n.end, to)
		}
	}
	for i := 0; i < len(text); {
		r, w := utf8.DecodeRuneInString(text[i:])
		if unicode.IsSpace(r) {
			j := i
			for j < len(text) {
				r2, w2 := utf8.DecodeRuneInString(text[j:])
				if !unicode.IsSpace(r2) {
					break
				}
				j += w2
			}
			put(' ', i, j)
			i = j
			continue
		}
		switch r {
		case '“', '”', '„', '″':
			r = '"'
		case '‘', '’', '′':
			r = '\''
		}
		put(r, i, i+w)
		i += w
	}
	n.s = b.String()
	return n
}

func normQuote(q string) string { return strings.TrimSpace(normalize(q).s) }

// occurrencesBefore counts the times q appears in text before byte at,
// searching from the start as the app does.
func occurrencesBefore(text, q string, at int) int {
	n := 0
	for pos := 0; pos < at; {
		i := strings.Index(text[pos:], q)
		if i < 0 || pos+i >= at {
			break
		}
		n++
		pos += i + len(q)
	}
	return n
}

// Anchor ties each raw finding to the draft's own words. A quote the
// draft holds more than once takes its next occurrence each time it is
// used, and the last once they run out; a quote with its whitespace or quotation marks changed is matched
// to the draft's characters; a quote the draft does not hold is dropped,
// and counted.
func Anchor(draft string, raw []RawFinding) (out []Finding, dropped int) {
	norm := normalize(draft)
	used := map[string]int{}
	for _, r := range raw {
		problem := strings.TrimSpace(r.Problem)
		if problem == "" {
			dropped++
			continue
		}
		nq := normQuote(r.Quote)
		if nq == "" {
			out = append(out, Finding{Quote: "", Problem: problem})
			continue
		}
		var matches []int
		for pos := 0; ; {
			i := strings.Index(norm.s[pos:], nq)
			if i < 0 {
				break
			}
			matches = append(matches, pos+i)
			pos += i + len(nq)
		}
		if len(matches) == 0 {
			dropped++
			continue
		}
		// Two findings about the same words, once the draft has run out of
		// further occurrences, share the last one.
		k := min(used[nq], len(matches)-1)
		used[nq]++
		a := matches[k]
		from, to := norm.start[a], norm.end[a+len(nq)-1]
		q := draft[from:to]
		out = append(out, Finding{Quote: q, Occurrence: occurrencesBefore(draft, q, from), Problem: problem,
			Fixes: CheckFixes(q, r.Fixes, "")})
	}
	for i := range out {
		out[i].ID = fmt.Sprintf("f%d", i+1)
	}
	return out, dropped
}

var quoted = regexp.MustCompile(`"([^"\n]+)"|“([^”\n]+)”`)

// StrikeWording removes wording a pass offered: a quoted phrase in a
// problem that neither the draft nor the prompts the pass was given
// contain. Rule 1 is that no word the model suggests reaches the writer,
// so it is struck before they see it.
func StrikeWording(problem, draft, prompts string) string {
	have := strings.ToLower(normalize(draft).s + "\n" + normalize(prompts).s)
	return quoted.ReplaceAllStringFunc(problem, func(m string) string {
		sub := quoted.FindStringSubmatch(m)
		inner := sub[1] + sub[2]
		if strings.Contains(have, strings.ToLower(normQuote(inner))) {
			return m
		}
		return Struck
	})
}

var filler = regexp.MustCompile(`(?i)\b(really|very|actually|unfortunately|basically|quite)\b`)

// StubFindings stands in for a model in drive mode: the filler words of
// the sanding pass, found mechanically. Each finding says it is a stub.
func StubFindings(draft string) []Finding {
	var out []Finding
	for _, loc := range filler.FindAllStringIndex(draft, -1) {
		q := draft[loc[0]:loc[1]]
		out = append(out, Finding{
			ID: fmt.Sprintf("f%d", len(out)+1), Quote: q,
			Occurrence: occurrencesBefore(draft, q, loc[0]),
			Problem:    fmt.Sprintf("[stub] %q is filler; the sentence says the same without it.", q),
		})
	}
	return out
}
