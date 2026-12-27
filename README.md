# GoTrendTrader: Trade Monitor

**Version 2026.12.27.7** (also in `version.txt`). The running app shows it at the top of the screen, and `go run . version`
prints it. If they differ from the repo, pull and restart the app.

Watches the market, applies its strategies, and **reports** trade ideas as limit orders
with a stop loss, take profit and risk/reward, then follows each one to its exit.
It cannot place orders: there is no broker connection, account or API key.

## Paper score (not proven, paper only)

Every 5 minutes the app looks for setups on BTC, ETH, SOL, DOGE, BNB and ZEC: sharp
heavy moves (forced buying or selling, exhausting or continuing), breakout retests, wicks,
sweeps and changes of character. A model scores each one from the move, volume, taker
buying (CVD), open interest, trend, Bitcoin, the wick and the time of day. The best are sent
as paper trades with a 3:1 target, a one-day limit and your A+ checklist line by line.

    go run . paper             # results, your picks against the rest, progress to real money
    go run . paper took 3      # record that you took #3

Data comes from OKX's public endpoints; no key is needed. Set `paperScore.costPct` in
`config.json` to the round-trip cost you would really pay.

**What testing showed.** The model was trained on Binance data for 2021-2022 and its alert
level chosen on 2023. On later data, after 0.16% costs, alerts averaged about +0.12R in
2024-2025 and -0.05R to -0.11R in 2026. **It has not shown a profit that holds up.** Live
OKX data also differs from the data it learnt on. Funding payments are not counted.

**Before real money:** at least 90 days and 150 alerted trades, a total above zero after your
real fees, and a largest fall you could live with.

## W alerts (ETH)

A message when a W (double bottom) forms on the 15-minute ETH chart, volume at the second
low is at least 1.5 times normal and a 4-hour bottom is building. Follow-ups say when it
closes above the neckline, carries up to a 1-hour or 4-hour W, or breaks its base.
These are prompts to look, not trades: nothing is ordered and the trade journal is untouched.

    go run . setups            # results, comparing the ones you took with the ones you skipped
    go run . setups took 3     # record that you took #3

Set it up under `wmAlerts` in `config.json`. Each alert shows momentum readings (RSI higher
at the second low, close above the 9 EMA, size of the fall into the base) but does not
filter on them.

**What testing showed** (ETH, 2018 to 2026): taking such setups mechanically did not earn
a reliable profit, and lost with fixed percentage targets. About half of all 15-minute W's
ran 0.75% before breaking their base, and a quarter ran 3%. The point of the alerts is to
find out whether your own selection does better.

## Strategies

| Strategy | Candles | Idea | How it ends |
|---|---|---|---|
| Trend | 1m by default (`timeframe`) | Trend-channel signals | Stop, target, or the strategy reversing |
| Swing | 1h and 4h by default (`swing.timeframes`) | A candle closes through a swing level on volume; a limit waits at the level for the retest | Stop or target only |
| Trail | 4h, and 1h in New York hours (`trailingSwing.timeframes`, `entryHoursUTC`) | A candle closes beyond its 20-candle high or low, in the direction of the 50-day average; a limit waits 0.1 ATR back from that close | Trailing stop only |

**Only Trail is on by default.** Tested on six coins from 2021 to December 2026 with perp fees and funding,
Trend lost on 1m, 5m, 15m and 1h, and Swing did poorly after 2023. Turn them on with `trendEnabled` and `swing.enabled`.

Also tested, and not built because they lost after fees: fading liquidation spikes (using open interest),
failed breaks of yesterday's high or low, opening-range breakouts and their fakeouts, and supply/demand zones;
RSI, MACD and moving-average signals on 5m, 15m, 30m and 1h; and pullback entries (RSI, moving average, fib 50-62%,
support/resistance) timed on 5m with 4h and 1h agreeing. Entering the 4h breakout early on a 1h close looked better in the
earlier years, then failed the final test period.

**Trail entries are limit orders**, so you can copy them: posted when the 4h candle closes, good for 5 candles (20 hours).
The test results in this file were measured entering at the close instead (`marketEntry: true`). A comparison of the two on
4h Binance prices for the six default coins, Kalshi fees, no funding and no account limits:

| Entry | Filled | Total R 2021-2023 | 2024 to June 2025 | July 2025 to Dec 2026 |
|---|---|---|---|---|
| At the close | 100% | +175 | +51 | +76 |
| **Limit 0.1 ATR back** | **94%** | **+164** | **+46** | **+89** |
| Limit 0.25 ATR back | 87% | +156 | +39 | +76 |
| Limit 0.5 ATR back | 75% | +101 | +16 | +81 |

## Alerts

The app can message you when a limit order is posted, filled, cancelled or expired, when a stop moves, when a stop or
target is hit, and on SOXL orders. Put the variables in a `.env` file next to `config.json`, one `NAME=value` per line without
`export`, or set them in the shell. Git ignores `.env`. Don't put them in `config.json`.

**Telegram:** message `@BotFather`, send `/newbot` and copy the token. Send your new bot any message, then open
`https://api.telegram.org/bot<token>/getUpdates` and copy the `chat` `id`.

    export TELEGRAM_BOT_TOKEN=...
    export TELEGRAM_CHAT_ID=...

**Email** (port 587 with STARTTLS; Gmail needs an app password):

    export SMTP_HOST=smtp.gmail.com
    export SMTP_USER=you@gmail.com
    export SMTP_PASS=...
    export ALERT_EMAIL_TO=you@gmail.com

Each message is one fact to a line, with prices shortened (65k) and times in New York time. When a trade closes it also shows
the win rate and total so far, and whether the last 10 trades did better or worse than the 10 before. With a win rate near one
in three, 10 trades swing a lot by chance.

Then run `go run . test-alert`. SMS and Signal aren't built in. Alerts are only sent while the app is running, and
prices are checked about once a minute, so an alert can trail your own order's fill. Place your stop at the exchange.

## Daily spot plan alerts

With `planAlerts.enabled`, the app follows the `plan` rule on a paper account (spot, buy only, no leverage). Once per
finished day (UTC) it sends what to buy or sell to the alerts above. `go run . plan-alert` does the same check once and
exits, for a scheduler. It places no orders and doesn't know your real holdings: match the percentages, not the dollars.
The record is `journal/plan_paper.json`. At `maxDrawdownPct` below its best it stops suggesting buys.

## News days

`newsEvents` in `config.json` lists scheduled releases. From a day before until two hours after each one, the dashboard
shows a warning, and one alert is sent. It doesn't place or block trades, and says nothing about direction: in 2021-2026
testing, Bitcoin's first hour moved about two to three times as much as usual on these days, with no dependable direction.
The list holds the Federal Reserve's 2027 decision dates (tentative until the Fed confirms each). CPI dates are not
included: add them from the Bureau of Labor Statistics schedule, for example
`{ "name": "CPI", "time": "YYYY-MM-DDT08:30:00-05:00" }` (`-04:00` while daylight saving time is on).

## The 1h New York trade

The same breakout on 1h candles, opening trades only on candles that close after 14:00 and up to 21:00 UTC (weekends
included). Exits run at any hour. Replayed through this engine on the app's six coins ($10,000, Kalshi fees, no funding,
0.75% risk), 4h plus 1h with 6 open against 4h alone with 3:

| Period | Profit, 4h only | Profit, both | Largest fall, 4h only | Largest fall, both |
|---|---|---|---|---|
| 2018-2020 | $8,900 | $11,000 | $470 | $860 |
| 2021-2023 | $12,400 | $15,200 | $1,060 | $2,750 |
| 2024-2025 | $5,000 | $6,400 | $740 | $1,710 |
| 2026 | $2,200 | $1,700 | $720 | $690 |

About three times the trades for somewhat more profit and, mostly, bigger drawdowns. Falls here are on closed trades only.
To turn it off, remove `"1h"` from `trailingSwing.timeframes`.

## The trendline breakout (`Line`)

On 4h candles, a close more than 0.1 ATR above the falling line through the last two swing highs (5 candles each side)
places the same kind of order as the breakout: same 50-day filter, sizing and exit. It is a separate trade, so a coin
can be held by both. Bounces off the lower line were tested too and did worse, so they are not traded.

Replayed on the app's six coins ($10,000, 0.2% a round trip, 6 open), adding it to the 4h and 1h New York breakouts:

| Per day | 2018-20 | 2021-23 | 2024-25 | 2026 |
|---|---|---|---|---|
| Without | $9.70 | $12.30 | $9.50 | $5.80 |
| With | $13.90 | $18.80 | $16.00 | $11.10 |

The largest fall was larger in 2018-20 and 2024-25. About 60% of its trades overlap a 4h breakout on the same coin, so
part of the gain is simply more money in that coin. It did little on ten other coins. It was chosen from many variants on
this history, so expect less.

## The trailing stop

A Trail position has no target. Its stop starts 3 ATR from the entry, then follows the lowest low of the last
15 candles (`exitLowBars`; 0 goes back to 3 ATR behind each new close), and only ever tightens. When it moves, the dashboard shows **MOVE STOP** and an alert gives the
new level, so you can move your own stop: at most once per 4h candle. R is measured from the original stop,
and R:R shows as "open" because the reward isn't capped.

**What to expect:** about one trade in three wins, and a few large winners pay for the rest. Losing months
are common, and the account fell 27% from a high in testing. Skipping trades breaks the results.

## Position size and risk

Set `account.equity` to your trading capital. These limits apply to every strategy and are enforced, not just suggested:

| Rule | Default | What it does |
|---|---|---|
| `riskPct` | 0.75 | Each trade is sized to lose this percent at its first stop |
| `maxOpenTrades` | 3 (config.json: 6) | No new trade while this many are open or waiting. Coins tend to fall together |
| `capPerSlot` | off (config.json: on) | No position larger than `maxLeverage` x equity / `maxOpenTrades`, so a full set never borrows |
| `maxDrawdownPct` | 35 | After finished trades take the balance this far below its best, no new trades open until you resume |
| `maxLeverage` | 1 | Largest position, as a multiple of capital |

After losses, sizes shrink with the balance. While `savings.enabled` is false, profit stays in the account and compounds;
when it's true, profit above the capital is left for savings rather than risked.
After a cut-off, open trades are still followed to their stops. Re-test, then run `go run . review -resume`.

How the defaults were chosen: 2021 to June 2025 history at Kalshi fees, open trades valued daily, then checked on July 2025
to December 2026. The last two columns are from 1,500 reshuffled three-year histories.

| Risk, most open | Growth a year, 2021-2026 | Largest drawdown | Bad-case drawdown (1 in 20) | Chance of losing money over 3 years |
|---|---|---|---|---|
| 0.5%, 3 trades | 16% | 19% | 28% | 7% |
| **0.75%, 3 trades, 35% cut-off** | **23%** | **27%** | **35%** | **11%** |
| 1%, 3 trades | 31% | 34% | 49% | 9% |
| 1%, 4 trades (the old setting) | 27% | 40% | 59% | 15% |

Cutting risk as losses grow, and pausing for a set time, were tested too. They gave a worse return for the drawdown, because
this strategy's large wins often follow losing streaks. The cut-off is there for when the strategy itself has stopped working.

## How risk adapts

With `adaptRisk` on, each trade's risk depends on whether Bitcoin's daily moves over the last 30 days are smaller or larger than
over the last 90:

| Bitcoin | Risk per trade | Average result, 2021-2026 |
|---|---|---|
| Calming down (under 85%) | `calmRiskPct`, 1% | +0.47R |
| Normal | `riskPct`, 0.75% | +0.17R |
| Getting wilder (over 115%) | `wildRiskPct`, 0.375% | +0.05R |

It raised growth from 24% to 29% a year in testing with the same 23% largest drawdown, and the order held in most periods and
settings. On 12 coins not used to find it, the effect was weak, so treat it as likely rather than proven. `review` shows live results
by market state so it can be checked.

Also tested, and not used because each helped in one period and hurt in another: bull or bear market, fear and greed, how
many coins are trending together, trading only with Bitcoin's trend, and raising risk after wins.

**Which coins:** BTC, ETH, SOL, DOGE and BNB made money in every test period, and ZEC over the whole of it. XRP, UNI and HYPE were
tested and left out. This list grew 32% a year in testing with a 16% largest drawdown, but the coins were picked using those same
results, so expect less. The tables elsewhere here use XRP in place of ZEC. `review` shows live results by coin.

**A caution about the strategy itself:** on those same 12 coins it only broke even. The results on the main six may owe something to
which coins they are, so expect less than the tables show until paper trading says otherwise.

## SOXL, once a day

    go run . soxl            # paper account, and what it would hold now
    go run . backtest-soxl   # test it on all available daily prices

A separate $10,000 paper account (`soxlTrend` in `config.json`). Five minutes before each US market close it decides how much SOXL
to hold: nothing below its 200-day average; above it, enough to keep yearly swings near 40%. It ignores changes
under 10 points, which leaves about 22 orders a year. **The app has to be running then.** If it isn't, that day is skipped.

In testing it fell 50% from a high at worst, against 91% for holding, and grew less than holding did. The crypto account's 35%
cut-off doesn't apply to it. Prices come from Yahoo Finance's free, unofficial data. While the market is closed, the screen also
shows the price of WEEX's round-the-clock SOXL contract, for reference only. Neither needs an account or API key.

Day trading SOXL was tested and left out. Its gains came overnight: holding only from open to close lost 96% from 2016 to 2026. The
best of 151 day-trading setups failed on 2024-2025 prices.

## Moving profit into savings

Sweeps are on hold by default. Set `savings.enabled` to true to use them.


    go run . sweep              # what to move out, and how much spot to buy
    go run . sweep -done 500    # record that you moved $500

Once finished trades take the balance `savings.sweepAbovePct` over your capital, `sweep` says how much to move and splits it
by `savings.buy`. You make the transfer and the purchase; the app can't. It counts trades at their suggested size, so
it matches your account only if you took them all.

## Reviewing results

`go run . review` compares finished trades with what testing predicted and says whether they're in the normal range.
Look daily for anything broken, but don't change settings on a few days' results.

## Seeing a trade coming

A coin's status turns to **GET READY** when price is within 0.75 ATR of a breakout level, and **BREAKING** once it's through.
The trade still needs the 4h candle to close there. The ALIGN line shows trend, RSI and MACD on 4h, 1h, 15m and 5m for the
coin on the chart. It's for reference: requiring them to agree made no real difference to results.

## Fees

Every result in the dashboard, journal and `backtest-recorded` is after `fees` for the selected source. Funding on
perps isn't included. The defaults are WEEX VIP 3, OKX regular, Kalshi under $100K a month, and Kraken spot's
lowest tier. Check them against your account.

## Key levels

The LEVELS line shows yesterday's high and low (UTC), the first 30 minutes of the New York session, and whether
a break of yesterday's range has failed. They're for reference only.

## Limit orders: following along yourself

Every entry is posted as a limit order **before** it can fill, with its price, stop,
target and expiry, so you can place the same order.

- **Filling:** later candles must trade *through* the limit by `fillBufferPct`. Touching it
  isn't enough, because other orders may be ahead in the queue. A gap fills at the better open.
- **Not filled:** an order that expires, is cancelled by an opposite signal, or sees price
  reach the target first is logged as "Not filled" and isn't counted as a trade.
- **Conservative rules:** in the candle of the fill, only the stop is checked. That
  candle's high or low may have come before the fill, so it can't prove the target was reached.
- **Still not the same as real fills:** queue position and partial fills can't be known from
  candles. The trend strategy's reversal exit is assumed to happen at the candle's close.

## Run it

    go run .                 # live dashboard
    go run . history         # past trade ideas and their results
    go run . backtest        # backtest the trend strategy on cached data
    go run . backtest-swing  # backtest the swing strategy on cached data
    go run . backtest-trail  # backtest the trailing-stop strategy on cached data
    go run . backtest-recorded  # backtest every strategy on recorded live data, after fees
    go run . review          # compare results so far with testing
    go run . sweep           # profit to move into long-term spot
    go run . test-alert      # check Telegram and email alerts
    go run . plan            # long-term holdings: how much of each coin to hold now
    go run . data            # recorded data and the space it uses
    go run . help            # all options

Keys: `1`-`9` or `[` `]` chart timeframe · `n` next symbol · `z` wide candles · `a` auto chart · `h` history (`↑`/`↓` to scroll) · `?` help · `q` quit

## Timeframes

`5s 1m 5m 15m 1h 4h 8h 12h 1d`

**On the chart**, keys `1` to `9` switch instantly. This is for viewing only: the strategies
keep running on their own timeframes, so it can't affect an open order.

**On a phone.** In a window under 100 characters wide, each candle is drawn three characters wide, so fewer fit but
their bodies show. Press `z` to switch either way. Turning the phone sideways and using a smaller font helps too; the
dashboard needs at least 60 characters.

**Reading the chart.** The key on the top line names each colour.

- Candles are gray until the app has a trade on the coin, then green through a long and red through a short,
  until it closes. These are the app's own ideas, from any timeframe, not the positions at your exchange.
- `EMA 21` and `EMA 50` are labelled at the right edge. They are a guide only: no strategy trades on them.
- The `50-day avg` line is the one the breakout does use: it buys only while the last day closed above it. When it
  is off the chart, its value still shows in the key. Charts without 50 days of candles leave it out.
- The upper trendline joins the last two swing highs, and the lower one the newest two swing lows that price has not
  closed under since; if every such line is broken, no lower line is drawn. `↑` marks a candle that
  closed above a falling upper line. The `Line` strategy buys that break (see below) only above the 50-day average, and
  both look back 100 candles, however many are on screen. The lower line is a guide only.

**For a strategy**, set `timeframe` (trend) and `swing.timeframes` in `config.json`, or run:

    go run . -timeframe 5m -swing 4h,1d

| Timeframe | Kraken | WEEX, OKX, Kalshi | Test data |
|---|---|---|---|
| 1m 5m 15m 1h 4h 1d | The exchange's candles | The exchange's candles; Kalshi's are combined from 1m and 1h | Sped up |
| 8h 12h | Combined from 4h candles | Combined from 4h candles | Sped up |
| 5s | Built from public trades; a 5s period with no trades has no candle | Not available | True speed |

Kraken returns up to 720 candles, so 8h and 12h charts start with about 360 and 240.
Test data is sped up so long timeframes still move: only 5s runs at its true speed. Scheduled
test orders cover both strategies, because real breakouts are rare.

Send output to a file or pipe (`go run . > ideas.log`) to get plain-text alerts
instead of the dashboard.

## Switching to real market data

Set `source` in `config.json`, or run:

    go run . -source weex     # WEEX perps
    go run . -source okx      # OKX perps
    go run . -source kalshi   # Kalshi perps
    go run . -source kraken   # Kraken spot
    go run . -source test     # simulated prices, clearly labelled

Check that you're allowed to trade on a venue where you live before opening an account there. SOXL and other
US-listed ETFs are not available from these feeds.

## How the levels are set

| Level | Trend | Swing |
|---|---|---|
| Limit | `limitOrders.offsetATR` better than the signal close | `swing.limitOffsetATR` on the breakout side of the level |
| Stop loss | Limit ∓ an ATR multiple (`safety.atrStopMult`, adjusted for volatility) | `swing.stopBufferATR` beyond the level |
| Take profit | The far side of the trend channel, within `minRiskReward`..`maxRiskReward` | The next swing level; skipped if that leaves less than `swing.minRiskReward`; otherwise capped at `swing.maxRiskReward` |
| Expiry | `limitOrders.validBars` candles | `swing.retestWindowBars` candles |

If one candle touches both stop and target, the stop is assumed to have come first.
All results are hypothetical. `backtest` is the exception on costs: it takes none off, and it picks each
day's settings using that same day's prices, so its profits are not achievable.

## Is the trailing-stop strategy profitable?

Replayed through this engine on six coins (BTC, ETH, SOL, XRP, DOGE, BNB; Binance prices, Kalshi fees, real
funding, 0.75% risk per trade, 3 trades at most) with the 3 ATR trailing stop (before `exitLowBars`):

| Period | Trades | Wins | Growth | Largest drawdown |
|---|---|---|---|---|
| 2021-2023, used to choose settings | 377 | 34% | x1.69 | 13% |
| 2024 to June 2025, used to choose settings | 200 | 40% | x1.30 | 9% |
| July 2025 to December 2026, not used to choose | 197 | 31% | x1.32 | 20% |

35 of 71 months made money. Drawdown here is measured on closed trades; valuing open trades daily, it reached 27%.

**The 15-candle-low exit (December 2026).** Replayed through this engine on the app's six coins (Binance prices,
Kalshi fees, no funding, 0.75% risk on $10,000, no limit on open trades), 2018 to December 2026, profit was about 27%
higher than with the 3 ATR stop: better in 2018-20, 2021-23 and 2026, slightly worse in 2024-25. Lengths of 10 to 20
candles helped too. It was picked from about 20 variants on these same years, so expect less than that.

`go run . backtest-trail` runs it on cached SOXL and compares it with holding. It is tuned for crypto, not SOXL.

## Is the swing strategy profitable?

Not on the data available so far. `go run . backtest-swing` replays about 10 years of cached
SOXL candles through the same engine the monitor uses, and both timeframes lose overall. No
setting tried held up across both early and recent years. Treat it as something to evaluate
with real crypto data, not as a proven edge.

To try it on daily candles: `go run . -swing 1d`. The backtest reads `swing.timeframes` too.

## Recording market data

While the app runs on real data it saves finished candles for later backtests, in
`data/recorded/<source>/BTC-USD/1m/2026-12-24.json.gz`: one gzipped JSON file per day, with the same
fields as the older files in `data/`. Times are UTC. Test data is never recorded.

- **Light:** one small request per symbol and candle size each hour, sharing the app's request limit.
- **What's saved:** `1m` and `1h`. Backtests build 5m and 15m from 1m, and 4h and 1d from 1h.
- **Gaps:** the next start fills in what the exchange still serves: at least 10 hours of 1m and 25 days
  of 1h. 1m candles missed beyond that are lost; backtests split at a gap.
- **Storage limits:** 1m files are deleted after `retentionDays`. If the folder passes `maxMB`, the
  oldest files go first, 1m before 1h. Only the recorder's own files are ever deleted. A warning
  shows on screen from 80% of the limit.

## Your records

Saved in `journal/`, one set per source, so test ideas never mix with real ones:

- `<source>.csv`: one row per idea, for Excel or Sheets
- `<source>.jsonl`: the permanent event log the app reads back on start

Open ideas are picked up again after a restart, and exits that happened while the
app was closed are filled in from candle history when it still covers that time.

## Settings (`monitor` in `config.json`)

| Setting | Meaning |
|---|---|
| `source` | `weex`, `okx`, `kalshi`, `kraken` or `test` |
| `trendEnabled` | Turn the fast trend strategy on or off |
| `symbols` | Pairs to watch |
| `timeframe` | Trend strategy candles: see Timeframes |
| `pollSeconds` | How often to refresh each trend symbol; all requests share a limit of about one per second |
| `minRiskReward`, `maxRiskReward` | Limits on the take-profit distance |
| `cooldownBarsAfterStop` | Candles to wait for a new idea after a stop |
| `alertBell` | Ring the terminal bell on orders, fills and exits |
| `limitOrders.*` | Limit offset, how long orders last, and how far price must trade through to fill |
| `swing.enabled` | Turn the swing strategy on or off |
| `swing.timeframes` | Swing strategy candles: see Timeframes |
| `swing.pollSeconds` | How often each swing chart refreshes |
| `swing.*` | Other swing settings: see "How the levels are set" |
| `trailingSwing.enabled` | Turn the trailing-stop strategy on or off |
| `trailingSwing.timeframes` | Its candles: see Timeframes |
| `trailingSwing.pollSeconds` | How often each of its charts refreshes |
| `trailingSwing.entryHoursUTC` | By candle size, the UTC hours new trades may open in, e.g. `{"1h": [14, 21]}` |
| `trailingSwing.trendlineTimeframes` | Candle sizes that also trade a break of the falling trendline (empty = off) |
| `trailingSwing.lookbackBars` | A breakout clears the high of this many candles |
| `trailingSwing.limitOffsetATR` | The limit sits this far below the breakout close |
| `trailingSwing.validBars` | Candles its limit order stays open |
| `trailingSwing.trailATR` | The stop sits this many ATR away |
| `trailingSwing.trailLatest` | Measure the stop from the latest close (true) or the best close (false) |
| `trailingSwing.exitLowBars` | The stop follows the lowest low (short: highest high) of this many candles; replaces `trailATR` after entry (0 = off) |
| `trailingSwing.marketEntry` | Enter at the breakout close (true) or wait for a dip with a limit (false) |
| `trailingSwing.shorts` | Also trade breakdowns |
| `trailingSwing.regimeDays` | Trade only on this side of the average of this many daily closes (0 = off) |
| `trailingSwing.minEfficiency` | Skip choppy markets, 0 to 1 (0 = off; it didn't help in testing) |
| `account.*` | See "Position size and risk" |
| `savings.*` | See "Moving profit into savings" |
| `recorder.enabled` | Turn recording on or off |
| `recorder.dir` | Folder for recorded data; keep it for the recorder only |
| `recorder.timeframes` | Candle sizes to save, shortest first |
| `recorder.everyMinutes` | How often to save |
| `recorder.maxMB` | Size limit for the folder |
| `recorder.retentionDays` | Days to keep candles under 1h (0 = until `maxMB`) |
| `fees.*` | Percent per side, for each source |
| `testBarSeconds` | Test source: real seconds per candle |
| `testEntryEverySeconds` | Test source: post a test idea if none for this long (0 = off) |
