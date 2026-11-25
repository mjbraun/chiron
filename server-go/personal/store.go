package personal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// A Client is a program that registered itself to ask for access: Claude,
// as it does when the connector is added.
type Client struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	RedirectURIs []string  `json:"redirect_uris"`
	CreatedAt    time.Time `json:"created_at"`
}

// A Grant is Matt's approval of one client for some scopes, with the
// tokens that carry it. The tokens are kept hashed; a copy of the state
// directory buys nothing.
type Grant struct {
	ID            string    `json:"id"`
	ClientID      string    `json:"client_id"`
	ClientName    string    `json:"client_name"`
	Scopes        []string  `json:"scopes"`
	AccessHash    string    `json:"access_hash"`
	RefreshHash   string    `json:"refresh_hash"`
	AccessExpires time.Time `json:"access_expires"`
	CreatedAt     time.Time `json:"created_at"`
	LastUsed      time.Time `json:"last_used"`
}

// The clients and grants, as files under the state directory. Pending
// authorizations live only in memory: one that outlives a restart is one
// nobody was looking at.
type store struct {
	dir     string
	clients map[string]*Client
	grants  map[string]*Grant
}

func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &store{dir: dir, clients: map[string]*Client{}, grants: map[string]*Grant{}}
	if err := load(filepath.Join(dir, "clients.json"), &s.clients); err != nil {
		return nil, err
	}
	if err := load(filepath.Join(dir, "grants.json"), &s.grants); err != nil {
		return nil, err
	}
	return s, nil
}

func load(path string, into any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}

func (s *store) save() error {
	if err := write(filepath.Join(s.dir, "clients.json"), s.clients); err != nil {
		return err
	}
	return write(filepath.Join(s.dir, "grants.json"), s.grants)
}

func write(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
