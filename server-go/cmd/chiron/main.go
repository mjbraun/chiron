// Command chiron drives the book server from a shell: the shelf, captures
// at every scale, a draft's planning conversation, builds, and the text of
// what was written. It is how an agent on the Mac sends work to Chiron.
//
// The sprite and its key come from ~/.config/chiron-dev/config (url, book,
// key, op_account), or CHIRON_URL, CHIRON_BOOK and CHIRON_KEY, the same as
// chiron-dev.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/mjbraun/chiron/server/bookclient"
	"github.com/mjbraun/chiron/server/devconfig"
)

const usage = `usage:
  chiron shelf                         every subject on the shelf and where it stands
  chiron capture -scale S -prompt Q [-title T] [-url U] [-app A] [-text T | -file F]
                                       send a passage in; S is summary, detail,
                                       primer or book; the passage is stdin when neither
                                       -text nor -file is given
  chiron plan ID [-say TEXT]           a draft's planning conversation; -say answers
  chiron build ID [-brief B | -brief-file F]
                                       write the primer or start the book, with the
                                       brief the plan settled on or the one given here
  chiron discard ID                    drop a draft
  chiron delete ID                     take a primer, or a book built here, off the shelf
  chiron status ID                     a draft's plan, a book job, or the shelf row
  chiron wait ID [-timeout D]          until ID is ready or failed; prints the row
  chiron read ID [-unit U]             the text of a primer, or of a book's unit
  chiron comments ID [-unit U]         the comments the reader left on it for another
                                       reader, each under its passage, as markdown
  chiron page URL                      read a page on the web here: its article goes
                                       on the shelf, to highlight and ask about
  chiron follow URL                    follow a blog by its Atom or RSS feed; its
                                       posts become the chapters of a shelf card
  chiron feeds [-check]                the blogs followed; -check asks them what is new
  chiron teach -title T (-brief B | -brief-file F) [-slug S] [-source NAME ...]
                                       a book from a brief; -source names the open
                                       text to start from (first) and to interleave
` + writeUsage + accessUsage + `
Replies are JSON except shelf (a table), read and comments (text). Exit 1 on failure.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cfg, err := devconfig.Load()
	if err != nil {
		fail(err)
	}
	c := &client{&bookclient.Client{
		URL: cfg.BookURL(), Shared: strings.TrimRight(cfg.URL, "/"), Key: cfg.Key, HTTP: &http.Client{Timeout: 10 * time.Minute},
		Log: func(format string, args ...any) { fmt.Fprintf(os.Stderr, "chiron: "+format+"\n", args...) },
	}}
	out, err := run(c, os.Args[1], os.Args[2:], os.Stdin)
	if out != "" {
		fmt.Print(out)
		if !strings.HasSuffix(out, "\n") {
			fmt.Println()
		}
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "chiron: %v\n", err)
	if errors.Is(err, errUsage) {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	os.Exit(1)
}

var errUsage = errors.New("usage")

// run is the whole command surface; main only adds the config and the exit
// code, so tests drive it against a server of their own.
func run(c *client, cmd string, args []string, stdin io.Reader) (string, error) {
	switch cmd {
	case "shelf":
		return c.shelf()
	case "capture":
		return c.capture(args, stdin)
	case "plan":
		return c.plan(args)
	case "build":
		return c.build(args)
	case "discard":
		return c.discard(args)
	case "delete":
		return c.delete(args)
	case "status":
		return c.status(args)
	case "wait":
		return c.wait(args)
	case "read":
		return c.read(args)
	case "comments":
		return c.comments(args)
	case "page":
		return c.page(args)
	case "follow":
		return c.follow(args)
	case "feeds":
		return c.feeds(args)
	case "teach":
		return c.teach(args)
	case "write":
		return c.write(args)
	case "pdf":
		return c.pdf(args)
	case "shelve":
		return c.shelve(args)
	case "replace":
		return c.replace(args)
	case "refetch":
		return c.refetch(args)
	case "text":
		return c.text(args)
	case "invite":
		return c.invite(args)
	case "devices":
		return c.devices()
	case "revoke":
		return c.revoke(args)
	default:
		return "", fmt.Errorf("%w: unknown command %q", errUsage, cmd)
	}
}

// The book server's client, with the command surface on top.
type client struct {
	*bookclient.Client
}

func pretty(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b) + "\n"
}

func (c *client) shelf() (string, error) {
	s, err := c.Shelf()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, r := range s.Subjects {
		fmt.Fprintf(&b, "%-44s %-8s %-28s %s\n", r.ID, r.Kind, bookclient.Where(r, s.Active), r.Title)
	}
	return b.String(), nil
}

func flags(name string, args []string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// textOf is the passage: -text, the contents of -file, or stdin.
func textOf(text, file string, stdin io.Reader) (string, error) {
	switch {
	case text != "" && file != "":
		return "", fmt.Errorf("%w: give -text or -file, not both", errUsage)
	case text != "":
		return text, nil
	case file != "":
		b, err := os.ReadFile(file)
		return string(b), err
	default:
		b, err := io.ReadAll(stdin)
		return string(b), err
	}
}

func (c *client) capture(args []string, stdin io.Reader) (string, error) {
	fs := flags("capture", args)
	scale := fs.String("scale", "", "summary, detail, primer or book")
	prompt := fs.String("prompt", "", "what you want to know, or what to make of it")
	title := fs.String("title", "", "a title for the primer or the book")
	url := fs.String("url", "", "where the passage came from")
	app := fs.String("app", "", "the app it came from")
	text := fs.String("text", "", "the passage")
	file := fs.String("file", "", "a file holding the passage")
	if err := fs.Parse(args); err != nil {
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	if *scale == "" || *prompt == "" {
		return "", fmt.Errorf("%w: capture needs -scale and -prompt", errUsage)
	}
	passage, err := textOf(*text, *file, stdin)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(passage) == "" {
		return "", fmt.Errorf("%w: nothing to capture", errUsage)
	}
	var out map[string]any
	err = c.Call("POST", "/primer/capture", map[string]any{
		"text": passage, "prompt": *prompt, "scale": *scale, "title": *title,
		"source_url": *url, "source_app": *app,
	}, &out)
	if err != nil {
		return "", err
	}
	return pretty(out), nil
}

func idOf(fs *flag.FlagSet, args []string) (string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", fmt.Errorf("%w: %s needs a subject id", errUsage, fs.Name())
	}
	if err := fs.Parse(args[1:]); err != nil {
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	return args[0], nil
}

func (c *client) plan(args []string) (string, error) {
	fs := flags("plan", args)
	say := fs.String("say", "", "your answer to the tutor")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	var out map[string]any
	if *say != "" {
		err = c.Call("POST", "/primer/"+id+"/plan", map[string]string{"text": *say}, &out)
	} else {
		err = c.Call("GET", "/primer/"+id+"/plan", nil, &out)
	}
	if err != nil {
		return "", err
	}
	return pretty(out), nil
}

func briefOf(brief, file string) (string, error) {
	switch {
	case brief != "" && file != "":
		return "", fmt.Errorf("%w: give -brief or -brief-file, not both", errUsage)
	case file != "":
		b, err := os.ReadFile(file)
		return string(b), err
	default:
		return brief, nil
	}
}

func (c *client) build(args []string) (string, error) {
	fs := flags("build", args)
	brief := fs.String("brief", "", "the brief for the writer")
	briefFile := fs.String("brief-file", "", "a file holding the brief")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	b, err := briefOf(*brief, *briefFile)
	if err != nil {
		return "", err
	}
	var body any
	if strings.TrimSpace(b) != "" {
		body = map[string]string{"brief": b}
	}
	var out map[string]any
	if err := c.Call("POST", "/primer/"+id+"/build", body, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

func (c *client) discard(args []string) (string, error) {
	fs := flags("discard", args)
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	var out map[string]any
	if err := c.Call("POST", "/primer/"+id+"/discard", nil, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

// status: the shelf decides what the id is. A draft shows its plan, a
// book being generated its job, anything else its row; the shelf is asked
// first so a wrong guess does not log a miss on the server.
// delete takes a primer, or a book built here, off the shelf for good.
// Each has its own route; the shelf says which the row is.
func (c *client) delete(args []string) (string, error) {
	fs := flags("delete", args)
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	route := "/primer/" + id
	if rows, err := c.Shelf(); err == nil {
		for _, r := range rows.Subjects {
			if r.ID == id && r.Kind == "book" {
				route = "/subjects/" + id
			}
		}
	}
	var out json.RawMessage
	if err := c.Call("DELETE", route, nil, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

func (c *client) status(args []string) (string, error) {
	fs := flags("status", args)
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	s, err := c.Shelf()
	if err != nil {
		return "", err
	}
	var out map[string]any
	for _, r := range s.Subjects {
		if r.ID != id {
			continue
		}
		if r.Status != "" && r.Status != "ready" {
			if err := c.Call("GET", "/primer/"+id+"/plan", nil, &out); err == nil {
				return pretty(out), nil
			}
		}
		return pretty(r), nil
	}
	if err := c.Call("GET", "/teach/jobs?slug="+id, nil, &out); err == nil {
		return pretty(out), nil
	}
	return "", fmt.Errorf("no subject %q", id)
}

// wait polls the shelf until the subject is ready or failed. A book draft
// hands over to the book it builds: the draft's row goes when the book is
// on the shelf, so the wait follows it there.
func (c *client) wait(args []string) (string, error) {
	fs := flags("wait", args)
	timeout := fs.Duration("timeout", 45*time.Minute, "how long to wait")
	every := fs.Duration("every", 5*time.Second, "how often to look")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	book := ""
	last := ""
	for {
		s, err := c.Shelf()
		if err != nil {
			return "", err
		}
		var found *bookclient.Row
		for i := range s.Subjects {
			if s.Subjects[i].ID == id {
				found = &s.Subjects[i]
			}
		}
		if found == nil && book != "" {
			for i := range s.Subjects {
				if s.Subjects[i].ID == book {
					found = &s.Subjects[i]
				}
			}
		}
		if found == nil {
			// Not a shelf row: a book being generated from a brief has only
			// its job until it registers.
			var job struct {
				Slug  string `json:"slug"`
				Stage string `json:"stage"`
				Done  int    `json:"units_done"`
				Total int    `json:"units_total"`
				Error string `json:"error"`
			}
			if err := c.Call("GET", "/teach/jobs?slug="+id, nil, &job); err != nil {
				return "", fmt.Errorf("no subject %q on the shelf and no job for it", id)
			}
			switch job.Stage {
			case "failed":
				return pretty(job), fmt.Errorf("%s failed: %s", id, job.Error)
			case "ready":
				found = &bookclient.Row{ID: id, Kind: "book"}
			default:
				line := fmt.Sprintf("%s, %d/%d units", job.Stage, job.Done, job.Total)
				if line != last {
					fmt.Fprintf(os.Stderr, "chiron: %s is %s\n", id, line)
					last = line
				}
				select {
				case <-ctx.Done():
					return pretty(job), fmt.Errorf("still %s after %v", job.Stage, *timeout)
				case <-time.After(*every):
				}
				continue
			}
		}
		if found.Book != "" {
			book = found.Book
		}
		switch found.Status {
		case "failed":
			return pretty(found), fmt.Errorf("%s failed: %s", found.ID, found.Error)
		case "", "ready":
			return pretty(found), nil
		}
		if line := bookclient.Where(*found, s.Active); line != last {
			fmt.Fprintf(os.Stderr, "chiron: %s is %s\n", found.ID, line)
			last = line
		}
		select {
		case <-ctx.Done():
			return pretty(found), fmt.Errorf("still %s after %v", found.Status, *timeout)
		case <-time.After(*every):
		}
	}
}

// page sends a URL to be read here, and prints the card it became.
func (c *client) page(args []string) (string, error) {
	return c.sendLink("page", "/readings/page", args)
}

// follow subscribes to a blog, and prints the card it became.
func (c *client) follow(args []string) (string, error) {
	return c.sendLink("follow", "/feeds", args)
}

func (c *client) sendLink(name, path string, args []string) (string, error) {
	fs := flags(name, args)
	url, err := idOf(fs, args)
	if err != nil {
		return "", fmt.Errorf("%w: %s needs a URL", errUsage, name)
	}
	var out json.RawMessage
	if err := c.Call("POST", path, map[string]any{"url": url}, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

// feeds lists the blogs followed, or asks them what is new.
func (c *client) feeds(args []string) (string, error) {
	fs := flags("feeds", args)
	check := fs.Bool("check", false, "ask every blog what is new, now")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	var out json.RawMessage
	if *check {
		if err := c.Call("POST", "/feeds/refresh?force=1", nil, &out); err != nil {
			return "", err
		}
		return pretty(out), nil
	}
	if err := c.Call("GET", "/feeds", nil, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

func (c *client) read(args []string) (string, error) {
	fs := flags("read", args)
	unit := fs.String("unit", "", "a unit of a book; the current one when empty")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	ch, err := c.Chapter(id, *unit)
	if err != nil {
		return "", err
	}
	return ch.Markdown(), nil
}

// comments prints what the reader said, with the comment tool, about
// passages of a chapter, each under the words it is about.
func (c *client) comments(args []string) (string, error) {
	fs := flags("comments", args)
	unit := fs.String("unit", "", "a unit of a book; the current one when empty")
	id, err := idOf(fs, args)
	if err != nil {
		return "", err
	}
	return c.Comments(id, *unit)
}

func (c *client) teach(args []string) (string, error) {
	fs := flags("teach", args)
	title := fs.String("title", "", "the book's title")
	slug := fs.String("slug", "", "its id on the shelf; from the title when empty")
	brief := fs.String("brief", "", "what the book should teach, and to whom")
	briefFile := fs.String("brief-file", "", "a file holding the brief")
	var srcs multi
	fs.Var(&srcs, "source", "an open text to build from; repeat for interleaves")
	planOnly := fs.Bool("plan-only", false, "write the syllabus and stop; the same command again authors from it")
	if err := fs.Parse(args); err != nil {
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	b, err := briefOf(*brief, *briefFile)
	if err != nil {
		return "", err
	}
	if *title == "" || strings.TrimSpace(b) == "" {
		return "", fmt.Errorf("%w: teach needs -title and a brief", errUsage)
	}
	if *slug == "" {
		*slug = *title
	}
	body := map[string]any{"slug": *slug, "title": *title, "brief": b}
	if len(srcs) > 0 {
		body["sources"] = []string(srcs)
	}
	if *planOnly {
		body["plan_only"] = true
	}
	var out map[string]any
	if err := c.Call("POST", "/teach/create", body, &out); err != nil {
		return "", err
	}
	return pretty(out), nil
}

// multi is a repeatable string flag.
type multi []string

func (m *multi) String() string     { return strings.Join(*m, ", ") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }
