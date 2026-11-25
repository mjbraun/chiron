package personal

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mjbraun/chiron/server/bookclient"
)

// ChironPack is the bookshelf in Claude: what is on it, the text of a
// primer or a chapter, the comments the reader left, and a passage sent in
// to become something. It speaks to the book server with the server's own
// key, so the book server knows nothing of MCP.
type ChironPack struct {
	Book *bookclient.Client
}

func (ChironPack) Name() string     { return "chiron" }
func (ChironPack) Scopes() []string { return []string{"chiron:read", "chiron:write"} }

type readIn struct {
	ID   string `json:"id" jsonschema:"the subject's id, as chiron_shelf lists it"`
	Unit string `json:"unit,omitempty" jsonschema:"a unit of a book; the one the reader is on when empty"`
}

type captureIn struct {
	Text      string `json:"text" jsonschema:"the passage: the words to explain or to build from"`
	Prompt    string `json:"prompt" jsonschema:"what the reader wants to know about it, or what to make of it"`
	Scale     string `json:"scale" jsonschema:"summary (a paragraph), detail (a page), primer (a few pages, planned with the reader first) or book"`
	Title     string `json:"title,omitempty" jsonschema:"a title for a primer or a book"`
	SourceURL string `json:"source_url,omitempty" jsonschema:"where the passage came from"`
}

func (p ChironPack) Register(s *sdk.Server, has func(string) bool) {
	if has("chiron:read") {
		sdk.AddTool(s, &sdk.Tool{Name: "chiron_shelf", Description: "Everything on Matt's Chiron bookshelf: books, primers, saved pages and followed blogs, with where he stands in each. Ids here are what chiron_read and chiron_comments take."},
			func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
				shelf, err := p.Book.Shelf()
				if err != nil {
					return nil, nil, err
				}
				var b strings.Builder
				for _, r := range shelf.Subjects {
					fmt.Fprintf(&b, "- %s (%s, %s): %s\n", r.ID, r.Kind, bookclient.Where(r, shelf.Active), r.Title)
				}
				if b.Len() == 0 {
					b.WriteString("The shelf is empty.\n")
				}
				return text(b.String()), nil, nil
			})
		sdk.AddTool(s, &sdk.Tool{Name: "chiron_read", Description: "The text of a primer, or of one unit of a book or a saved page, as Chiron wrote it for Matt."},
			func(ctx context.Context, req *sdk.CallToolRequest, in readIn) (*sdk.CallToolResult, any, error) {
				ch, err := p.Book.Chapter(in.ID, in.Unit)
				if err != nil {
					return nil, nil, err
				}
				return text(ch.Markdown()), nil, nil
			})
		sdk.AddTool(s, &sdk.Tool{Name: "chiron_comments", Description: "The comments Matt left on a primer or a unit, each under the passage it is about: remarks he meant for another reader."},
			func(ctx context.Context, req *sdk.CallToolRequest, in readIn) (*sdk.CallToolResult, any, error) {
				md, err := p.Book.Comments(in.ID, in.Unit)
				if err != nil {
					return nil, nil, err
				}
				return text(md), nil, nil
			})
	}
	if has("chiron:write") {
		sdk.AddTool(s, &sdk.Tool{Name: "chiron_capture", Description: "Send a passage to Chiron to become a summary, a detail, a primer or a book on Matt's shelf. A primer or a book starts a planning conversation Matt finishes in the app."},
			func(ctx context.Context, req *sdk.CallToolRequest, in captureIn) (*sdk.CallToolResult, any, error) {
				out, err := p.Book.Capture(bookclient.Capture{Text: in.Text, Prompt: in.Prompt, Scale: in.Scale, Title: in.Title, SourceURL: in.SourceURL, SourceApp: "Claude"})
				if err != nil {
					return nil, nil, err
				}
				return text(pretty(out)), nil, nil
			})
	}
}

// RequestsPack is "ask for a change" for every app the sprite builds: a
// request filed from a conversation in Claude goes to the development
// agent the way one from the app's own wrench does.
type RequestsPack struct {
	Book     *bookclient.Client
	Projects []string
}

func (RequestsPack) Name() string { return "requests" }

func (p RequestsPack) Scopes() []string {
	var s []string
	for _, project := range p.Projects {
		s = append(s, project+":write")
	}
	return s
}

type requestIn struct {
	Project string `json:"project" jsonschema:"the app to change, by its project name"`
	Text    string `json:"text" jsonschema:"what should change, as a request to the developer: what, where in the app, and why"`
}

func (p RequestsPack) Register(s *sdk.Server, has func(string) bool) {
	var allowed []string
	for _, project := range p.Projects {
		if has(project + ":write") {
			allowed = append(allowed, project)
		}
	}
	if len(allowed) == 0 {
		return
	}
	sdk.AddTool(s, &sdk.Tool{Name: "request_change", Description: "File a change request for one of Matt's apps (" + strings.Join(allowed, ", ") + "). The development agent on the sprite makes the change, the build Mac tests and builds it, and the app offers the build to install. Use it when Matt asks for the app itself to change, not for its contents."},
		func(ctx context.Context, req *sdk.CallToolRequest, in requestIn) (*sdk.CallToolResult, any, error) {
			if !has(in.Project + ":write") {
				return nil, nil, fmt.Errorf("this token may not request changes to %q; it covers %s", in.Project, strings.Join(allowed, ", "))
			}
			out, err := p.Book.RequestChange(in.Project, in.Text)
			if err != nil {
				return nil, nil, err
			}
			return text(pretty(out)), nil, nil
		})
}

func pretty(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}
