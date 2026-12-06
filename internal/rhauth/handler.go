package rhauth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

const (
	// Issuer is the Robinhood MCP authorization server.
	Issuer = "https://agent.robinhood.com/mcp/trading"
	// CallbackAddr is the fixed loopback address registered as redirect URI.
	CallbackAddr = "127.0.0.1:47823"
	// RedirectURL must match what was registered with the server.
	RedirectURL = "http://" + CallbackAddr + "/callback"
	clientName  = "robinhood-reporter (read-only market reports)"
)

// ErrLoginRequired is returned in unattended mode when the server demands a
// fresh browser login (e.g. the refresh token expired or was revoked).
var ErrLoginRequired = errors.New("rhauth: Robinhood login required; run `go run ./cmd/reporter login` and complete it in the browser")

// Mode selects what happens when a browser login is needed.
type Mode int

const (
	// Unattended never opens a browser; it fails with ErrLoginRequired.
	Unattended Mode = iota
	// Interactive opens the browser and waits for the callback.
	Interactive
)

// NewHandler builds an OAuth handler for the MCP transport. With saved
// credentials it reuses the registered client and refreshes silently.
// Without them it registers a new client dynamically (Interactive only).
func NewHandler(store *Store, mode Mode) (auth.OAuthHandler, error) {
	cfg := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL:         RedirectURL,
		RequestRefreshToken: true,
		NewTokenSource: func(ctx context.Context, oc *oauth2.Config, tok *oauth2.Token) (oauth2.TokenSource, error) {
			creds := Credentials{
				Issuer:      Issuer,
				ClientID:    oc.ClientID,
				AuthURL:     oc.Endpoint.AuthURL,
				TokenURL:    oc.Endpoint.TokenURL,
				AuthStyle:   oc.Endpoint.AuthStyle,
				RedirectURL: oc.RedirectURL,
				Scopes:      oc.Scopes,
				Token:       tok,
			}
			if err := store.Save(&creds); err != nil {
				return nil, err
			}
			return newPersistingSource(oc.TokenSource(ctx, tok), store, creds), nil
		},
	}
	if mode == Interactive {
		cfg.AuthorizationCodeFetcher = browserFetcher
	} else {
		cfg.AuthorizationCodeFetcher = func(context.Context, *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			return nil, ErrLoginRequired
		}
	}

	creds, err := store.Load()
	switch {
	case err == nil:
		cfg.PreregisteredClient = &oauthex.ClientCredentials{ClientID: creds.ClientID, Issuer: creds.Issuer}
		ctx := context.Background()
		cfg.InitialTokenSource = newPersistingSource(creds.OAuthConfig().TokenSource(ctx, creds.Token), store, *creds)
	case errors.Is(err, ErrNoCredentials):
		if mode == Unattended {
			return nil, ErrLoginRequired
		}
		cfg.DynamicClientRegistrationConfig = &auth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{
				RedirectURIs:            []string{RedirectURL},
				TokenEndpointAuthMethod: "none",
				GrantTypes:              []string{"authorization_code", "refresh_token"},
				ResponseTypes:           []string{"code"},
				ClientName:              clientName,
			},
		}
	default:
		return nil, err
	}
	return auth.NewAuthorizationCodeHandler(cfg)
}

// browserFetcher opens the authorization URL and waits for the loopback
// redirect carrying the authorization code.
func browserFetcher(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
	ln, err := net.Listen("tcp", CallbackAddr)
	if err != nil {
		return nil, fmt.Errorf("rhauth: listen on %s for the login callback: %w", CallbackAddr, err)
	}
	results := make(chan *auth.AuthorizationResult, 1)
	errs := make(chan error, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			http.Error(w, "Login failed: "+e+". You can close this tab.", http.StatusBadRequest)
			errs <- fmt.Errorf("rhauth: authorization failed: %s %s", e, q.Get("error_description"))
			return
		}
		fmt.Fprintln(w, "Robinhood Reporter is logged in. You can close this tab.")
		results <- &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()

	fmt.Printf("Opening your browser to log in to Robinhood.\nIf it does not open, visit:\n%s\n", args.URL)
	openBrowser(args.URL)

	timeout := time.NewTimer(10 * time.Minute)
	defer timeout.Stop()
	select {
	case res := <-results:
		return res, nil
	case err := <-errs:
		return nil, err
	case <-timeout.C:
		return nil, errors.New("rhauth: timed out waiting for the browser login")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
