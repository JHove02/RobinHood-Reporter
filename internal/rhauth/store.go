// Package rhauth logs this program in to the Robinhood MCP server with its
// own OAuth client and keeps the resulting credentials on disk so unattended
// runs can refresh access without a browser.
//
// The token grants the "internal" scope, the only one the server offers, and
// that scope can trade. Credentials are therefore stored outside the repo
// (which syncs to OneDrive) in the user's config directory, never in git.
package rhauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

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

// persistingSource hands out access tokens and keeps the credentials file as
// the single source of truth across processes. Robinhood rotates the refresh
// token on every refresh, so two processes (reporter and dashboard) must
// never refresh at once: when the in-memory token is no longer valid, it
// takes a cross-process lock, re-reads the file (adopting a token another
// process just refreshed), refreshes only if still needed, and saves.
type persistingSource struct {
	store *Store
	creds Credentials // template; Token is replaced on save
	// newBase builds a refreshing source from a token (oauth2.Config.TokenSource
	// in production; replaced in tests).
	newBase func(*oauth2.Token) oauth2.TokenSource

	mu  sync.Mutex
	cur *oauth2.Token
}

func newPersistingSource(ctx context.Context, cfg *oauth2.Config, store *Store, creds Credentials) *persistingSource {
	return &persistingSource{
		store:   store,
		creds:   creds,
		newBase: func(t *oauth2.Token) oauth2.TokenSource { return cfg.TokenSource(ctx, t) },
		cur:     creds.Token,
	}
}

func (p *persistingSource) Token() (*oauth2.Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur.Valid() {
		return p.cur, nil
	}
	unlock, err := p.store.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	// Under the lock the file is authoritative: it may hold a token another
	// process refreshed, and its refresh token is the only one still valid.
	start := p.cur
	if disk, err := p.store.Load(); err == nil {
		start = disk.Token
	} else if !errors.Is(err, ErrNoCredentials) {
		return nil, err
	}
	if start == nil {
		return nil, errors.New("rhauth: no token available")
	}
	tok, err := p.newBase(start).Token()
	if err != nil {
		return nil, err
	}
	if tok.AccessToken != start.AccessToken {
		c := p.creds
		c.Token = tok
		if err := p.store.Save(&c); err != nil {
			return nil, err
		}
	}
	p.cur = tok
	return tok, nil
}

const (
	lockFile    = "credentials.lock"
	lockTimeout = 30 * time.Second
	lockStale   = 2 * time.Minute // a holder that crashed leaves a stale lock
)

// lock takes the cross-process credentials lock: an exclusively created
// file. It returns a function that releases it.
func (s *Store) lock() (func(), error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(s.Dir, lockFile)
	deadline := time.Now().Add(lockTimeout)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("rhauth: take credentials lock: %w", err)
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > lockStale {
			os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("rhauth: timed out waiting for %s", path)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
