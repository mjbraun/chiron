package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mjbraun/chiron/server/bookclient"
)

// The sprite's devices from a shell, with the root key: the way the first
// device is let in, and the way back in when every device is lost.
func accessClient(t *testing.T) (*client, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		b, _ := json.Marshal(body)
		asked = append(asked, r.Method+" "+r.URL.Path+" "+string(b))
		switch {
		case r.Method == "POST" && r.URL.Path == "/shared/auth/invites":
			json.NewEncoder(w).Encode(map[string]any{"code": "c0de", "expires_at": "2031-01-05T12:15:00Z"})
		case r.Method == "GET" && r.URL.Path == "/shared/auth/devices":
			json.NewEncoder(w).Encode(map[string]any{"devices": []map[string]any{
				{"id": "ab12", "user": "matt", "name": "Matt's iPad", "app": "chiron", "scopes": []string{"owner"}, "created_at": "2031-01-05T12:00:00Z"},
				{"id": "cd34", "user": "Anna", "name": "Anna's iPhone", "app": "stylish", "scopes": []string{"stylish:request"}, "created_at": "2031-01-06T12:00:00Z"},
			}})
		case r.Method == "DELETE" && r.URL.Path == "/shared/auth/devices/cd34":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"detail":"no such thing"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return &client{&bookclient.Client{URL: srv.URL + "/chiron", Shared: srv.URL + "/shared", Key: "rootkey", HTTP: srv.Client()}}, &asked
}

func TestInvitePrintsASetupLinkForAnOwnersDevice(t *testing.T) {
	c, asked := accessClient(t)
	out, err := run(c, "invite", []string{"-user", "matt"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*asked)[0] != `POST /shared/auth/invites {"scopes":["owner"],"user":"matt"}` {
		t.Errorf("asked %q", (*asked)[0])
	}
	want := "chiron://server?url=" + strings.ReplaceAll(strings.ReplaceAll(c.Shared, ":", "%3A"), "/", "%2F") + "&invite=c0de"
	if !strings.Contains(out, want) || !strings.Contains(out, "2031-01-05T12:15:00Z") {
		t.Errorf("out %q, want the link %q and when it ends", out, want)
	}
}

func TestInviteForAMemberCarriesTheProjectsScopeAndItsAppsLink(t *testing.T) {
	c, asked := accessClient(t)
	out, err := run(c, "invite", []string{"-user", "Anna", "-member", "stylish"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*asked)[0] != `POST /shared/auth/invites {"scopes":["stylish:request"],"user":"Anna"}` {
		t.Errorf("asked %q", (*asked)[0])
	}
	if !strings.Contains(out, "stylish://server?url=") || !strings.Contains(out, "&invite=c0de") {
		t.Errorf("out %q", out)
	}
	// A member is somebody: the owner's name is not lent to them.
	if _, err := run(c, "invite", []string{"-member", "stylish"}, nil); err == nil {
		t.Error("a member with no name was invited")
	}
}

func TestDevicesListsAndRevokeTakesOneBack(t *testing.T) {
	c, asked := accessClient(t)
	out, err := run(c, "devices", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ab12", "Matt's iPad", "owner", "cd34", "Anna", "stylish:request"} {
		if !strings.Contains(out, want) {
			t.Errorf("devices lacks %q:\n%s", want, out)
		}
	}
	if _, err := run(c, "revoke", []string{"cd34"}, nil); err != nil {
		t.Fatal(err)
	}
	if last := (*asked)[len(*asked)-1]; !strings.HasPrefix(last, "DELETE /shared/auth/devices/cd34") {
		t.Errorf("asked %q", last)
	}
	if _, err := run(c, "revoke", []string{"nope"}, nil); err == nil {
		t.Error("revoking a device that is not there said nothing")
	}
}
