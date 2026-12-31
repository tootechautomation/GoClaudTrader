/* GoTrendTrader browser dashboard. It asks /api/state every few seconds and /api/candles
   for the chart, and changes nothing. Charts are TradingView Lightweight Charts. */
(() => {
  'use strict';
  const $ = (s) => document.querySelector(s);
  const C = { up: '#26a69a', down: '#ef5350', gold: '#f0b90b', blue: '#5b9cf6', ma20: '#ff9800', ma50: '#d4e157', flat: '#787b86',
    muted: '#787b86', line: '#232837', grid: 'rgba(42,46,57,.55)', panel: '#131722' };
  const TZ = -new Date().getTimezoneOffset() * 60; // charts show local time
  const PROJECT = 12; // must match trend.Project
  const store = { get(k, d) { try { return localStorage.getItem(k) ?? d; } catch { return d; } }, set(k, v) { try { localStorage.setItem(k, v); } catch { /* private mode */ } } };

  /* ---------- formatting ---------- */
  // Everything put into innerHTML from the server goes through esc.
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const dec = (p) => { const a = Math.abs(p); return a >= 1000 ? 2 : a >= 10 ? 3 : a >= 1 ? 4 : 5; };
  const px = (p) => !p || !isFinite(p) ? '—' : Number(p).toLocaleString('en-US', { minimumFractionDigits: dec(p), maximumFractionDigits: dec(p) });
  const sgn = (v) => v > 0 ? '+' : v < 0 ? '−' : '';
  const money = (v, sign = false) => (v < -0.004 ? '−$' : sign && v > 0.004 ? '+$' : '$') + Math.abs(v).toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const rr = (v) => (Math.abs(v) < .005 ? '' : sgn(v)) + Math.abs(v).toFixed(2) + 'R';
  const pct = (v, d = 2) => (Math.abs(v) < .5 * 10 ** -d ? '' : sgn(v)) + Math.abs(v).toFixed(d) + '%';
  const cls = (v) => v > 0.004 ? 'up' : v < -0.004 ? 'down' : '';
  const dur = (min) => min >= 1440 ? Math.floor(min / 1440) + 'd ' + Math.floor((min % 1440) / 60) + 'h'
    : min >= 60 ? Math.floor(min / 60) + 'h ' + Math.round(min % 60) + 'm' : Math.round(min) + 'm';
  const when = (sec) => { const d = new Date(sec * 1000); return d.toLocaleDateString([], { month: 'short', day: '2-digit' }) + ' ' + d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false }); };
  const at = (t) => !t || t.startsWith('0001') ? '—' : when(Date.parse(t) / 1000);
  const fmtVol = (v) => v >= 1e9 ? (v / 1e9).toFixed(2) + 'B' : v >= 1e6 ? (v / 1e6).toFixed(2) + 'M' : v >= 1e3 ? (v / 1e3).toFixed(1) + 'K' : v.toFixed(0);

  /* ---------- state ---------- */
  let S = null;                    // latest snapshot
  let sym = '', tf = '', auto = true;
  let pic = null;                  // latest chart reply
  let rows = [], loaded = '', idea = '';
  let show = { ma20: true, ma50: true, channels: true, lines: true, vol: true, trades: true, bytrade: false };
  try { Object.assign(show, JSON.parse(store.get('gtt-show', '{}'))); } catch { /* defaults */ }

  /* ---------- chart ---------- */
  const LW = window.LightweightCharts;
  const chartOpts = {
    autoSize: true,
    layout: { background: { type: 'solid', color: C.panel }, textColor: C.muted, fontFamily: getComputedStyle(document.body).fontFamily, fontSize: 11 },
    grid: { vertLines: { color: C.grid }, horzLines: { color: C.grid } },
    rightPriceScale: { borderColor: C.line, scaleMargins: { top: 0.08, bottom: 0.22 } },
    timeScale: { borderColor: C.line, timeVisible: true, secondsVisible: false, rightOffset: 6, barSpacing: 8 },
    crosshair: { mode: 0, vertLine: { color: '#4c525e', labelBackgroundColor: '#2a2e39' }, horzLine: { color: '#4c525e', labelBackgroundColor: '#2a2e39' } },
    localization: { priceFormatter: px },
  };
  const chart = LW.createChart($('#chart'), chartOpts);
  const candles = chart.addCandlestickSeries({ upColor: C.up, downColor: C.down, borderUpColor: C.up, borderDownColor: C.down, wickUpColor: C.up, wickDownColor: C.down });
  const volume = chart.addHistogramSeries({ priceFormat: { type: 'volume' }, priceScaleId: 'vol', lastValueVisible: false, priceLineVisible: false });
  chart.priceScale('vol').applyOptions({ scaleMargins: { top: 0.82, bottom: 0 }, visible: false });
  const lineOpts = { lineWidth: 2, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false };
  const noScale = { autoscaleInfoProvider: () => null }; // never let these lines zoom the price scale
  const ma20 = chart.addLineSeries({ ...lineOpts, color: C.ma20 });
  const ma50 = chart.addLineSeries({ ...lineOpts, color: C.ma50 });
  // Empty future slots so channel lines can be projected past the last candle.
  const future = chart.addLineSeries({ ...lineOpts, ...noScale, visible: false });
  // Channels: one neutral colour, scale encoded by weight and dash.
  const CH = {
    major: { color: 'rgba(255,255,255,.92)', lineWidth: 3, lineStyle: 0, label: 'Major' },
    medium: { color: 'rgba(255,255,255,.72)', lineWidth: 2, lineStyle: 0, label: 'Medium' },
    short: { color: 'rgba(255,255,255,.62)', lineWidth: 2, lineStyle: 2, label: 'Short' },
  };
  const chSeries = {};
  for (const [k, o] of Object.entries(CH)) {
    chSeries[k] = [0, 1].map(() => chart.addLineSeries({ ...lineOpts, ...noScale, color: o.color, lineWidth: o.lineWidth, lineStyle: o.lineStyle }));
  }
  let extra = [];       // strategy lines and guides, rebuilt with each reply
  let priceLines = [];
  let maVals = { 20: new Map(), 50: new Map() };

  const bar = (r) => ({ time: r[0] + TZ, open: r[1], high: r[2], low: r[3], close: r[4], volume: r[5], held: r[6], broke: r[7] });
  const volColor = (b) => b.close >= b.open ? 'rgba(38,166,154,.45)' : 'rgba(239,83,80,.45)';
  function paint(b) {
    if (!show.bytrade) return b;
    const color = b.held > 0 ? C.up : b.held < 0 ? C.down : C.flat;
    return { ...b, color, borderColor: color, wickColor: color };
  }
  function smaOf(data, n) {
    const out = []; let sum = 0;
    for (let i = 0; i < data.length; i++) {
      sum += data[i].close;
      if (i >= n) sum -= data[i - n].close;
      if (i >= n - 1) out.push({ time: data[i].time, value: sum / n });
    }
    return out;
  }
  function legend(b, prev) {
    const el = $('#legend');
    if (!b) { el.innerHTML = ''; return; }
    const c = b.close >= b.open ? 'up' : 'down';
    const ch = prev ? (b.close - prev.close) / prev.close * 100 : (b.close - b.open) / b.open * 100;
    el.innerHTML = `<span class="muted">${esc(sym)} · ${esc(tf)}</span>` +
      `<span>O <b class="${c}">${px(b.open)}</b></span><span>H <b class="${c}">${px(b.high)}</b></span>` +
      `<span>L <b class="${c}">${px(b.low)}</b></span><span>C <b class="${c}">${px(b.close)}</b></span>` +
      `<span class="${cls(ch)}">${pct(ch)}</span>` + (b.volume ? `<span class="muted">Vol ${fmtVol(b.volume)}</span>` : '') +
      (show.ma20 && maVals[20].has(b.time) ? `<span style="color:${C.ma20}">MA20 ${px(maVals[20].get(b.time))}</span>` : '') +
      (show.ma50 && maVals[50].has(b.time) ? `<span style="color:${C.ma50}">MA50 ${px(maVals[50].get(b.time))}</span>` : '');
  }
  const lastLegend = () => legend(rows[rows.length - 1], rows[rows.length - 2]);
  chart.subscribeCrosshairMove((p) => {
    const i = p && p.time ? rows.findIndex((b) => b.time === p.time) : -1;
    if (i >= 0) legend(rows[i], rows[i - 1]); else lastLegend();
  });

  // The open time of the loaded candle containing a time, or null if it is older than all.
  function barTime(sec) {
    const x = sec + TZ;
    let lo = 0, hi = rows.length - 1, ans = -1;
    while (lo <= hi) { const m = (lo + hi) >> 1; if (rows[m].time <= x) { ans = m; lo = m + 1; } else hi = m - 1; }
    return ans < 0 ? null : rows[ans].time;
  }
  const step = () => rows.length > 1 ? rows[rows.length - 1].time - rows[rows.length - 2].time : 60;

  // full = a different chart: replace the candles. Otherwise patch in what is new.
  let guideRows = [];
  function setBars(p, full) {
    const fresh = p.rows.map(bar);
    if (full) { rows = fresh; guideRows = p.rows; }
    else if (fresh.length) {
      rows = rows.filter((b) => b.time < fresh[0].time).concat(fresh);
      guideRows = guideRows.filter((r) => r[0] < p.rows[0][0]).concat(p.rows);
    }
    const m20 = smaOf(rows, 20), m50 = smaOf(rows, 50);
    maVals = { 20: new Map(m20.map((v) => [v.time, v.value])), 50: new Map(m50.map((v) => [v.time, v.value])) };
    if (full) {
      candles.setData(rows.map(paint));
      volume.setData(rows.map((b) => ({ time: b.time, value: b.volume, color: volColor(b) })));
      ma20.setData(m20); ma50.setData(m50);
    } else {
      for (const b of fresh) {
        candles.update(paint(b));
        volume.update({ time: b.time, value: b.volume, color: volColor(b) });
        if (maVals[20].has(b.time)) ma20.update({ time: b.time, value: maVals[20].get(b.time) });
        if (maVals[50].has(b.time)) ma50.update({ time: b.time, value: maVals[50].get(b.time) });
      }
    }
    if (rows.length) {
      const last = rows[rows.length - 1].time, s = step();
      future.setData(Array.from({ length: PROJECT }, (_, k) => ({ time: last + (k + 1) * s })));
    }
    if (full) chart.timeScale().scrollToRealTime();
  }

  function drawChannels() {
    const found = (pic && pic.channels) || [];
    const byScale = Object.fromEntries(found.map((c) => [c.scale, c]));
    for (const k of Object.keys(CH)) {
      const c = byScale[k], [s0, s1] = chSeries[k];
      if (!c || !show.channels || !rows.length) { s0.setData([]); s1.setData([]); continue; }
      const seg = (l) => {
        const a = Date.parse(l.from.time) / 1000 + TZ, b = Date.parse(l.to.time) / 1000 + TZ;
        return a < b ? [{ time: a, value: l.from.price }, { time: b, value: l.to.price }] : [];
      };
      const lower = c.base === 'support';
      s0.setData(seg(lower ? c.lower : c.upper));                       // the side through the touches
      s1.setData(c.parallel ? seg(lower ? c.upper : c.lower) : []);     // the parallel, when confirmed
    }
    $('#chanInfo').innerHTML = !show.channels ? '' : !found.length ? '<span class="faint">no intact trend lines in view</span>' : found.map((c) => {
      const o = CH[c.scale];
      const what = c.parallel ? `${c.dir === 'flat' ? 'sideways' : c.dir} channel` : `${c.dir === 'flat' ? 'flat' : c.dir === 'up' ? 'rising' : 'falling'} ${c.base} line`;
      const where = c.parallel ? ` · price at ${Math.round(Math.max(0, Math.min(1, c.position)) * 100)}% of it` : '';
      return `<span><span class="sw${o.lineStyle ? ' dash' : ''}" style="border-color:#fff;border-top-width:${o.lineWidth}px"></span><b>${o.label}</b> ${esc(what)} · ${c.touches} touches · ${c.bars} candles${where}</span>`;
    }).join('');
  }

  function drawOverlays() {
    for (const s of extra) chart.removeSeries(s);
    extra = [];
    for (const l of priceLines) candles.removePriceLine(l);
    priceLines = [];
    ma20.applyOptions({ visible: show.ma20 });
    ma50.applyOptions({ visible: show.ma50 });
    volume.applyOptions({ visible: show.vol });
    drawChannels();
    if (!pic || !rows.length) { candles.setMarkers([]); return; }
    const marks = [];
    if (show.lines) {
      const add = (data, color, style) => {
        const s = chart.addLineSeries({ ...lineOpts, ...noScale, lineWidth: 1, color, lineStyle: style });
        s.setData(data); extra.push(s);
      };
      const s = step(), last = rows[rows.length - 1].time;
      for (const l of pic.lines) {
        const a = barTime(l.t); if (a == null || last <= a) continue;
        const n = rows.length - 1 - rows.findIndex((b) => b.time === a);
        add([{ time: a, value: l.p }, { time: last + 3 * s, value: l.p + l.s * (n + 3) }], C.gold, 0);
      }
      pic.guides.forEach((_, i) => add(guideRows.map((r) => r[8 + i] ? { time: r[0] + TZ, value: r[8 + i] } : { time: r[0] + TZ }), 'rgba(91,156,246,.6)', 1));
      if (pic.average) priceLines.push(candles.createPriceLine({ price: pic.average, color: C.flat, lineWidth: 1, lineStyle: 1, axisLabelVisible: true, title: '50-day avg' }));
      for (const b of rows) if (b.broke) marks.push({ time: b.time, position: 'belowBar', color: C.gold, shape: 'arrowUp', size: 0.5 });
    }
    if (show.trades) {
      for (const m of pic.marks) {
        const t = barTime(m.t); if (t == null) continue;
        if (m.kind < 2) {
          marks.push({ time: t, position: m.kind ? 'aboveBar' : 'belowBar', color: m.kind ? C.down : C.up, shape: m.kind ? 'arrowDown' : 'arrowUp', text: 'in' });
        } else {
          const done = S.trades.find((x) => x.symbol === sym && x.exit === m.price);
          marks.push({ time: t, position: 'aboveBar', color: m.kind === 2 ? C.up : C.down, shape: 'circle', text: done ? rr(done.r) : '' });
        }
      }
    }
    const COLOR = [C.blue, C.down, C.up];
    for (const l of pic.levels) priceLines.push(candles.createPriceLine({ price: l.price, color: COLOR[l.kind], lineWidth: 1, lineStyle: 2, axisLabelVisible: true, title: l.label }));
    marks.sort((a, b) => a.time - b.time);
    candles.setMarkers(marks);
  }

  async function loadChart() {
    // Start over when the chart or the trades on this symbol change, since that recolours candles.
    const key = sym + ' ' + tf, now = JSON.stringify(S.history.filter((h) => h.Symbol === sym).map((h) => [h.ID, h.Status, h.Stop]));
    const full = key !== loaded || now !== idea || !rows.length;
    const since = full ? 0 : rows[rows.length - 1].time - TZ;
    const want = run;
    const p = await get(`api/candles?symbol=${encodeURIComponent(sym)}&tf=${tf}&since=${since}`);
    if (want !== run) return;
    pic = p; idea = now; loaded = p.rows.length || !full ? key : '';
    setBars(p, full); drawOverlays(); lastLegend();
    $('#chartStatus').textContent = p.error || (rows.length ? '' : `Loading ${tf} candles…`);
  }

  /* ---------- symbol, timeframe and toggles ---------- */
  function choose() {
    if (auto) [sym, tf] = S.newest;
    if (!S.markets.some((m) => m.symbol === sym)) sym = S.markets.length ? S.markets[0].symbol : '';
  }
  function select(symbol, timeframe) {
    const m = S.markets.find((x) => x.symbol === symbol);
    auto = false;
    const next = timeframe || tf || (m && m.timeframes[0]);
    if (symbol !== sym || next !== tf) { rows = []; pic = null; setBars({ rows: [] }, true); drawOverlays(); legend(); $('#chartStatus').textContent = `Loading ${next} candles…`; }
    sym = symbol; tf = next;
    refresh();
  }
  const newChart = () => { rows = []; loaded = ''; refresh(); };
  document.querySelectorAll('.toggle[data-t]').forEach((b) => b.addEventListener('click', () => {
    const t = b.dataset.t;
    if (t === 'auto') { auto = !auto; renderControls(); newChart(); return; }
    show[t] = !show[t]; store.set('gtt-show', JSON.stringify(show)); renderControls();
    if (t === 'bytrade') candles.setData(rows.map(paint));
    drawOverlays(); lastLegend();
  }));
  $('#tfs').addEventListener('click', (e) => { const b = e.target.closest('button'); if (b) select(sym, b.dataset.tf); });
  $('#syms').addEventListener('click', (e) => { const b = e.target.closest('button'); if (b) select(b.dataset.s); });
  function renderControls() {
    if (!S) return;
    const seg = (id, items) => { const html = items.join(''); if ($(id).dataset.html !== html) { $(id).dataset.html = html; $(id).innerHTML = html; } };
    seg('#syms', S.markets.map((m) => `<button class="${m.symbol === sym ? 'on' : ''}" data-s="${esc(m.symbol)}">${esc(m.symbol.replace('/USD', ''))}</button>`));
    seg('#tfs', S.timeframes.map((t) => `<button class="${t === tf ? 'on' : ''}" data-tf="${esc(t)}">${esc(t)}</button>`));
    document.querySelectorAll('.toggle[data-t]').forEach((b) => b.classList.toggle('on', b.dataset.t === 'auto' ? auto : !!show[b.dataset.t]));
  }

  /* ---------- header & tiles ---------- */
  let prevPrice = null, offline = false;
  function renderHeader() {
    const m = S.markets.find((x) => x.symbol === sym);
    $('#sym').textContent = sym || '—';
    const p = $('#price');
    // Until the first price arrives, show the chart's newest close.
    p.textContent = px((m && m.last) || (rows.length && rows[rows.length - 1].close));
    if (m && prevPrice && prevPrice[0] === sym && m.last !== prevPrice[1]) {
      p.style.color = m.last > prevPrice[1] ? C.up : C.down;
      clearTimeout(p._t); p._t = setTimeout(() => { p.style.color = ''; }, 700);
    }
    prevPrice = m ? [sym, m.last] : null;
    const ch = $('#chg');
    ch.className = 'chg num ' + cls(m && m.change);
    ch.textContent = m && m.last ? pct(m.change) + ' 24h' : '';
    if (m) document.title = `${sym} ${px(m.last)} · GoTrendTrader`;
    $('#badges').innerHTML = (S.simulated ? '<span class="badge test">Simulated</span>' : '<span class="badge live">Live data</span>') +
      `<span class="badge" title="${esc(S.header)}">${esc(S.source)}</span><span class="badge">v${esc(S.version)} · view only</span>`;
    const msg = offline ? 'Connection lost. Is GoTrendTrader still running? Reconnecting…'
      : S.stopped ? 'STOPPED: the drawdown cut-off was reached. No new trades.' : S.problems.map((x) => x.replace(/^! /, '')).join(' · ');
    const ab = $('#alertbar');
    ab.className = 'alertbar' + (msg ? ' show' : '') + (offline || S.stopped ? ' err' : ''); ab.textContent = msg;
  }
  const kpi = (label, value, sub, extraHTML = '', cl = '') => `<div class="kpi ${cl}"><div class="label">${label}</div><div class="value">${value}</div><div class="sub">${sub}</div>${extraHTML}</div>`;
  const meter = (frac, kind = '') => `<div class="meter ${kind}"><i style="width:${(Math.max(0, Math.min(1, frac || 0)) * 100).toFixed(1)}%"></i></div>`;
  const heat = (f) => f > .8 ? 'bad' : f > .5 ? 'warn' : '';
  function renderKPIs() {
    const a = S.account, t = S.stats, eq = a.balance + a.openNet, total = eq - a.start;
    const unpriced = S.positions.filter((p) => !p.waiting && !p.last).length;
    $('#kpis').innerHTML = [
      kpi('Account with open trades', money(eq), `<span class="${cls(total)}">${money(total, true)} (${pct(a.start ? total / a.start * 100 : 0, 1)})</span> · start ${money(a.start)}`, '', 'hero'),
      kpi('Closed trades', `<span class="${cls(a.profit)}">${money(a.profit, true)}</span>`, `balance ${money(a.balance)}`, '', 'hero'),
      kpi('Open profit', `<span class="${cls(a.openNet)}">${money(a.openNet, true)}</span>`, unpriced ? `${unpriced} not priced yet` : 'after fees and slippage'),
      kpi('If stops hit', `<span class="${cls(a.atStops)}">${money(a.atStops, true)}</span>`, `account ${money(a.balance + a.atStops)}`),
      kpi('Slots', `${a.slots} / ${a.maxSlots}`, 'orders and positions', meter(a.slots / (a.maxSlots || 1), a.slots >= a.maxSlots ? 'warn' : '')),
      kpi('Win rate · PF', t.n ? `${t.winRate.toFixed(0)}% · ${t.pf ? t.pf.toFixed(2) : '—'}` : '—', `${t.n} trade${t.n === 1 ? '' : 's'}`),
      kpi('Average trade', t.n ? `<span class="${cls(t.avgR)}">${rr(t.avgR)}</span>` : '—', t.n ? `${rr(t.avgWin)} / ${rr(t.avgLoss)}` : 'no closed trades'),
      kpi('Drawdown', `<span class="${a.drawdown > 0 ? 'down' : ''}">${a.drawdown.toFixed(1)}%</span>`, `cut-off ${a.maxDrawdown}%`, meter(a.drawdown / (a.maxDrawdown || 1), heat(a.drawdown / (a.maxDrawdown || 1)))),
    ].join('');
  }

  /* ---------- positions, watchlist, risk ---------- */
  function gauge(p) {
    const dir = p.side === 'short' ? -1 : 1, risk = Math.abs(p.entry - (p.initial || p.stop)) || Math.abs(p.entry - p.stop);
    let far = parseFloat(String(p.target).replace(/,/g, '')), name = 'target';
    if (p.target === 'trailing') { far = p.entry + dir * Math.max(3 * risk, (p.last - p.entry) * dir); name = 'trailing'; }
    if (!p.last || !isFinite(far) || far === p.stop) return '';
    const f = (v) => (Math.max(0, Math.min(1, (v - p.stop) / (far - p.stop))) * 100).toFixed(1);
    return `<div class="gauge"><div class="entry" style="left:${f(p.entry)}%"></div><div class="now" style="left:${f(p.last)}%"></div></div>
      <div class="gauge-lbl"><span class="down">stop ${px(p.stop)}</span><span class="blue">in ${px(p.entry)}</span><span class="up">${name}${name === 'target' ? ' ' + esc(p.target) : ''}</span></div>`;
  }
  function renderPositions() {
    const ps = S.positions, waiting = ps.filter((p) => p.waiting).length;
    $('#posRight').textContent = `${ps.length - waiting} open · ${waiting} waiting`;
    $('#positions').innerHTML = ps.length ? ps.map((p) => {
      const priced = !p.waiting && p.last > 0;
      const fact = (k, v) => `<div><span>${k}</span><b>${v}</b></div>`;
      return `<div class="pos" data-s="${esc(p.symbol)}" data-tf="${esc(p.tf)}">
        <div class="row1"><span class="side-tag ${p.side === 'short' ? 'short' : 'long'}">${p.side === 'short' ? '▼ SHORT' : '▲ LONG'}</span>
          <b>${esc(p.symbol.replace('/USD', ''))}</b><span class="muted">#${p.id} ${esc(p.setup)}</span>${p.flags.map((f) => `<span class="flag">${esc(f)}</span>`).join('')}
          <div class="pnl ${priced ? cls(p.pnl) : ''}">${p.waiting ? '<small class="gold">waiting</small>' : priced ? `${money(p.pnl, true)}<small>${rr(p.r)}</small>` : '—'}</div></div>
        ${p.waiting ? `<div class="why">${p.side === 'short' ? 'Sell' : 'Buy'} limit at <b class="num">${px(p.entry)}</b>. Price is ${pct(p.away)} from it · good for ${dur(p.expires)}</div>` : gauge(p)}
        <div class="facts">
          ${fact('Stop', px(p.stop))}${fact('Price', px(p.last))}${fact('Size', money(p.notional))}
          ${fact('Risk', p.riskPct + '%')}${fact(p.waiting ? 'Target' : 'If stopped', p.waiting ? esc(p.target) : money(p.atStop, true))}${fact(p.waiting ? 'R:R' : 'Held', p.waiting ? esc(p.rr) : dur(p.mins))}
        </div>
        ${p.judge ? `<div class="why muted" title="${esc(p.judge)}">judge: ${esc(p.judge)}</div>` : ''}
      </div>`;
    }).join('') : '<div class="empty">Flat. Watching for a setup.</div>';
  }
  $('#positions').addEventListener('click', (e) => { const c = e.target.closest('.pos'); if (c) select(c.dataset.s, c.dataset.tf); });
  function renderWatch() {
    $('#watch').innerHTML = S.markets.map((m) => `<button class="watch${m.stale ? ' stale' : ''}" data-s="${esc(m.symbol)}" aria-pressed="${m.symbol === sym}">
      <b>${esc(m.symbol.replace('/USD', ''))}</b><span class="px">${px(m.last)}</span><span class="chg ${cls(m.change)}">${m.last ? pct(m.change) : ''}</span>
      <span class="st${/BREAKING|GET READY/.test(m.status) ? ' hot' : ''}">${esc(m.status)}</span>
      <span class="more">${esc([m.atr && 'ATR ' + m.atr, m.moving, m.trend && '50-day ' + m.trend].filter(Boolean).join(' · '))}</span></button>`).join('');
  }
  $('#watch').addEventListener('click', (e) => { const b = e.target.closest('.watch'); if (b) select(b.dataset.s); });
  function renderRisk() {
    const a = S.account;
    const row = (k, frac, v, kind) => `<div class="riskrow"><span class="k">${k}</span>${frac == null ? '<span></span>' : meter(frac, kind)}<span class="v">${v}</span></div>`;
    const dd = a.drawdown / (a.maxDrawdown || 1);
    $('#riskRight').textContent = S.stopped ? 'stopped' : '';
    $('#risk').innerHTML = row('Slots', a.slots / (a.maxSlots || 1), `${a.slots}/${a.maxSlots}`, '') +
      row('Drawdown', dd, `${a.drawdown.toFixed(1)}% / ${a.maxDrawdown}%`, heat(dd)) +
      row('If stops hit', null, `<span class="${cls(a.atStops)}">${money(a.atStops, true)}</span>`) +
      row('Market', null, esc(S.market || 'unknown'));
  }

  /* ---------- panes ---------- */
  const block = (title, lines) => (title ? `<h3>${esc(title)}</h3>` : '') + `<pre class="txt">${esc(lines.join('\n'))}</pre>`;
  function sections(page) {
    const groups = [];
    for (const p of S.panels) {
      if (p.page !== page || !p.lines.length) continue;
      const last = groups[groups.length - 1];
      last && last[0] === p.title ? last[1].push(...p.lines) : groups.push([p.title, [...p.lines]]);
    }
    return groups;
  }
  function renderText() {
    const list = (groups) => groups.length ? '<div class="cols">' + groups.map((g) => block(...g)).join('') + '</div>' : '<div class="empty">Nothing to show yet.</div>';
    const news = S.panels.filter((p) => p.page === 0).flatMap((p) => p.lines);
    $('#pane-signals').innerHTML = list((news.length ? [['News due', news]] : []).concat(sections(1)));
    $('#pane-books').innerHTML = list(sections(2));
    const briefs = S.panels.map((p) => p.brief).filter(Boolean);
    $('#pane-context').innerHTML = list([['This chart', (pic && pic.context) || []], ['Account', S.summary], ['Also', briefs], ['Strategies', [S.header]]].filter((g) => g[1].length));
  }

  let tradeFilter = 'all';
  const cols = ['#', 'Opened', 'Setup', 'Symbol', 'Side', 'Entry', 'Stop', 'Target', 'R:R', 'Status', 'Closed', 'Exit', 'Result', '%', 'Reason'];
  const cells = (h) => [h.ID, at(h.Opened), h.Setup, h.Symbol, h.Side, h.Entry, h.Stop, h.Target, h.RR, h.Status, at(h.Closed), h.Exit || '—', h.Result || '—', h.Percent || '—', h.Why];
  function renderTrades() {
    let list = S.history;
    if (tradeFilter === 'win') list = list.filter((h) => h.ResultR > 0);
    if (tradeFilter === 'loss') list = list.filter((h) => h.ResultR < 0);
    $('#cTrades').textContent = S.stats.n || '';
    $('#totals').textContent = S.totals.join(' · ');
    $('#tradeTable').innerHTML = '<tr>' + cols.map((c) => `<th>${c}</th>`).join('') + '</tr>' +
      (list.length ? list.slice(0, 300).map((h) => '<tr>' + cells(h).map((v, i) => `<td class="${i === 12 || i === 13 ? 'num ' + cls(h.ResultR) : i === 14 ? 'why muted' : 'num'}">${esc(v)}</td>`).join('') + '</tr>').join('')
        : `<tr><td colspan="${cols.length}" class="empty">No trades.</td></tr>`);
  }
  $('#tradeFilter').addEventListener('click', (e) => {
    const b = e.target.closest('button'); if (!b || !S) return;
    tradeFilter = b.dataset.f; document.querySelectorAll('#tradeFilter button').forEach((x) => x.classList.toggle('on', x === b)); renderTrades();
  });
  $('#csv').addEventListener('click', () => {
    if (!S) return;
    // A leading quote stops a spreadsheet reading a cell as a formula.
    const q = (v) => { let s = String(v).replace(/−/g, '-'); if (/^[=+@]/.test(s)) s = "'" + s; return '"' + s.replace(/"/g, '""') + '"'; };
    const text = [cols].concat(S.history.map(cells)).map((r) => r.map(q).join(',')).join('\n');
    const a = document.createElement('a');
    a.href = URL.createObjectURL(new Blob([text], { type: 'text/csv' })); a.download = 'gotrendtrader-history.csv'; a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  });

  let eqChart = null, eqSeries = null, eqKey = '';
  function group(trades, key, label) {
    const g = new Map();
    for (const t of trades) { if (!g.has(t[key])) g.set(t[key], []); g.get(t[key]).push(t); }
    const list = [...g].sort((a, b) => b[1].length - a[1].length);
    return `<tr><th>${label}</th><th class="r">Trades</th><th class="r">Win</th><th class="r">Avg R</th><th class="r">P&amp;L</th></tr>` + (list.length ? list.map(([k, v]) => {
      const avg = v.reduce((s, t) => s + t.r, 0) / v.length, sum = v.reduce((s, t) => s + t.pnl, 0);
      return `<tr><td>${esc(k)}</td><td class="r num">${v.length}</td><td class="r num">${(v.filter((t) => t.r > 0).length / v.length * 100).toFixed(0)}%</td><td class="r num ${cls(avg)}">${rr(avg)}</td><td class="r num ${cls(sum)}">${money(sum, true)}</td></tr>`;
    }).join('') : '<tr><td colspan="5" class="empty">No closed trades yet.</td></tr>');
  }
  function renderPerf() {
    if (!$('#pane-perf').classList.contains('on')) return;
    const t = S.stats, a = S.account;
    const stat = (label, value) => `<div class="stat"><div class="label">${label}</div><div class="value">${value}</div></div>`;
    $('#perfStats').innerHTML = stat('Net closed', `<span class="${cls(a.profit)}">${money(a.profit, true)}</span>`) + stat('Trades', t.n) +
      stat('Win rate', t.n ? t.winRate.toFixed(0) + '%' : '—') + stat('Profit factor', t.pf ? t.pf.toFixed(2) : '—') +
      stat('Avg winner', `<span class="up">${rr(t.avgWin)}</span>`) + stat('Avg loser', `<span class="down">${rr(t.avgLoss)}</span>`) + stat('Per trade', `<span class="${cls(t.avgR)}">${rr(t.avgR)}</span>`);
    $('#perfNote').textContent = t.n > S.trades.length ? `The tables below cover the last ${S.trades.length} of ${t.n} trades.` : '';
    $('#perfSym').innerHTML = group(S.trades, 'symbol', 'Symbol');
    $('#perfTF').innerHTML = group(S.trades, 'tf', 'Timeframe');
    if (!eqChart) {
      eqChart = LW.createChart($('#eqChart'), { ...chartOpts, rightPriceScale: { borderColor: C.line }, localization: { priceFormatter: (v) => money(v) } });
      eqSeries = eqChart.addBaselineSeries({ baseValue: { type: 'price', price: a.start }, topLineColor: C.up, topFillColor1: 'rgba(38,166,154,.28)', topFillColor2: 'rgba(38,166,154,.02)',
        bottomLineColor: C.down, bottomFillColor1: 'rgba(239,83,80,.02)', bottomFillColor2: 'rgba(239,83,80,.28)', lineWidth: 2, priceLineVisible: false });
    }
    const key = JSON.stringify(S.curve);
    if (key === eqKey) return; eqKey = key;
    let last = 0;
    eqSeries.setData(S.curve.map(([time, value]) => { let x = time + TZ; if (x <= last) x = last + 1; last = x; return { time: x, value }; }));
    eqChart.timeScale().fitContent();
  }

  /* ---------- tabs and keys ---------- */
  function openTab(name, scroll) {
    const b = document.querySelector(`.tabs button[data-pane="${name}"]`);
    if (!b) return;
    document.querySelectorAll('.tabs button').forEach((x) => x.classList.toggle('on', x === b));
    document.querySelectorAll('.pane').forEach((p) => p.classList.toggle('on', p.id === 'pane-' + name));
    if (name === 'perf' && S) renderPerf();
    if (scroll) $('#details').scrollIntoView({ behavior: 'smooth' });
  }
  document.querySelector('.tabs').addEventListener('click', (e) => { const b = e.target.closest('button'); if (b) openTab(b.dataset.pane); });
  if (location.hash.length > 1) openTab(location.hash.slice(1), true);
  addEventListener('keydown', (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || !S) return;
    const k = e.key, tfs = S.timeframes, panes = { s: 'signals', h: 'trades', b: 'books', '?': 'help' };
    if (panes[k]) openTab(panes[k], true);
    else if (k === 'm') scrollTo({ top: 0, behavior: 'smooth' });
    else if (k === 'a') document.querySelector('[data-t="auto"]').click();
    else if (k === 'n') { const all = S.markets.map((m) => m.symbol); select(all[(all.indexOf(sym) + 1) % all.length]); }
    else if (k === '[' || k === ']') select(sym, tfs[Math.max(0, Math.min(tfs.length - 1, tfs.indexOf(tf) + (k === ']' ? 1 : -1)))]);
    else if (k >= '1' && k <= '9' && tfs[k - 1]) select(sym, tfs[k - 1]);
  });

  /* ---------- sound: the terminal rings on a new order, a fill, a stop move and a close ---------- */
  let sound = false, audio = null, heard = null;
  function ring() {
    const now = new Set(S.positions.map((p) => `${p.id} ${p.waiting} ${p.movedAt}`).concat(S.trades.map((t) => 'closed ' + t.id)));
    const news = heard && [...now].some((k) => !heard.has(k)); heard = now;
    if (!news || !sound) return;
    const o = audio.createOscillator(), g = audio.createGain(); o.frequency.value = 880; g.gain.value = .15;
    o.connect(g).connect(audio.destination); o.start(); o.stop(audio.currentTime + .25);
  }
  $('#bell').addEventListener('click', () => { sound = !sound; audio ||= new AudioContext(); $('#bell').textContent = sound ? 'Sound on' : 'Sound off'; $('#bell').classList.toggle('on', sound); refresh(); });

  /* ---------- connection: ask every few seconds, and not at all while the page is hidden (unless sound is on) ---------- */
  const get = async (url) => { const r = await fetch(url, { cache: 'no-store' }); if (!r.ok) throw new Error(r.status); return r.json(); };
  let run = 0, timer = 0;
  // Each panel is redrawn only when what it shows has changed.
  const prev = {};
  const changed = (name, ...parts) => { const k = JSON.stringify(parts); if (prev[name] === k) return false; prev[name] = k; return true; };
  async function refresh() {
    const mine = ++run; clearTimeout(timer);
    try {
      const s = await get('api/state'); if (mine !== run) return;
      S = s; offline = false; $('#dot').className = 'dot on'; choose(); ring(); render();
      if (!document.hidden && sym) { await loadChart(); if (mine !== run) return; renderText(); }
    } catch (e) {
      if (mine !== run) return;
      console.error(e); offline = true; $('#dot').className = 'dot off'; $('#status').textContent = 'reconnecting…'; if (S) renderHeader();
    }
    if (!document.hidden || sound) timer = setTimeout(refresh, 3000);
  }
  function render() {
    renderControls(); renderHeader();
    $('#status').textContent = '';
    if (changed('kpis', S.account, S.stats, S.positions.map((p) => p.last > 0))) renderKPIs();
    if (changed('positions', S.positions)) renderPositions();
    if (changed('watch', S.markets, sym)) renderWatch();
    if (changed('risk', S.account, S.stopped, S.market)) renderRisk();
    if (changed('trades', S.history, S.totals)) renderTrades();
    renderPerf();
  }
  document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
  setInterval(() => { $('#clock').textContent = new Date().toLocaleTimeString([], { hour12: false }); }, 1000);
  refresh();
})();
