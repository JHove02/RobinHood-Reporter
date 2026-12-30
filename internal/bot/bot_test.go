package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/market"
	"github.com/JHove02/robinhood-reporter/internal/rhauth"
	"github.com/JHove02/robinhood-reporter/internal/trade"
	"github.com/JHove02/robinhood-reporter/internal/trade/tradetest"
)

func at(date string, hh, mm int) time.Time {
	d, _ := time.ParseInLocation("2006-01-02", date, trade.Central)
	return d.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
}

func TestSchedule(t *testing.T) {
	if s := Slots(at("2026-12-19", 10, 0)); len(s) != 0 {
		t.Fatalf("Saturday has %d slots", len(s))
	}
	day := Slots(at("2026-12-16", 0, 0))
	var watches, trades int
	for _, s := range day {
		switch s.Kind {
		case KindWatch:
			watches++
		case KindTrade:
			trades++
		}
	}
	if trades != 3 || watches != 24 { // 8:45 to 2:30 every 15 minutes
		t.Fatalf("trades %d, watches %d", trades, watches)
	}

	run3, _ := trade.ScheduledRun(at("2026-12-16", 12, 0), 3)
	due := Due(run3.Add(time.Minute), map[string]bool{})
	if len(due) < 1 || due[0].Kind != KindTrade || due[0].Run != 3 {
		t.Fatalf("due at run 3 = %+v", due)
	}
	// Trade runs come before the stop check that shares their minute.
	if run3.Minute()%15 == 0 && (len(due) != 2 || due[1].Kind != KindWatch) {
		t.Fatalf("due = %+v", due)
	}
	done := map[string]bool{}
	for _, s := range due {
		done[s.Key] = true
	}
	if d := Due(run3.Add(2*time.Minute), done); len(d) != 0 {
		t.Fatalf("ran twice: %+v", d)
	}
	// Missed: 25 minutes late is past run 3's window.
	for _, s := range Due(run3.Add(25*time.Minute), map[string]bool{}) {
		if s.Kind == KindTrade {
			t.Fatalf("missed trade run still due: %+v", s)
		}
	}
	// The report is due any time after 3:35pm that day.
	if d := Due(at("2026-12-16", 21, 0), map[string]bool{}); len(d) != 1 || d[0].Kind != KindReport {
		t.Fatalf("evening = %+v", d)
	}
}

func TestClaudeArgsAreLockedDown(t *testing.T) {
	args := strings.Join(Args(TradeTools, "low"), " ")
	if !strings.Contains(args, "--permission-mode dontAsk") || strings.Contains(args, "--bare") || strings.Contains(args, "bypass") {
		t.Fatalf("args = %s", args)
	}
	for _, tools := range [][]string{TradeTools, ReportTools} {
		for _, tool := range tools {
			if tool == "Bash" || tool == "Edit" || tool == "Write" || strings.Contains(tool, "robinhood") ||
				strings.Contains(tool, "resume") || strings.Contains(tool, "limits.go") || strings.Contains(tool, "guard") ||
				strings.Contains(tool, "settings.json") || strings.Contains(tool, "ledger") {
				t.Errorf("tool %q is too broad or protected", tool)
			}
		}
	}
}

type fakeClaude struct{ runs []string }

func (f *fakeClaude) Run(_ context.Context, name, prompt string, _ []string, _ string) error {
	f.runs = append(f.runs, prompt)
	return nil
}

func TestLoginAlertsOncePerDay(t *testing.T) {
	var notes []string
	now := at("2026-12-16", 9, 16)
	b := &Bot{
		Now: func() time.Time { return now },
		Connect: func(context.Context) (market.Caller, func(), error) {
			return nil, nil, fmt.Errorf("refresh: %w", rhauth.ErrLoginRequired)
		},
		Claude: &fakeClaude{}, Notify: func(t, m string) { notes = append(notes, t) }, Logf: func(string, ...any) {},
		TradingDir: filepath.Join(t.TempDir(), "trading"), ReportsDir: t.TempDir(), ConfigDir: t.TempDir(),
	}
	b.TradeRun(context.Background(), 1)
	b.TradeRun(context.Background(), 2)
	b.Report(context.Background())
	if len(notes) != 1 || notes[0] != "Robinhood login needed" {
		t.Fatalf("notifications = %v", notes)
	}
	if fc := b.Claude.(*fakeClaude); len(fc.runs) != 0 {
		t.Fatalf("Claude ran without a connection: %v", fc.runs)
	}
}

// After the PC wakes, the network can be down for a minute: the job retries
// instead of failing.
func TestConnectRetriesNetworkErrors(t *testing.T) {
	waits := connectWaits
	connectWaits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	defer func() { connectWaits = waits }()

	tries := 0
	b := &Bot{Logf: func(string, ...any) {}, Connect: func(context.Context) (market.Caller, func(), error) {
		tries++
		if tries < 3 {
			return nil, nil, errors.New("dial tcp: lookup agent.robinhood.com: no such host")
		}
		return nil, func() {}, nil
	}}
	if _, _, err := b.connect(context.Background()); err != nil || tries != 3 {
		t.Fatalf("err = %v after %d tries, want success on try 3", err, tries)
	}

	tries = 0
	b.Connect = func(context.Context) (market.Caller, func(), error) {
		tries++
		return nil, nil, errors.New("no such host")
	}
	if _, _, err := b.connect(context.Background()); err == nil || tries != len(connectWaits)+1 {
		t.Fatalf("err = %v after %d tries, want failure after %d", err, tries, len(connectWaits)+1)
	}

	tries = 0
	b.Connect = func(context.Context) (market.Caller, func(), error) {
		tries++
		return nil, nil, fmt.Errorf("refresh: %w", rhauth.ErrLoginRequired)
	}
	if _, _, err := b.connect(context.Background()); !errors.Is(err, rhauth.ErrLoginRequired) || tries != 1 {
		t.Fatalf("login error retried: %d tries, err = %v", tries, err)
	}
}

func TestNoTradeReason(t *testing.T) {
	c := &trade.Candidates{Run: 3, MarketOK: false, SPY: 690, SPYSMA200: 735}
	if r := noTradeReason(c); !strings.Contains(r, "market filter off") {
		t.Fatal(r)
	}
	c.MarketOK, c.Run = true, 1
	if r := noTradeReason(c); !strings.Contains(r, "review run") {
		t.Fatal(r)
	}
}

// world is a bot on the fake Robinhood.
func world(t *testing.T, down bool) (*Bot, *tradetest.Market, *fakeClaude) {
	dir := t.TempDir()
	f, _ := tradetest.NewWorld(t, dir, down)
	fc := &fakeClaude{}
	b := &Bot{
		Now:     func() time.Time { return f.Now },
		Connect: func(context.Context) (market.Caller, func(), error) { return f, func() {}, nil },
		Claude:  fc, Notify: func(string, string) {}, Logf: func(string, ...any) {},
		TradingDir: filepath.Join(dir, "trading"), ReportsDir: filepath.Join(dir, "reports"), ConfigDir: dir,
	}
	return b, f, fc
}

func runAt(date string, n int) time.Time {
	at, _ := trade.ScheduledRun(tradetest.At(date, 12, 0), n)
	return at.Add(2 * time.Minute)
}

// Claude runs only when there is a decision to make.
func TestTradeRunCallsClaudeOnlyWithADecision(t *testing.T) {
	// Market filter off, nothing held: recorded without Claude.
	b, f, fc := world(t, true)
	f.Now = runAt("2026-12-16", 3)
	b.TradeRun(context.Background(), 3)
	if len(fc.runs) != 0 {
		t.Fatalf("Claude ran with nothing to decide: %v", fc.runs)
	}
	var r trade.RunResult
	raw, err := os.ReadFile(filepath.Join(b.TradingDir, "results", "2026-12-16", "run-3.json"))
	if err != nil || json.Unmarshal(raw, &r) != nil || !strings.Contains(r.Proposal.NoTradeReason, "market filter off") {
		t.Fatalf("no-trade result: %v %+v", err, r.Proposal)
	}

	// A live dip signal at run 1 (a review run): still no Claude.
	b, f, fc = world(t, false)
	f.Now = runAt("2026-12-16", 1)
	b.TradeRun(context.Background(), 1)
	if len(fc.runs) != 0 {
		t.Fatalf("run 1 with no positions started Claude: %v", fc.runs)
	}
	// At run 3 the signal is a candidate: Claude decides.
	f.Now = runAt("2026-12-16", 3)
	b.TradeRun(context.Background(), 3)
	if len(fc.runs) != 1 || fc.runs[0] != "/trade-run 3" {
		t.Fatalf("Claude runs = %v", fc.runs)
	}
	if _, err := os.Stat(filepath.Join(b.TradingDir, "candidates", "2026-12-16", "run-3.json")); err != nil {
		t.Fatal("the candidates file Claude reads is missing")
	}
	for _, c := range f.Calls {
		if !strings.HasPrefix(c, "get_") {
			t.Fatalf("called %s", c)
		}
	}
}
