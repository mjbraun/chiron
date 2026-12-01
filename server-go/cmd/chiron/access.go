package main

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/mjbraun/personal-apps/sprite/auth"
)

const accessUsage = `  chiron invite [-user U] [-member PROJECT] [-url PUBLIC]
                                       a setup link for one more device, good once
                                       and for a quarter of an hour: an owner's, or
                                       with -member a device that reaches only that
                                       project's change requests, as user U
  chiron devices                       the devices let in, and for whom
  chiron revoke DEVICE                 take a device's token back
`

// invite prints the link a device opens (or the QR made from it) to be
// let in. The link names the app that takes it: Chiron for an owner's
// device, the project's own app for a member's.
func (c *client) invite(args []string) (string, error) {
	fs := flags("invite", args)
	user := fs.String("user", "", "whose device it is; the owner's when empty")
	member := fs.String("member", "", "a project: the device reaches its change requests and nothing else")
	public := fs.String("url", "", "the sprite's public address, when the config's is not it")
	if err := fs.Parse(args); err != nil {
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	scheme, scopes := "chiron", []string{auth.ScopeOwner}
	if *member != "" {
		if *user == "" {
			return "", fmt.Errorf("%w: a member's device needs -user", errUsage)
		}
		scheme, scopes = *member, []string{auth.RequestScope(*member)}
	}
	var out struct {
		Code      string `json:"code"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := c.CallShared("POST", "/auth/invites", map[string]any{"user": *user, "scopes": scopes}, &out); err != nil {
		return "", err
	}
	address := strings.TrimRight(*public, "/")
	if address == "" {
		address = c.Shared
	}
	return fmt.Sprintf("%s://server?url=%s&invite=%s\ngood once, until %s\n", scheme, url.QueryEscape(address), out.Code, out.ExpiresAt), nil
}

func (c *client) devices() (string, error) {
	var out struct {
		Devices []auth.Device `json:"devices"`
	}
	if err := c.CallShared("GET", "/auth/devices", nil, &out); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, d := range out.Devices {
		fmt.Fprintf(&b, "%-18s %-12s %-10s %-24s %-28s %s\n", d.ID, d.User, d.App, strings.Join(d.Scopes, ","), d.Name, d.CreatedAt.Format("2006-01-02"))
	}
	return b.String(), nil
}

func (c *client) revoke(args []string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("%w: revoke needs a device's id", errUsage)
	}
	return "", c.CallShared("DELETE", "/auth/devices/"+url.PathEscape(args[0]), nil, nil)
}
