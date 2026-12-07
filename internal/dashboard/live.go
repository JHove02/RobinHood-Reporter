package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/rhauth"
	"github.com/JHove02/robinhood-reporter/internal/rhmcp"
)

// ErrLoginNeeded means the Robinhood login expired; the dashboard shows a
// banner and never opens a browser itself.
var ErrLoginNeeded = errors.New("Robinhood login needed: run `go run ./cmd/reporter login`")

// Live makes cached, guarded, read-only calls to the Robinhood MCP. The
// connection opens lazily and reopens after a failure.
type Live struct {
	mu     sync.Mutex
	client *rhmcp.Client
	cache  map[string]cacheEntry
	now    func() time.Time
}

type cacheEntry struct {
	raw     json.RawMessage
	expires time.Time
}

// NewLive returns a Live with an empty cache.
func NewLive() *Live {
	return &Live{cache: map[string]cacheEntry{}, now: time.Now}
}

// Freshness classes from the spec.
const (
	ttlQuote = time.Minute
	ttlDay   = 24 * time.Hour
)

// untilClose means "valid until the next 4:00pm ET close".
const untilClose time.Duration = -1

// Call returns a cached response or makes the call. ttl is a duration or
// untilClose.
func (l *Live) Call(ctx context.Context, tool string, args map[string]any, ttl time.Duration) (json.RawMessage, error) {
	keyArgs, _ := json.Marshal(args)
	key := tool + string(keyArgs)

	l.mu.Lock()
	if e, ok := l.cache[key]; ok && l.now().Before(e.expires) {
		l.mu.Unlock()
		return e.raw, nil
	}
	l.mu.Unlock()

	c, err := l.conn(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := c.Call(ctx, tool, args)
	if err != nil {
		if isLoginErr(err) {
			l.drop()
			return nil, ErrLoginNeeded
		}
		if !strings.HasPrefix(err.Error(), "guard:") {
			l.drop() // transport trouble: reconnect next time
		}
		return nil, err
	}
	exp := l.now().Add(ttl)
	if ttl == untilClose {
		exp = nextClose(l.now())
	}
	l.mu.Lock()
	l.cache[key] = cacheEntry{raw: raw, expires: exp}
	l.mu.Unlock()
	return raw, nil
}

func (l *Live) conn(ctx context.Context) (*rhmcp.Client, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.client != nil {
		return l.client, nil
	}
	store, err := rhauth.DefaultStore()
	if err != nil {
		return nil, err
	}
	h, err := rhauth.NewHandler(store, rhauth.Unattended)
	if err != nil {
		if isLoginErr(err) {
			return nil, ErrLoginNeeded
		}
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := rhmcp.Connect(cctx, h)
	if err != nil {
		if isLoginErr(err) {
			return nil, ErrLoginNeeded
		}
		return nil, err
	}
	l.client = c
	return c, nil
}

func (l *Live) drop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.client != nil {
		l.client.Close()
		l.client = nil
	}
}

func isLoginErr(err error) bool {
	return errors.Is(err, rhauth.ErrLoginRequired) || strings.Contains(err.Error(), "login required")
}

// nextClose is the next weekday 4:00pm US/Eastern after now.
func nextClose(now time.Time) time.Time {
	et := now.In(eastern)
	c := time.Date(et.Year(), et.Month(), et.Day(), 16, 0, 0, 0, eastern)
	for !c.After(et) || c.Weekday() == time.Saturday || c.Weekday() == time.Sunday {
		c = c.AddDate(0, 0, 1)
	}
	return c
}
