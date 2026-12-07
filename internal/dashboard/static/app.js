// Dashboard behavior: the live strip on Today and the price chart on the
// ticker page. All data comes from this server's read-only /api endpoints.
"use strict";

const fmt = (v, d = 2) => v.toLocaleString("en-US", { minimumFractionDigits: d, maximumFractionDigits: d });
const pct = (v) => (v > 0 ? "+" : "") + v.toFixed(2) + "%";
const dir = (v) => (v > 0 ? "up" : v < 0 ? "down" : "flat");
const arrow = (v) => (v > 0 ? "▲" : v < 0 ? "▼" : "■");

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

function delta(v) {
  const s = el("span", "delta " + dir(v));
  const a = el("span", "arrow", arrow(v));
  a.setAttribute("aria-hidden", "true");
  s.append(a, " " + pct(v));
  return s;
}

function showLogin(on) {
  const b = document.getElementById("login-banner");
  if (b) b.hidden = !on;
}

async function getJSON(url) {
  const r = await fetch(url, { headers: { Accept: "application/json" } });
  const body = await r.json().catch(() => ({ error: "bad response" }));
  if (body.login_needed) showLogin(true);
  if (!r.ok || body.error) throw new Error(body.error || r.statusText);
  return body;
}

// --- Live strip ---

async function loadStrip() {
  const list = document.getElementById("strip-list");
  const btn = document.getElementById("strip-refresh");
  const asof = document.getElementById("strip-asof");
  btn.disabled = true;
  list.classList.add("stale"); // keep the previous render, dimmed
  try {
    const { quotes } = await getJSON("/api/strip");
    list.replaceChildren();
    let latest = "";
    for (const q of quotes || []) {
      const li = el("li");
      const sym = q.is_index ? el("span", "sym", q.symbol) : el("a", "sym", q.symbol);
      if (!q.is_index) sym.href = "/ticker/" + encodeURIComponent(q.symbol);
      li.append(sym, el("span", "", q.price == null ? "n/a" : (q.is_index ? "" : "$") + fmt(q.price)));
      if (q.prev_close != null) li.append(delta(q.change_pct));
      list.append(li);
      if (q.as_of > latest) latest = q.as_of;
    }
    if (latest) {
      const t = new Date(latest);
      asof.textContent = "as of " + t.toLocaleString("en-US", { weekday: "short", hour: "numeric", minute: "2-digit", timeZoneName: "short" });
    }
  } catch (e) {
    list.replaceChildren(el("li", "muted", "Live prices unavailable: " + e.message));
  } finally {
    list.classList.remove("stale");
    btn.disabled = false;
  }
}

// --- Price chart (Lightweight Charts v5) ---

function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

function chartColors() {
  return {
    surface: cssVar("--surface"), ink: cssVar("--ink"), ink2: cssVar("--ink-2"),
    grid: cssVar("--grid"), axis: cssVar("--axis"), up: cssVar("--up"), down: cssVar("--down"),
  };
}

function withAlpha(hex, a) {
  const n = parseInt(hex.slice(1), 16);
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${a})`;
}

function initChart(box) {
  const LWC = window.LightweightCharts;
  const symbol = box.dataset.symbol;
  const status = document.getElementById("chart-status");
  const legend = document.getElementById("chart-legend");
  let c = chartColors();

  const chart = LWC.createChart(box, {
    autoSize: true,
    layout: { background: { color: c.surface }, textColor: c.ink2, fontFamily: getComputedStyle(document.body).fontFamily, attributionLogo: true },
    grid: { vertLines: { visible: false }, horzLines: { color: c.grid } },
    rightPriceScale: { borderColor: c.axis },
    timeScale: { borderColor: c.axis },
    crosshair: { mode: LWC.CrosshairMode.Normal },
  });
  const candles = chart.addSeries(LWC.CandlestickSeries, {
    upColor: c.up, downColor: c.down, borderVisible: false, wickUpColor: c.up, wickDownColor: c.down,
  });
  // Volume lives in its own pane below, with its own scale: never a second
  // y-axis on the price plot.
  const volume = chart.addSeries(LWC.HistogramSeries, { priceFormat: { type: "volume" }, lastValueVisible: false, priceLineVisible: false }, 1);
  try { chart.panes()[1].setHeight(90); } catch (_) { /* older API */ }

  let data = [];
  const byTime = new Map();

  function paint() {
    candles.setData(data.map(({ time, open, high, low, close }) => ({ time, open, high, low, close })));
    volume.setData(data.map((d) => ({ time: d.time, value: d.volume, color: withAlpha(d.close >= d.open ? c.up : c.down, 0.45) })));
    chart.timeScale().fitContent();
  }

  function showLegend(d) {
    if (!d) { legend.textContent = ""; return; }
    const prev = data[data.indexOf(d) - 1];
    legend.replaceChildren(
      el("b", "", new Date(d.time + "T12:00:00").toLocaleDateString("en-US", { weekday: "short", month: "short", day: "numeric", year: "numeric" })),
      `  Open $${fmt(d.open)} · High $${fmt(d.high)} · Low $${fmt(d.low)} · Close $${fmt(d.close)} `,
    );
    if (prev) legend.append(delta((d.close - prev.close) / prev.close * 100));
    legend.append(` · Volume ${(d.volume / 1e6).toFixed(1)}M`);
  }

  chart.subscribeCrosshairMove((p) => {
    const d = p && p.time ? byTime.get(p.time) : null;
    showLegend(d || data[data.length - 1]);
  });

  async function load(range) {
    document.querySelectorAll("[data-range]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.range === range)));
    status.textContent = "Loading…";
    box.style.opacity = data.length ? "0.5" : "1";
    try {
      const body = await getJSON(`/api/bars/${encodeURIComponent(symbol)}?range=${range}`);
      data = body.candles || [];
      byTime.clear();
      data.forEach((d) => byTime.set(d.time, d));
      paint();
      showLegend(data[data.length - 1]);
      status.textContent = data.length ? `${data.length} trading days. Each candle is one day.` : "No price history.";
    } catch (e) {
      status.textContent = "Chart unavailable: " + e.message;
    } finally {
      box.style.opacity = "1";
    }
  }

  document.querySelectorAll("[data-range]").forEach((b) => b.addEventListener("click", () => load(b.dataset.range)));

  // Follow the OS light/dark switch.
  window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
    c = chartColors();
    chart.applyOptions({
      layout: { background: { color: c.surface }, textColor: c.ink2 },
      grid: { horzLines: { color: c.grid } },
      rightPriceScale: { borderColor: c.axis }, timeScale: { borderColor: c.axis },
    });
    candles.applyOptions({ upColor: c.up, downColor: c.down, wickUpColor: c.up, wickDownColor: c.down });
    paint();
  });

  load("3M");

  // Open the candle primer automatically the first time.
  const primer = document.getElementById("candle-primer");
  if (primer && !localStorage.getItem("seenCandlePrimer")) {
    localStorage.setItem("seenCandlePrimer", "1");
    try { primer.showPopover(); } catch (_) { /* popover unsupported */ }
  }
}

document.addEventListener("DOMContentLoaded", () => {
  const btn = document.getElementById("strip-refresh");
  if (btn) {
    btn.addEventListener("click", loadStrip);
    loadStrip();
  }
  const box = document.getElementById("chart");
  if (box) initChart(box);
});
