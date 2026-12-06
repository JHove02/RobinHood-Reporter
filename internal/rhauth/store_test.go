package rhauth

import (
	"errors"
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

type seqSource struct{ toks []*oauth2.Token }

func (s *seqSource) Token() (*oauth2.Token, error) {
	t := s.toks[0]
	if len(s.toks) > 1 {
		s.toks = s.toks[1:]
	}
	return t, nil
}

func TestPersistingSourceSavesRefreshedToken(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	creds := Credentials{ClientID: "abc", TokenURL: "https://t", Token: &oauth2.Token{AccessToken: "old"}}
	base := &seqSource{toks: []*oauth2.Token{{AccessToken: "old"}, {AccessToken: "new", RefreshToken: "rt2"}}}
	p := newPersistingSource(base, s, creds)

	if _, err := p.Token(); err != nil { // unchanged: nothing written
		t.Fatal(err)
	}
	if _, err := s.Load(); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("unchanged token was saved: %v", err)
	}
	if _, err := p.Token(); err != nil { // refreshed: must be written
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Token.AccessToken != "new" || got.Token.RefreshToken != "rt2" {
		t.Fatalf("saved token = %+v, want refreshed token", got.Token)
	}
}
