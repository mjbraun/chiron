package llm

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// BookFamily is the line the book is written on. BookModel is the newest
// of it the build knew; Latest asks the API for a newer one, so a release
// moves the author without a deploy.
const BookFamily = "claude-fable-"

// Latest finds the newest model of the book's family the credentials can
// see. A nil Latest is the build's own model, which is what tests and a
// box with no credentials get.
type Latest struct {
	// List fetches the models the credentials can see: the API, or a
	// test's table.
	List func(ctx context.Context) ([]anthropic.ModelInfo, error)
	// Every is how long an answer is kept (six hours when zero); Retry
	// is how soon a failed check is tried again (ten minutes when zero).
	Every, Retry time.Duration
	now          func() time.Time

	mu        sync.Mutex
	model     string
	checkedAt time.Time
	failed    bool
}

// NewLatest asks the API with the credentials in the environment, the
// same ones the model calls use; without any there is nothing to ask.
func NewLatest() *Latest {
	if os.Getenv("ANTHROPIC_API_KEY") == "" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "" {
		return nil
	}
	c := anthropic.NewClient(option.WithMaxRetries(1))
	return &Latest{List: func(ctx context.Context) ([]anthropic.ModelInfo, error) {
		var out []anthropic.ModelInfo
		iter := c.Models.ListAutoPaging(ctx, anthropic.ModelListParams{Limit: anthropic.Int(100)})
		for iter.Next() {
			out = append(out, iter.Current())
		}
		return out, iter.Err()
	}}
}

// Model is the newest model of the family: what the last check found,
// or the build's own until a check succeeds. A check that fails, or
// lists no model of the family, keeps the last answer.
func (l *Latest) Model() string {
	if l == nil {
		return BookModel
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now
	if l.now != nil {
		now = l.now
	}
	every, retry := l.Every, l.Retry
	if every == 0 {
		every = 6 * time.Hour
	}
	if retry == 0 {
		retry = 10 * time.Minute
	}
	wait := every
	if l.failed {
		wait = retry
	}
	if !l.checkedAt.IsZero() && now().Sub(l.checkedAt) < wait {
		return l.current()
	}
	l.checkedAt = now()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	models, err := l.List(ctx)
	found := ""
	if err == nil {
		found = newest(models)
	}
	if found == "" {
		l.failed = true
		if err == nil {
			log.Printf("llm: the API lists no %s* model; staying on %s", BookFamily, l.current())
		} else {
			log.Printf("llm: listing models: %v; staying on %s", err, l.current())
		}
		return l.current()
	}
	l.failed = false
	if found != l.model {
		log.Printf("llm: the book's model is %s", found)
	}
	l.model = found
	return found
}

func (l *Latest) current() string {
	if l.model == "" {
		return BookModel
	}
	return l.model
}

// newest is the family's most recently released model, the higher
// version when two share a release moment, or "" when none is listed.
func newest(models []anthropic.ModelInfo) string {
	best := anthropic.ModelInfo{}
	for _, m := range models {
		if !strings.HasPrefix(m.ID, BookFamily) {
			continue
		}
		if best.ID == "" || m.CreatedAt.After(best.CreatedAt) ||
			(m.CreatedAt.Equal(best.CreatedAt) && versionLess(best.ID, m.ID)) {
			best = m
		}
	}
	return best.ID
}

// versionLess orders two ids of the family by the numbers after it:
// claude-fable-5-2 before claude-fable-5-10.
func versionLess(a, b string) bool {
	as := strings.Split(strings.TrimPrefix(a, BookFamily), "-")
	bs := strings.Split(strings.TrimPrefix(b, BookFamily), "-")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}
