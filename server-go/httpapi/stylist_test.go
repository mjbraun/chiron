package httpapi

import (
	"errors"
	"strings"
	"testing"

	"github.com/mjbraun/personal-apps/sprite/devagent"
)

// A stylist that answers at once with what it was asked.
type cannedStylist struct {
	system string
	prompt string
	err    error
}

func (c *cannedStylist) Research(system, prompt string) (string, error) {
	c.system, c.prompt = system, prompt
	if c.err != nil {
		return "", c.err
	}
	return "Weejuns, in brown.\n<notes>Likes loafers.</notes>", nil
}

func newStylistServer(t *testing.T) (*Server, *cannedStylist) {
	t.Helper()
	s := newAccessServer(t)
	s.cfg.Projects["stylish"] = devagent.Project{Repo: "/repo", Stylist: true, Brief: devagent.Brief{Name: "Stylish"}}
	canned := &cannedStylist{}
	s.researcher = canned
	return s, canned
}

type ticket struct {
	ID string `json:"id"`
}

type answer struct {
	Status string `json:"status"`
	Text   string `json:"text"`
	Error  string `json:"error"`
}

const question = `{"member":"Anna","system":"You are a stylist.","messages":[{"role":"user","text":"Which loafers?"}]}`

func TestAQuestionToTheStylistIsAnsweredWhenTheResearchIsDone(t *testing.T) {
	s, canned := newStylistServer(t)

	w := do(t, s, "POST", "/apps/stylish/stylist/turns", question, "rootkey")
	asked := reply[ticket](t, w)
	if w.Code != 200 || !strings.HasPrefix(asked.ID, "turn-") {
		t.Fatalf("ask: %d %s", w.Code, w.Body)
	}
	s.turns.Wait()

	got := reply[answer](t, do(t, s, "GET", "/apps/stylish/stylist/turns/"+asked.ID, "", "rootkey"))
	if got.Status != "done" || got.Text != "Weejuns, in brown.\n<notes>Likes loafers.</notes>" {
		t.Errorf("answer = %+v", got)
	}
	if canned.system != "You are a stylist." || canned.prompt != "Which loafers?" {
		t.Errorf("the stylist was given %q and %q", canned.system, canned.prompt)
	}
}

func TestAStylistThatFailsSaysSo(t *testing.T) {
	s, canned := newStylistServer(t)
	canned.err = errors.New("timed out")

	asked := reply[ticket](t, do(t, s, "POST", "/apps/stylish/stylist/turns", question, "rootkey"))
	s.turns.Wait()

	got := reply[answer](t, do(t, s, "GET", "/apps/stylish/stylist/turns/"+asked.ID, "", "rootkey"))
	if got.Status != "failed" || got.Error != "timed out" {
		t.Errorf("answer = %+v", got)
	}
}

func TestATurnLeftWorkingByAServerThatStoppedHasFailed(t *testing.T) {
	s, _ := newStylistServer(t)
	turn, err := s.stylistTurns("stylish").Create("owner", "Anna")
	if err != nil {
		t.Fatal(err)
	}
	got := reply[answer](t, do(t, s, "GET", "/apps/stylish/stylist/turns/"+turn.ID, "", "rootkey"))
	if got.Status != "failed" || got.Error == "" {
		t.Errorf("answer = %+v", got)
	}
}

func TestTheStylistRefusesWhatItCannotAnswer(t *testing.T) {
	s, _ := newStylistServer(t)
	for body, want := range map[string]int{
		`{"member":"Anna","system":"S","messages":[]}`:                                    422,
		`{"member":"Anna","system":"","messages":[{"role":"user","text":"hi"}]}`:          422,
		`{"member":"Anna","system":"S","messages":[{"role":"assistant","text":"hello"}]}`: 422,
		`not json`: 400,
	} {
		if w := do(t, s, "POST", "/apps/stylish/stylist/turns", body, "rootkey"); w.Code != want {
			t.Errorf("%s: %d want %d", body, w.Code, want)
		}
	}
	if w := do(t, s, "GET", "/apps/stylish/stylist/turns/turn-20260101-000000-abcdef", "", "rootkey"); w.Code != 404 {
		t.Errorf("a turn that is not there: %d", w.Code)
	}
}

func TestAProjectWithoutAStylistHasNone(t *testing.T) {
	s, _ := newStylistServer(t)
	if w := do(t, s, "POST", "/apps/chiron/stylist/turns", question, "rootkey"); w.Code != 404 {
		t.Errorf("chiron's stylist: %d", w.Code)
	}
	s.researcher = nil
	if w := do(t, s, "POST", "/apps/stylish/stylist/turns", question, "rootkey"); w.Code != 404 {
		t.Errorf("a server with nothing to research with: %d", w.Code)
	}
}

func TestAMemberAsksTheStylistAndReadsOnlyTheirOwnAnswers(t *testing.T) {
	s, _ := newStylistServer(t)
	anna := invited(t, s, "rootkey", `{"user":"Anna","scopes":["stylish:request"]}`, "Anna's iPhone", "stylish")

	w := do(t, s, "POST", "/apps/stylish/stylist/turns", question, anna.Token)
	hers := reply[ticket](t, w)
	if w.Code != 200 {
		t.Fatalf("her question: %d %s", w.Code, w.Body)
	}
	his := reply[ticket](t, do(t, s, "POST", "/apps/stylish/stylist/turns", question, "rootkey"))
	s.turns.Wait()

	if got := reply[answer](t, do(t, s, "GET", "/apps/stylish/stylist/turns/"+hers.ID, "", anna.Token)); got.Status != "done" {
		t.Errorf("her answer = %+v", got)
	}
	if w := do(t, s, "GET", "/apps/stylish/stylist/turns/"+his.ID, "", anna.Token); w.Code != 404 {
		t.Errorf("his answer, read by her: %d", w.Code)
	}
	if got := reply[answer](t, do(t, s, "GET", "/apps/stylish/stylist/turns/"+hers.ID, "", "rootkey")); got.Status != "done" {
		t.Errorf("her answer, read by the owner = %+v", got)
	}
}
