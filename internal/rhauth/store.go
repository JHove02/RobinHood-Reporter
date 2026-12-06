// Package rhauth logs this program in to the Robinhood MCP server with its
// own OAuth client and keeps the resulting credentials on disk so unattended
// runs can refresh access without a browser.
//
// The token grants the "internal" scope, the only one the server offers, and
// that scope can trade. Credentials are therefore stored outside the repo
// (which syncs to OneDrive) in the user's config directory, never in git.
package rhauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/oauth2"
)

// AppDirName is the folder under os.UserConfigDir (%APPDATA% on Windows).
const AppDirName = "robinhood-reporter"

const credentialsFile = "credentials.json"

// Credentials is everything needed to refresh access without a browser.
type Credentials struct {
	Issuer      string           `json:"issuer"`
	ClientID    string           `json:"client_id"`
	AuthURL     string           `json:"auth_url"`
	TokenURL    string           `json:"token_url"`
	AuthStyle   oauth2.AuthStyle `json:"auth_style"`
	RedirectURL string           `json:"redirect_url"`
	Scopes      []string         `json:"scopes"`
	Token       *oauth2.Token    `json:"token"`
}

// OAuthConfig rebuilds the oauth2 config the credentials were issued under.
func (c *Credentials) OAuthConfig() *oauth2.Config {
	return &oauth2.Config{
		ClientID:    c.ClientID,
		Endpoint:    oauth2.Endpoint{AuthURL: c.AuthURL, TokenURL: c.TokenURL, AuthStyle: c.AuthStyle},
		RedirectURL: c.RedirectURL,
		Scopes:      c.Scopes,
	}
}

// Store reads and writes Credentials in a directory.
type Store struct {
	Dir string
	mu  sync.Mutex
}

// DefaultStore returns the store in the user's config directory.
func DefaultStore() (*Store, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate user config dir: %w", err)
	}
	return &Store{Dir: filepath.Join(base, AppDirName)}, nil
}

func (s *Store) path() string { return filepath.Join(s.Dir, credentialsFile) }

// ErrNoCredentials means no login has been completed yet.
var ErrNoCredentials = errors.New("rhauth: no saved credentials; run `go run ./cmd/reporter login`")

// Load returns saved credentials or ErrNoCredentials.
func (s *Store) Load() (*Credentials, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("rhauth: read credentials: %w", err)
	}
	var c Credentials
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("rhauth: parse credentials: %w", err)
	}
	if c.ClientID == "" || c.TokenURL == "" || c.Token == nil {
		return nil, fmt.Errorf("rhauth: saved credentials are incomplete; run login again")
	}
	return &c, nil
}

// Save writes credentials atomically with owner-only permissions.
func (s *Store) Save(c *Credentials) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("rhauth: create config dir: %w", err)
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, credentialsFile+".*.tmp")
	if err != nil {
		return fmt.Errorf("rhauth: write credentials: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("rhauth: write credentials: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path())
}

// persistingSource saves the token whenever the underlying source refreshes
// it, so the newest refresh token survives process exit.
type persistingSource struct {
	base  oauth2.TokenSource
	store *Store
	creds Credentials // template; Token is replaced on save

	mu   sync.Mutex
	last string
}

func newPersistingSource(base oauth2.TokenSource, store *Store, creds Credentials) *persistingSource {
	last := ""
	if creds.Token != nil {
		last = creds.Token.AccessToken
	}
	return &persistingSource{base: base, store: store, creds: creds, last: last}
}

func (p *persistingSource) Token() (*oauth2.Token, error) {
	tok, err := p.base.Token()
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if tok.AccessToken != p.last {
		c := p.creds
		c.Token = tok
		if err := p.store.Save(&c); err != nil {
			return nil, err
		}
		p.last = tok.AccessToken
	}
	return tok, nil
}
