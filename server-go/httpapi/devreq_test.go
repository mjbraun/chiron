package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mjbraun/personal-apps/sprite/devreq"
)

// "Request a change" in the app: the text, the app's state and a
// screenshot go in; the request comes back queued, and the list shows
// every request newest first with what the agent has said so far.
func TestAChangeRequestIsQueuedAndListed(t *testing.T) {
	s := newServer(t, "sekrit")
	s.requestsDir = t.TempDir()

	png := base64.StdEncoding.EncodeToString([]byte("PNG"))
	w := do(t, s, "POST", "/dev/chiron/requests", `{"text":"the pen is too thin","state":{"screen":"reading","unit":"u3"},"screenshot_png_b64":"`+png+`"}`, "sekrit")
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var r devreq.Request
	json.Unmarshal(w.Body.Bytes(), &r)
	if r.Status != devreq.Queued || r.Text != "the pen is too thin" || !strings.HasPrefix(r.ID, "req-") || r.Screenshot == "" {
		t.Errorf("created = %s", w.Body)
	}
	if w := do(t, s, "POST", "/dev/chiron/requests", `{"text":"  "}`, "sekrit"); w.Code != 422 {
		t.Errorf("empty request: %d %s", w.Code, w.Body)
	}
	do(t, s, "POST", "/dev/chiron/requests", `{"text":"and bluer"}`, "sekrit")

	w = do(t, s, "GET", "/dev/chiron/requests", "", "sekrit")
	var list []devreq.Request
	json.Unmarshal(w.Body.Bytes(), &list)
	if w.Code != 200 || len(list) != 2 || list[0].Text != "and bluer" {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	if len(list[1].State) == 0 {
		t.Error("the state travels with the request")
	}

	w = do(t, s, "GET", "/dev/chiron/requests/"+r.ID, "", "sekrit")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"the pen is too thin"`) {
		t.Errorf("get: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "GET", "/dev/chiron/requests/req-nonesuch", "", "sekrit"); w.Code != 404 {
		t.Errorf("missing: %d", w.Code)
	}
	if w := do(t, s, "GET", "/dev/chiron/requests", "", ""); w.Code != 401 {
		t.Errorf("without the key: %d", w.Code)
	}
	// Only a project the config names has a queue.
	if w := do(t, s, "POST", "/dev/stylish/requests", `{"text":"a sizes column"}`, "sekrit"); w.Code != 404 {
		t.Errorf("unknown project: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "GET", "/dev/stylish/requests", "", "sekrit"); w.Code != 404 {
		t.Errorf("unknown project list: %d", w.Code)
	}
}

// A request the app sends again under the id it gave it (the reply to
// the first sending was lost) comes back as the request already queued.
func TestAChangeRequestSentTwiceIsQueuedOnce(t *testing.T) {
	s := newServer(t, "sekrit")
	s.requestsDir = t.TempDir()
	body := `{"text":"the pen is too thin","client_id":"kept-1a2b3c4d"}`
	w := do(t, s, "POST", "/dev/chiron/requests", body, "sekrit")
	var first devreq.Request
	json.Unmarshal(w.Body.Bytes(), &first)
	w = do(t, s, "POST", "/dev/chiron/requests", body, "sekrit")
	var again devreq.Request
	json.Unmarshal(w.Body.Bytes(), &again)
	if w.Code != 200 || again.ID != first.ID || first.ID == "" {
		t.Errorf("sent twice: %d %s, first %s", w.Code, w.Body, first.ID)
	}
	w = do(t, s, "GET", "/dev/chiron/requests", "", "sekrit")
	var list []devreq.Request
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 1 {
		t.Errorf("list: %s", w.Body)
	}
}

// The app answers a request the agent stopped to ask about.
func TestAnAnswerGoesToAWaitingRequest(t *testing.T) {
	s := newServer(t, "sekrit")
	s.requestsDir = t.TempDir()
	store := devreq.Open(filepath.Join(s.requestsDir, "chiron"))
	r, _ := store.Create("make the shelf nicer", nil, nil)

	if w := do(t, s, "POST", "/dev/chiron/requests/"+r.ID+"/answer", `{"answer":"denser"}`, "sekrit"); w.Code != 409 {
		t.Errorf("not waiting: %d %s", w.Code, w.Body)
	}
	r.Status, r.Question = devreq.Waiting, "Denser, or covers?"
	store.Save(r)
	if w := do(t, s, "POST", "/dev/chiron/requests/"+r.ID+"/answer", `{"answer":" "}`, "sekrit"); w.Code != 422 {
		t.Errorf("empty answer: %d %s", w.Code, w.Body)
	}
	w := do(t, s, "POST", "/dev/chiron/requests/"+r.ID+"/answer", `{"answer":"Denser."}`, "sekrit")
	var got devreq.Request
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 200 || got.Status != devreq.Queued || len(got.Thread) != 1 || got.Thread[0].Answer != "Denser." {
		t.Errorf("answer: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "POST", "/dev/chiron/requests/req-nonesuch/answer", `{"answer":"x"}`, "sekrit"); w.Code != 404 {
		t.Errorf("missing: %d", w.Code)
	}
}
