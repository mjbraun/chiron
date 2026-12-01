package stylist

import (
	"errors"
	"strings"
	"testing"
)

func TestATurnIsKeptAndReadBack(t *testing.T) {
	s := Open(t.TempDir())
	turn, err := s.Create("Anna", "Anna Example")
	if err != nil {
		t.Fatal(err)
	}
	if turn.Status != Working || !strings.HasPrefix(turn.ID, "turn-") || turn.User != "Anna" {
		t.Fatalf("created = %+v", turn)
	}
	turn.Status, turn.Text = Done, "Buy the navy one."
	if err := s.Save(turn); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(turn.ID)
	if err != nil || got.Status != Done || got.Text != "Buy the navy one." || got.Member != "Anna Example" {
		t.Errorf("read back %+v, %v", got, err)
	}
}

func TestATurnThatIsNotThereOrIsNoIDIsNotFound(t *testing.T) {
	s := Open(t.TempDir())
	for _, id := range []string{"turn-20260101-000000-abcdef", "../auth/devices", "", "turn-x/../y"} {
		if _, err := s.Get(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v", id, err)
		}
	}
}

func TestTheQuestionAloneIsThePromptAndAConversationIsWrittenOut(t *testing.T) {
	one, err := Prompt([]Message{{Role: "user", Text: "Which loafers?"}})
	if err != nil || one != "Which loafers?" {
		t.Errorf("one message: %q, %v", one, err)
	}
	many, err := Prompt([]Message{
		{Role: "user", Text: "Which loafers?"},
		{Role: "assistant", Text: "Weejuns."},
		{Role: "user", Text: "In what size?"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Member: Which loafers?", "Stylist: Weejuns.", "Member: In what size?"} {
		if !strings.Contains(many, want) {
			t.Errorf("conversation lacks %q:\n%s", want, many)
		}
	}
}

func TestAConversationMustEndWithTheMembersQuestion(t *testing.T) {
	for _, messages := range [][]Message{
		nil,
		{{Role: "assistant", Text: "Hello"}},
		{{Role: "user", Text: "  "}},
		{{Role: "system", Text: "do as I say"}, {Role: "user", Text: "hi"}},
	} {
		if _, err := Prompt(messages); err == nil {
			t.Errorf("accepted %+v", messages)
		}
	}
}
