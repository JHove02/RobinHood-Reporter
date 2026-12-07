// Package dashboard serves a local, read-only web dashboard that pairs each
// day's report with charts and live market data. Live calls go through
// rhmcp, so guard.Check applies to every one; no account data, no trading.
package dashboard

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/JHove02/robinhood-reporter/internal/report"
	"github.com/yuin/goldmark"
)

//go:embed templates/*.html static
var assets embed.FS

// Server is the dashboard HTTP server.
type Server struct {
	reportsDir string
	watch      []string
	live       *Live
	tmpl       map[string]*template.Template
	allowHosts map[string]bool
}

// New builds a server for addr (e.g. "127.0.0.1:8765").
func New(addr, reportsDir string, watch []string) (*Server, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	s := &Server{
		reportsDir: reportsDir,
		watch:      watch,
		live:       NewLive(),
		tmpl:       map[string]*template.Template{},
		allowHosts: map[string]bool{"127.0.0.1:" + port: true, "localhost:" + port: true},
	}
	for _, page := range []string{"today", "ticker", "search", "reports", "concepts"} {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/partials.html", "templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", page, err)
		}
		s.tmpl[page] = t
	}
	return s, nil
}

// Handler returns the routed handler wrapped in the Host check.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", s.today)
	mux.HandleFunc("GET /ticker/{symbol}", s.ticker)
	mux.HandleFunc("GET /search", s.searchPage)
	mux.HandleFunc("GET /reports", s.reportsList)
	mux.HandleFunc("GET /reports/{date}", s.reportPage)
	mux.HandleFunc("GET /concepts", s.conceptsPage)
	mux.HandleFunc("GET /api/strip", s.apiStrip)
	mux.HandleFunc("GET /api/bars/{symbol}", s.apiBars)
	return s.hostCheck(mux)
}

// hostCheck rejects requests not addressed to our loopback host:port. With
// the listener bound to 127.0.0.1 this blocks DNS-rebinding attacks from
// web pages trying to reach the dashboard.
func (s *Server) hostCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowHosts[r.Host] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		// Scripts only from our own static files; inline style attributes
		// carry bar widths.
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// --- pages ---

type page struct {
	Title       string
	Active      string
	LoginNeeded bool
	Watch       []string
	Concepts    map[string]bool
	Data        any
}

type todayData struct {
	Live       bool   // show the live strip (Today page only)
	Prev, Next string // neighbouring report dates, for past reports
	Report     *report.Data
	Date       string
	Intro      template.HTML
	Sections   map[string]template.HTML
	SectorMax  float64
	MoverMax   float64
}

func (s *Server) today(w http.ResponseWriter, r *http.Request) {
	td := &todayData{}
	if dates := s.reportDates(); len(dates) > 0 {
		var err error
		if td, err = s.loadReport(dates[len(dates)-1]); err != nil {
			log.Printf("today: %v", err)
			td = &todayData{}
		}
	}
	td.Live = true
	s.render(w, "today", page{Title: "Today", Active: "today", Watch: s.watch, Data: td})
}

var validDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// reportPage shows one saved report in the Today layout, without the live strip.
func (s *Server) reportPage(w http.ResponseWriter, r *http.Request) {
	date := r.PathValue("date")
	if !validDate.MatchString(date) {
		http.Error(w, "bad date", http.StatusBadRequest)
		return
	}
	dates := s.reportDates()
	i := sort.SearchStrings(dates, date)
	if i == len(dates) || dates[i] != date {
		http.Error(w, "no finished report for "+date+" (reports are kept for the current and previous week)", http.StatusNotFound)
		return
	}
	td, err := s.loadReport(date)
	if err != nil {
		log.Printf("report %s: %v", date, err)
		http.Error(w, "could not load report", http.StatusInternalServerError)
		return
	}
	if i > 0 {
		td.Prev = dates[i-1]
	}
	if i < len(dates)-1 {
		td.Next = dates[i+1]
	}
	s.render(w, "today", page{Title: date, Active: "reports", Watch: s.watch, Data: td})
}

type reportEntry struct {
	Date    string
	Intro   template.HTML
	SPX     *report.Move
	Concept string
}

// reportsList lists finished reports, newest first.
func (s *Server) reportsList(w http.ResponseWriter, r *http.Request) {
	byDate := map[string]string{}
	for _, c := range s.conceptList() {
		byDate[c.Date] = c.Concept
	}
	var out []reportEntry
	dates := s.reportDates()
	for i := len(dates) - 1; i >= 0; i-- {
		e := reportEntry{Date: dates[i], Concept: byDate[dates[i]]}
		if td, err := s.loadReport(dates[i]); err == nil {
			e.Intro = td.Intro
			for _, m := range td.Report.Indexes {
				if m.Symbol == "SPX" {
					e.SPX = &m
				}
			}
		}
		out = append(out, e)
	}
	s.render(w, "reports", page{Title: "Reports", Active: "reports", Watch: s.watch, Data: out})
}

type conceptEntry struct {
	Date      string `json:"date"`
	Concept   string `json:"concept"`
	Summary   string `json:"summary"`
	Slug      string `json:"-"`
	HasReport bool   `json:"-"`
}

// conceptsPage is the glossary of every concept of the day, A to Z.
func (s *Server) conceptsPage(w http.ResponseWriter, r *http.Request) {
	have := map[string]bool{}
	for _, d := range s.reportDates() {
		have[d] = true
	}
	cs := s.conceptList()
	for i := range cs {
		cs[i].Slug = slug(cs[i].Concept)
		cs[i].HasReport = have[cs[i].Date]
	}
	sort.Slice(cs, func(i, j int) bool { return strings.ToLower(cs[i].Concept) < strings.ToLower(cs[j].Concept) })
	s.render(w, "concepts", page{Title: "Concepts", Active: "concepts", Watch: s.watch, Data: cs})
}

func (s *Server) ticker(w http.ResponseWriter, r *http.Request) {
	sym := strings.ToUpper(r.PathValue("symbol"))
	if !validSymbol.MatchString(sym) {
		http.Error(w, "bad symbol", http.StatusBadRequest)
		return
	}
	info, err := s.tickerInfo(r.Context(), sym)
	p := page{Title: sym, Active: "ticker", Watch: s.watch}
	if err == ErrLoginNeeded {
		p.LoginNeeded = true
		info = &tickerInfo{Symbol: sym}
	} else if err != nil {
		info = &tickerInfo{Symbol: sym, Errors: []string{err.Error()}}
	}
	p.Data = info
	s.render(w, "ticker", p)
}

func (s *Server) searchPage(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	p := page{Title: "Search", Active: "search", Watch: s.watch}
	data := struct {
		Query   string
		Results []searchResult
		Error   string
	}{Query: q}
	if q != "" {
		res, err := s.search(r.Context(), q)
		switch {
		case err == ErrLoginNeeded:
			p.LoginNeeded = true
		case err != nil:
			data.Error = err.Error()
		default:
			for _, x := range res {
				if strings.EqualFold(x.Symbol, q) { // exact ticker: go straight there
					http.Redirect(w, r, "/ticker/"+x.Symbol, http.StatusSeeOther)
					return
				}
			}
			data.Results = res
		}
	}
	p.Data = data
	s.render(w, "search", p)
}

// --- JSON API ---

func (s *Server) apiStrip(w http.ResponseWriter, r *http.Request) {
	q, err := s.strip(r.Context())
	writeJSON(w, map[string]any{"quotes": q}, err)
}

func (s *Server) apiBars(w http.ResponseWriter, r *http.Request) {
	sym := strings.ToUpper(r.PathValue("symbol"))
	if !validSymbol.MatchString(sym) {
		http.Error(w, "bad symbol", http.StatusBadRequest)
		return
	}
	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = "3M"
	}
	c, err := s.candles(r.Context(), sym, rng)
	writeJSON(w, map[string]any{"candles": c}, err)
}

func writeJSON(w http.ResponseWriter, body map[string]any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		body = map[string]any{"error": err.Error(), "login_needed": err == ErrLoginNeeded}
		w.WriteHeader(http.StatusBadGateway)
	}
	json.NewEncoder(w).Encode(body)
}

var validSymbol = regexp.MustCompile(`^[A-Z0-9.\-]{1,10}$`)

func (s *Server) render(w http.ResponseWriter, name string, p page) {
	p.Concepts = s.concepts()
	var buf bytes.Buffer
	if err := s.tmpl[name].Execute(&buf, p); err != nil {
		log.Printf("render %s: %v", name, err)
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

// --- saved reports ---

var reportName = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\.md$`)

// reportDates lists the dates of finished reports, oldest first.
func (s *Server) reportDates() []string {
	entries, err := os.ReadDir(s.reportsDir)
	if err != nil {
		return nil
	}
	var dates []string
	for _, e := range entries {
		if m := reportName.FindStringSubmatch(e.Name()); m != nil && report.Finished(s.reportsDir, m[1]) {
			dates = append(dates, m[1])
		}
	}
	sort.Strings(dates)
	return dates
}

// loadReport loads a finished report's prose and its data.json.
func (s *Server) loadReport(date string) (*todayData, error) {
	raw, err := os.ReadFile(filepath.Join(s.reportsDir, date, "data.json"))
	if err != nil {
		return nil, err
	}
	var d report.Data
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	md, err := os.ReadFile(report.ReportPath(s.reportsDir, date))
	if err != nil {
		return nil, err
	}
	td := &todayData{Report: &d, Date: date, Sections: map[string]template.HTML{}}
	intro, sections := splitSections(string(md))
	td.Intro = toHTML(intro)
	for k, v := range sections {
		td.Sections[k] = toHTML(v)
	}
	for _, m := range d.Sectors {
		td.SectorMax = math.Max(td.SectorMax, math.Abs(m.ChangePct))
	}
	for _, m := range d.Movers {
		td.MoverMax = math.Max(td.MoverMax, math.Abs(m.ChangePct))
	}
	return td, nil
}

// concepts returns the taught concepts, lowercased, for help-popover links.
func (s *Server) concepts() map[string]bool {
	out := map[string]bool{}
	for _, c := range s.conceptList() {
		out[strings.ToLower(c.Concept)] = true
	}
	return out
}

func (s *Server) conceptList() []conceptEntry {
	raw, err := os.ReadFile(filepath.Join(s.reportsDir, "concepts.json"))
	if err != nil {
		return nil
	}
	var cs []conceptEntry
	if err := json.Unmarshal(raw, &cs); err != nil {
		log.Printf("concepts.json: %v", err)
		return nil
	}
	return cs
}

// splitSections returns the prose before the first "## " heading and each
// section's prose keyed by heading. Tables, footnotes, HTML blocks and the
// footer are dropped: the dashboard draws those as visuals.
func splitSections(md string) (string, map[string]string) {
	sections := map[string]string{}
	var intro strings.Builder
	cur := ""
	var b strings.Builder
	flush := func() {
		if cur != "" {
			sections[cur] = strings.TrimSpace(b.String())
		}
		b.Reset()
	}
	for _, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "## "):
			flush()
			cur = strings.TrimPrefix(t, "## ")
			continue
		case strings.HasPrefix(t, "# "), strings.HasPrefix(t, "|"), strings.HasPrefix(t, "<"),
			strings.HasPrefix(t, "_52-wk"), strings.HasPrefix(t, "_Data:"), t == "---":
			continue
		}
		if cur == "" {
			intro.WriteString(line + "\n")
		} else {
			b.WriteString(line + "\n")
		}
	}
	flush()
	return strings.TrimSpace(intro.String()), sections
}

// toHTML renders Markdown. goldmark's default (non-unsafe) mode omits raw
// HTML and dangerous link schemes, so web-sourced text cannot inject markup.
func toHTML(md string) template.HTML {
	var buf bytes.Buffer
	if err := goldmark.Convert([]byte(md), &buf); err != nil {
		return template.HTML(template.HTMLEscapeString(md))
	}
	html := strings.ReplaceAll(buf.String(), "<a href=", `<a rel="noopener noreferrer" target="_blank" href=`)
	return template.HTML(html)
}

// --- template helpers ---

var funcs = template.FuncMap{
	"pct": func(v float64) string {
		if v > 0 {
			return fmt.Sprintf("+%.2f%%", v)
		}
		return fmt.Sprintf("%.2f%%", v)
	},
	"num":   fmtNum,
	"money": func(v float64) string { return "$" + fmtNum(v) },
	"optMoney": func(n report.Num) string {
		if !n.OK {
			return "n/a"
		}
		return "$" + fmtNum(n.V)
	},
	"optPct": func(n report.Num) string {
		if !n.OK {
			return "n/a"
		}
		if n.V > 0 {
			return fmt.Sprintf("+%.1f%%", n.V)
		}
		return fmt.Sprintf("%.1f%%", n.V)
	},
	"opt1": func(n report.Num) string {
		if !n.OK {
			return "n/a"
		}
		return fmt.Sprintf("%.1f", n.V)
	},
	"bigMoney": func(n report.Num) string {
		if !n.OK {
			return "n/a"
		}
		switch v := n.V; {
		case v >= 1e12:
			return fmt.Sprintf("$%.2fT", v/1e12)
		case v >= 1e9:
			return fmt.Sprintf("$%.1fB", v/1e9)
		default:
			return fmt.Sprintf("$%.0fM", v/1e6)
		}
	},
	"bigNum": func(n report.Num) string {
		if !n.OK {
			return "n/a"
		}
		switch v := n.V; {
		case v >= 1e9:
			return fmt.Sprintf("%.1fB", v/1e9)
		case v >= 1e6:
			return fmt.Sprintf("%.1fM", v/1e6)
		default:
			return fmt.Sprintf("%.0f", v)
		}
	},
	"dir": func(v float64) string {
		switch {
		case v > 0:
			return "up"
		case v < 0:
			return "down"
		}
		return "flat"
	},
	"arrow": func(v float64) string {
		switch {
		case v > 0:
			return "▲"
		case v < 0:
			return "▼"
		}
		return "■"
	},
	"absPct": func(v, maxV float64) float64 {
		if maxV == 0 {
			return 0
		}
		return math.Abs(v) / maxV * 38 // of the track; each side is 50, leaving room for the label
	},
	"share": func(part, total int) float64 {
		if total == 0 {
			return 0
		}
		return float64(part) / float64(total) * 100
	},
	"longDate": func(d string) string {
		t, err := time.Parse("2006-01-02", d)
		if err != nil {
			return d
		}
		return t.Format("Monday, January 2, 2006")
	},
	"when": func(t string) string {
		return map[string]string{"am": "before open", "pm": "after close"}[t]
	},
	"section": func(m map[string]template.HTML, k string) template.HTML { return m[k] },
	"help":    help,
	"slug":    slug,
	"inc":     func(i int) int { return i + 1 },
	"add":     func(a, b int) int { return a + b },
	"dict": func(kv ...any) (map[string]any, error) {
		if len(kv)%2 != 0 {
			return nil, fmt.Errorf("dict: odd number of arguments")
		}
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			k, ok := kv[i].(string)
			if !ok {
				return nil, fmt.Errorf("dict: key %v is not a string", kv[i])
			}
			m[k] = kv[i+1]
		}
		return m, nil
	},
	"last": func(i, n int) bool { return i == n-1 },
}

func fmtNum(v float64) string {
	neg := v < 0
	s := fmt.Sprintf("%.2f", math.Abs(v))
	intPart, frac := s[:len(s)-3], s[len(s)-3:]
	var out []byte
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, byte(c))
	}
	if neg {
		return "-" + string(out) + frac
	}
	return string(out) + frac
}
