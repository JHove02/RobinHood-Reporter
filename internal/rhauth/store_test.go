package rhauth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestStoreRoundTrip(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if _, err := s.Load(); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("Load on empty store = %v, want ErrNoCredentials", err)
	}
	in := &Credentials{
		Issuer: Issuer, ClientID: "abc", AuthURL: "https://a", TokenURL: "https://t",
		AuthStyle: oauth2.AuthStyleInParams, RedirectURL: RedirectURL, Scopes: []string{"internal"},
		Token: &oauth2.Token{AccessToken: "at", RefreshToken: "rt", Expiry: time.Now().Add(time.Hour)},
	}
	if err := s.Save(in); err != nil {
		t.Fatal(err)
	}
	out, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if out.ClientID != "abc" || out.Token.RefreshToken != "rt" || out.AuthStyle != oauth2.AuthStyleInParams {
		t.Fatalf("round trip mismatch: %+v", out)
	}
}

// rotatingServer mimics Robinhood: each refresh issues a new access token and
// a new refresh token, and the previous refresh token stops working.
type rotatingServer struct {
	mu        sync.Mutex
	validRT   string
	n         int
	refreshes int
}

func (r *rotatingServer) source(t *oauth2.Token) oauth2.TokenSource {
	return tokenFunc(func() (*oauth2.Token, error) {
		if t.Valid() {
			return t, nil
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if t.RefreshToken != r.validRT {
			return nil, fmt.Errorf("refresh token %q revoked", t.RefreshToken)
		}
		r.n++
		r.refreshes++
		r.validRT = fmt.Sprintf("rt%d", r.n)
		return &oauth2.Token{AccessToken: fmt.Sprintf("at%d", r.n), RefreshToken: r.validRT, Expiry: time.Now().Add(time.Hour)}, nil
	})
}

type tokenFunc func() (*oauth2.Token, error)

func (f tokenFunc) Token() (*oauth2.Token, error) { return f() }

func testSource(s *Store, srv *rotatingServer, tok *oauth2.Token) *persistingSource {
	return &persistingSource{
		store:   s,
		creds:   Credentials{ClientID: "abc", TokenURL: "https://t"},
		newBase: srv.source,
		cur:     tok,
	}
}

func expired(at, rt string) *oauth2.Token {
	return &oauth2.Token{AccessToken: at, RefreshToken: rt, Expiry: time.Now().Add(-time.Hour)}
}

func TestPersistingSourceValidTokenSkipsRefresh(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	srv := &rotatingServer{validRT: "rt0"}
	valid := &oauth2.Token{AccessToken: "at0", RefreshToken: "rt0", Expiry: time.Now().Add(time.Hour)}
	if tok, err := testSource(s, srv, valid).Token(); err != nil || tok.AccessToken != "at0" {
		t.Fatalf("got %v, %v", tok, err)
	}
	if srv.refreshes != 0 {
		t.Fatal("refreshed a valid token")
	}
	if _, err := s.Load(); !errors.Is(err, ErrNoCredentials) {
		t.Fatal("wrote credentials without a refresh")
	}
}

func TestPersistingSourceSavesRotatedToken(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	srv := &rotatingServer{validRT: "rt0"}
	tok, err := testSource(s, srv, expired("at0", "rt0")).Token()
	if err != nil || tok.AccessToken != "at1" {
		t.Fatalf("got %v, %v", tok, err)
	}
	got, err := s.Load()
	if err != nil || got.Token.RefreshToken != "rt1" {
		t.Fatalf("saved %+v, %v; want rotated refresh token rt1", got, err)
	}
}

// The case the lock exists for: the reporter and the dashboard both start
// from the same file. One refreshes (rotating the refresh token); the other
// must adopt the new token from disk instead of refreshing with the revoked
// one, which would force a browser login.
func TestTwoProcessesShareRotatedToken(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	srv := &rotatingServer{validRT: "rt0"}
	if err := s.Save(&Credentials{ClientID: "abc", TokenURL: "https://t", Token: expired("at0", "rt0")}); err != nil {
		t.Fatal(err)
	}
	reporter := testSource(s, srv, expired("at0", "rt0"))
	dashboard := testSource(s, srv, expired("at0", "rt0"))

	if _, err := reporter.Token(); err != nil {
		t.Fatal(err)
	}
	tok, err := dashboard.Token()
	if err != nil {
		t.Fatalf("second process failed after rotation: %v", err)
	}
	if tok.AccessToken != "at1" || srv.refreshes != 1 {
		t.Fatalf("second process got %s after %d refreshes; want adopted at1 after 1", tok.AccessToken, srv.refreshes)
	}
}

func TestConcurrentRefreshesRefreshOnce(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	srv := &rotatingServer{validRT: "rt0"}
	if err := s.Save(&Credentials{ClientID: "abc", TokenURL: "https://t", Token: expired("at0", "rt0")}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := testSource(s, srv, expired("at0", "rt0")).Token(); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent source failed: %v", err)
	}
	if srv.refreshes != 1 {
		t.Errorf("refreshes = %d, want 1", srv.refreshes)
	}
}

func TestStaleLockIsBroken(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	path := filepath.Join(s.Dir, lockFile)
	if err := os.WriteFile(path, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-lockStale - time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	unlock, err := s.lock()
	if err != nil {
		t.Fatalf("stale lock not broken: %v", err)
	}
	unlock()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("lock file not removed on unlock")
	}
}
