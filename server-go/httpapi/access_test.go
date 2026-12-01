package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/mjbraun/personal-apps/sprite/auth"
	"github.com/mjbraun/personal-apps/sprite/devagent"
	"github.com/mjbraun/personal-apps/sprite/devreq"
)

func newAccessServer(t *testing.T) *Server {
	t.Helper()
	s := newServer(t, "rootkey")
	s.devices = auth.OpenStore(t.TempDir())
	s.requestsDir = t.TempDir()
	s.cfg.Projects["stylish"] = devagent.Project{Repo: "/repo", Brief: devagent.Brief{Name: "Stylish"}}
	return s
}

type issuedReply struct {
	Token  string      `json:"token"`
	Device auth.Device `json:"device"`
}

func reply[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	return v
}

// invited walks an invite from an owner to a new device and returns the
// device's token.
func invited(t *testing.T, s *Server, by, body, name, app string) issuedReply {
	t.Helper()
	w := do(t, s, "POST", "/auth/invites", body, by)
	if w.Code != 200 {
		t.Fatalf("invite: %d %s", w.Code, w.Body)
	}
	inv := reply[struct {
		Code string `json:"code"`
	}](t, w)
	w = do(t, s, "POST", "/auth/enrol", `{"code":"`+inv.Code+`","name":"`+name+`","app":"`+app+`"}`, "")
	if w.Code != 200 {
		t.Fatalf("enrol: %d %s", w.Code, w.Body)
	}
	return reply[issuedReply](t, w)
}

// A device that still holds the root key trades it for a token of its
// own, once, and from then on is an owner's device like any other.
func TestTheRootKeyIsTradedForADeviceToken(t *testing.T) {
	s := newAccessServer(t)
	w := do(t, s, "POST", "/auth/devices", `{"name":"Matt's iPad","app":"chiron"}`, "rootkey")
	if w.Code != 200 {
		t.Fatalf("trade: %d %s", w.Code, w.Body)
	}
	got := reply[issuedReply](t, w)
	if !auth.IsDeviceToken(got.Token) || got.Device.User != auth.RootUser || got.Device.Scopes[0] != auth.ScopeOwner {
		t.Fatalf("issued %s", w.Body)
	}
	if w := do(t, s, "GET", "/subjects", "", got.Token); w.Code != 200 {
		t.Errorf("the book with the device's token: %d", w.Code)
	}
	// Only the root key issues outright: an owner's device invites.
	if w := do(t, s, "POST", "/auth/devices", `{"name":"another","app":"chiron"}`, got.Token); w.Code != 403 {
		t.Errorf("a device issuing a token: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "POST", "/auth/devices", `{"name":"","app":"chiron"}`, "rootkey"); w.Code != 422 {
		t.Errorf("a device with no name: %d", w.Code)
	}
}

func TestAnOwnerInvitesAndTheInviteIsTradedWithNoKey(t *testing.T) {
	s := newAccessServer(t)
	owner := invited(t, s, "rootkey", `{"user":"matt","scopes":["owner"]}`, "iPad", "chiron")
	if owner.Device.User != "matt" {
		t.Fatalf("owner device %+v", owner.Device)
	}
	// An owner's device invites the next one; with no user named, its own.
	phone := invited(t, s, owner.Token, `{"scopes":["owner"]}`, "iPhone", "chiron")
	if phone.Device.User != "matt" {
		t.Errorf("the next device is %q's", phone.Device.User)
	}
	if w := do(t, s, "POST", "/auth/enrol", `{"code":"0000","name":"x","app":"chiron"}`, ""); w.Code != 403 {
		t.Errorf("a made-up code: %d", w.Code)
	}
	if w := do(t, s, "POST", "/auth/invites", `{"user":"x","scopes":["all"]}`, "rootkey"); w.Code != 422 {
		t.Errorf("a made-up scope: %d", w.Code)
	}
	if w := do(t, s, "POST", "/auth/invites", `{"user":"x","scopes":["nonesuch:request"]}`, "rootkey"); w.Code != 422 {
		t.Errorf("a project the server does not have: %d", w.Code)
	}

	w := do(t, s, "GET", "/auth/devices", "", owner.Token)
	list := reply[struct {
		Devices []auth.Device `json:"devices"`
	}](t, w)
	if w.Code != 200 || len(list.Devices) != 2 || list.Devices[0].Hash != "" {
		t.Fatalf("devices: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "DELETE", "/auth/devices/"+phone.Device.ID, "", owner.Token); w.Code != 204 {
		t.Errorf("revoke: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, "GET", "/subjects", "", phone.Token); w.Code != 401 {
		t.Errorf("a revoked device: %d", w.Code)
	}
	if w := do(t, s, "DELETE", "/auth/devices/"+phone.Device.ID, "", owner.Token); w.Code != 404 {
		t.Errorf("revoke twice: %d", w.Code)
	}
}

func TestADeviceReadsItsOwnRecordAndGivesItsTokenUp(t *testing.T) {
	s := newAccessServer(t)
	anna := invited(t, s, "rootkey", `{"user":"Anna","scopes":["stylish:request"]}`, "Anna's iPhone", "stylish")
	w := do(t, s, "GET", "/auth/me", "", anna.Token)
	me := reply[struct {
		User   string       `json:"user"`
		Owner  bool         `json:"owner"`
		Scopes []string     `json:"scopes"`
		Device *auth.Device `json:"device"`
	}](t, w)
	if w.Code != 200 || me.User != "Anna" || me.Owner || me.Device == nil || me.Device.ID != anna.Device.ID || len(me.Scopes) != 1 {
		t.Fatalf("me: %d %s", w.Code, w.Body)
	}
	w = do(t, s, "GET", "/auth/me", "", "rootkey")
	root := reply[struct {
		Owner  bool         `json:"owner"`
		Device *auth.Device `json:"device"`
	}](t, w)
	if !root.Owner || root.Device != nil {
		t.Errorf("root's me: %s", w.Body)
	}
	if w := do(t, s, "DELETE", "/auth/me", "", anna.Token); w.Code != 204 {
		t.Errorf("sign out: %d", w.Code)
	}
	if w := do(t, s, "GET", "/auth/me", "", anna.Token); w.Code != 401 {
		t.Errorf("after signing out: %d", w.Code)
	}
}

// A household member's device files Stylish requests and nothing else,
// and sees its own user's requests, not the owner's.
func TestAMemberReachesOnlyTheirOwnRequests(t *testing.T) {
	s := newAccessServer(t)
	anna := invited(t, s, "rootkey", `{"user":"Anna","scopes":["stylish:request"]}`, "Anna's iPhone", "stylish")

	for _, c := range []struct{ method, path string }{
		{"GET", "/subjects"}, {"GET", "/dev/chiron/requests"}, {"POST", "/agent/pubkey"},
		{"POST", "/auth/invites"}, {"GET", "/auth/devices"}, {"GET", "/builds/chiron/latest"},
	} {
		if w := do(t, s, c.method, c.path, "", anna.Token); w.Code != 403 {
			t.Errorf("%s %s as a member: %d", c.method, c.path, w.Code)
		}
	}

	w := do(t, s, "POST", "/dev/stylish/requests", `{"text":"a kids' size chart"}`, anna.Token)
	hers := reply[devreq.Request](t, w)
	if w.Code != 200 || hers.User != "Anna" || hers.Device != "Anna's iPhone" {
		t.Fatalf("her request: %d %s", w.Code, w.Body)
	}
	w = do(t, s, "POST", "/dev/stylish/requests", `{"text":"bigger photos"}`, "rootkey")
	his := reply[devreq.Request](t, w)
	if his.User != auth.RootUser {
		t.Errorf("the owner's request is %q's", his.User)
	}

	if list := reply[[]devreq.Request](t, do(t, s, "GET", "/dev/stylish/requests", "", anna.Token)); len(list) != 1 || list[0].ID != hers.ID {
		t.Errorf("her list: %+v", list)
	}
	if list := reply[[]devreq.Request](t, do(t, s, "GET", "/dev/stylish/requests", "", "rootkey")); len(list) != 2 {
		t.Errorf("the owner's list has %d", len(list))
	}
	if w := do(t, s, "GET", "/dev/stylish/requests/"+his.ID, "", anna.Token); w.Code != 404 {
		t.Errorf("his request, read by her: %d", w.Code)
	}
	if w := do(t, s, "GET", "/dev/stylish/requests/"+hers.ID, "", anna.Token); w.Code != 200 {
		t.Errorf("her request, read by her: %d", w.Code)
	}

	// The agent asks about each; she answers hers and cannot answer his.
	store := devreq.Open(s.requestsDir + "/stylish")
	for _, id := range []string{hers.ID, his.ID} {
		r, _ := store.Get(id)
		r.Status, r.Question = devreq.Waiting, "which chart?"
		store.Save(r)
	}
	if w := do(t, s, "POST", "/dev/stylish/requests/"+his.ID+"/answer", `{"answer":"mine"}`, anna.Token); w.Code != 404 {
		t.Errorf("his question, answered by her: %d", w.Code)
	}
	if w := do(t, s, "POST", "/dev/stylish/requests/"+hers.ID+"/answer", `{"answer":"the EU one"}`, anna.Token); w.Code != 200 {
		t.Errorf("her question, answered by her: %d %s", w.Code, w.Body)
	}
	// A request sent again under another user's client id is not handed over.
	do(t, s, "POST", "/dev/stylish/requests", `{"text":"his","client_id":"c1"}`, "rootkey")
	w = do(t, s, "POST", "/dev/stylish/requests", `{"text":"hers","client_id":"c1"}`, anna.Token)
	if got := reply[devreq.Request](t, w); got.Text != "hers" || got.User != "Anna" {
		t.Errorf("a client id shared across users: %s", w.Body)
	}
}

// A server run open, with no key, has no devices to enrol.
func TestAnOpenServerHasNoDevices(t *testing.T) {
	s := newServer(t, "")
	if w := do(t, s, "POST", "/auth/devices", `{"name":"iPad","app":"chiron"}`, ""); w.Code != 404 {
		t.Errorf("trade on an open server: %d", w.Code)
	}
	if w := do(t, s, "POST", "/dev/chiron/requests", `{"text":"x"}`, ""); w.Code != 200 {
		t.Errorf("a request on an open server: %d %s", w.Code, w.Body)
	}
}
