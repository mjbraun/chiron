package devagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

// Keeper keeps the machine awake while a request is worked. The sprite
// pauses when no one is connected, and a request's Claude Code, suite and
// deploy freeze with it; a hold stops that until it is released or runs
// out.
type Keeper interface {
	Hold(name string, d time.Duration) error
	Renew(name string, d time.Duration) error
	Release(name string) error
}

// SpriteTasks holds the sprite awake with the runtime's tasks: a named
// task keeps it from pausing until it is deleted or expires. An hour is
// the most one task may ask for; a crashed agent's task expires on its
// own and the sprite sleeps again.
type SpriteTasks struct {
	// Socket is the runtime's API, /.sprite/api.sock on a sprite.
	Socket string
}

func (k SpriteTasks) Hold(name string, d time.Duration) error {
	return k.call("POST", "/v1/tasks", task{Name: name, Expire: int(d.Seconds())})
}

func (k SpriteTasks) Renew(name string, d time.Duration) error {
	return k.call("PUT", "/v1/tasks/"+name, task{Expire: int(d.Seconds())})
}

func (k SpriteTasks) Release(name string) error {
	return k.call("DELETE", "/v1/tasks/"+name, nil)
}

// A task as the API takes it: its expiry in seconds.
type task struct {
	Name   string `json:"name,omitempty"`
	Expire int    `json:"expire"`
}

func (k SpriteTasks) call(method, path string, body any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://sprite"+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", k.Socket)
		}},
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// How long a hold asks for, and how often it is renewed: renewed well
// before it runs out, and short enough that a crashed agent's hold lets
// the sprite sleep soon after.
const (
	holdFor    = 15 * time.Minute
	renewEvery = 5 * time.Minute
)

// KeepAwake holds the machine awake for one piece of work and returns
// what lets it go: a request on the agent, a book's generation or a
// primer's authoring on the server. A nil keeper holds nothing, which is
// the case off the sprite. A hold that cannot be made is logged, not
// fatal: the work still runs, only slower if the sprite pauses. every is
// how often the hold is renewed; zero means renewEvery.
func KeepAwake(k Keeper, name string, every time.Duration) (release func()) {
	if k == nil {
		return func() {}
	}
	if err := k.Hold(name, holdFor); err != nil {
		log.Printf("keep awake: %v", err)
	}
	if every <= 0 {
		every = renewEvery
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if err := k.Renew(name, holdFor); err != nil {
					log.Printf("keep awake: %v", err)
				}
			}
		}
	}()
	return func() {
		close(stop)
		<-done
		if err := k.Release(name); err != nil {
			log.Printf("keep awake: %v", err)
		}
	}
}

// keepAwake holds the machine awake for one request of one project.
func (a *Agent) keepAwake(project, id string) (release func()) {
	return KeepAwake(a.Awake, "request-"+project+"-"+id, a.RenewEvery)
}
