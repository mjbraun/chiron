package roles

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mjbraun/chiron/server/llm"
)

// Two copies of one unit's marks, merged: every mark survives, the
// richer copy of a shared mark wins, and threads both sides grew are
// joined with no turn lost.
func TestReconcileMarksKeepsBothSides(t *testing.T) {
	mine := json.RawMessage(`[{"id":"h1","kind":"highlight","text":"a"},{"id":"q1","kind":"question","text":"b","question":"why?","answer":"because","thread":[{"question":"and then?","answer":"then this"}]}]`)
	theirs := json.RawMessage(`[{"id":"h1","kind":"highlight","text":"a"},{"id":"q1","kind":"question","text":"b","question":"why?","answer":"because","thread":[{"question":"but why not?","answer":"since"}]},{"id":"h2","kind":"highlight","text":"c"}]`)
	out, err := ReconcileMarks(nil, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	var marks []map[string]any
	json.Unmarshal(out, &marks)
	if len(marks) != 3 || marks[0]["id"] != "h1" || marks[1]["id"] != "q1" || marks[2]["id"] != "h2" {
		t.Fatalf("marks = %s", out)
	}
	thread, _ := json.Marshal(marks[1]["thread"])
	if !strings.Contains(string(thread), "and then?") || !strings.Contains(string(thread), "but why not?") {
		t.Fatalf("thread lost a turn: %s", thread)
	}

	// A copy with an answer beats one without.
	mine = json.RawMessage(`[{"id":"q1","kind":"question","text":"b","question":"why?"}]`)
	theirs = json.RawMessage(`[{"id":"q1","kind":"question","text":"b","question":"why?","answer":"because"}]`)
	out, _ = ReconcileMarks(nil, mine, theirs)
	if !strings.Contains(string(out), `"answer":"because"`) {
		t.Fatalf("the richer copy should win: %s", out)
	}

	// Identical copies are one, and empty sides are fine.
	out, _ = ReconcileMarks(nil, theirs, theirs)
	json.Unmarshal(out, &marks)
	if len(marks) != 1 {
		t.Fatalf("identical copies doubled: %s", out)
	}
	if out, err := ReconcileMarks(nil, nil, theirs); err != nil || !strings.Contains(string(out), "q1") {
		t.Fatalf("empty side: %s %v", out, err)
	}
}

// refusing fails the test when the tutor is asked.
type refusing struct{ t *testing.T }

func (r refusing) Structured(role, system, user string, schema map[string]any, schemaName string, out any) error {
	r.t.Fatalf("the tutor was asked to merge a comment: %s", user)
	return nil
}
func (refusing) Status() llm.Status { return llm.Status{} }

// A comment is the reader's own words for another reader: remarks both
// devices added to one are joined as written, in the order each side had
// them, and no model rewrites or orders them.
func TestReconcileJoinsACommentsRemarksWithoutTheTutor(t *testing.T) {
	mine := json.RawMessage(`[{"id":"c1","kind":"comment","text":"b","question":"too strong","thread":[{"question":"cite this"}]}]`)
	theirs := json.RawMessage(`[{"id":"c1","kind":"comment","text":"b","question":"too strong","thread":[{"question":"and date it"}]}]`)
	out, err := ReconcileMarks(refusing{t}, mine, theirs)
	if err != nil {
		t.Fatal(err)
	}
	var marks []struct {
		Thread []struct {
			Question string `json:"question"`
		} `json:"thread"`
	}
	json.Unmarshal(out, &marks)
	if len(marks) != 1 || len(marks[0].Thread) != 2 || marks[0].Thread[0].Question != "cite this" || marks[0].Thread[1].Question != "and date it" {
		t.Fatalf("marks = %s", out)
	}
}
