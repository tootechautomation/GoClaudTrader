# GoTrendTrader: Trade Monitor

**Version 2027.01.02.1** (also in `version.txt`). The running app shows it at the top of the screen, and `go run . version`
prints it. If they differ from the repo, pull and restart the app.

Watches the market, applies its strategies, and **reports** trade ideas as limit orders
with a stop loss that trails the price, then follows each one to its exit.
It cannot place orders: there is no broker connection, account or API key.

## Pullback orders (paper)

The bot places these itself. Each waits on the chart **before** price gets there, is moved to the new average at every 4h
close (no message for a move), and is cancelled if the trend flips. Once filled it manages its own stop. It runs on
`monitor.symbols` and `monitor.perpSymbols` (SOXL, HYPE and UNI, from WEEX's round-the-clock contracts). Nothing is sent to an exchange.

**Hourly moves are off** (`pullback.repriceMinutes`, 0). Set to 60, a waiting order is also reworked each hour from the
price then. A simpler simulation had favoured that; the whole-bot test below did not, so it was switched off (2026.12.28.10).

**Wider stops** (2026.12.28.7): the first stop is now 2 four-hour ranges past the limit and trails 6, where it was 1 and 3.
A "range" is the coin's average 4h swing (ATR), so 2 is about 3% on Bitcoin, not 2%. With the bot's sizing on $10,000
(a simpler simulation, six coins here): 2021-23 about $16,800 against $10,900, 2024-26 $25,200 against $13,900, on a
third as many trades and a smaller worst losing run; ten other coins did better too. Expect fewer trades, held longer.
The judge's warnings were chosen on the old stops. The table below is for the old stops.

**What testing showed** (this engine, without the hourly moves, six coins, Binance 4h prices 2021 to 26 December 2026, WEEX fees from `config.json`,
0.01% funding per 8h on longs, $10,000, positions capped at a sixth of it):

| | Trades a day | Wins | Profit a day | Largest fall |
|---|---|---|---|---|
| Buys | 0.9 | 24% | about $7 | $2,800 |
| Sales (shorts) | 0.9 | 24% | about $0 | $6,600 |
| Both | 1.8 | 24% | about $7 | $5,900 |

Most trades lose a little and a few run a long way. 2023 lost money. Shorts made money in 2022 and 2026 and lost in 2021,
2023 and 2024; set `pullback.shorts` to false to drop them. The rule was the best of about 1,900 tried, so expect less than
this. SOXL has too little contract history to test.

## Fast book (`fast`, paper, apart from the account)

Quicker trades on 15m candles after a big move (3 average hourly ranges from the day's high or low), long and short,
on every symbol including SOXL. $1,000 each, its own journal (`journal/fast.json`) and score (`go run . fast`). It takes no
account slots and doesn't touch the drawdown limit. Needs `watch`.

**Off since 2026.12.29.1** (`fast` false). Its record stays in `journal/fast.json`, and trades that were open are no longer
followed. Set `fast` to true to turn it back on.

| Rule | Entry | Stop |
|---|---|---|
| reversal | first 15m close back over its 20 average after a big move the other way (the turn off a base) | past the extreme |
| momentum | a new day's high or low on twice the usual volume | 1.5 hourly ranges |
| dip | a limit at the 1h 5 average after a big move, joining it | 1 hourly range |

Half comes off at 1R, the stop moves to the entry and the rest trails 3 15m ranges; two days at most. Entries and exits
are sent to Telegram, marked FAST.

**Testing says these lose.** On 16 coins, 2021-2026, after fees, the three averaged about -0.1R a trade (reversal -0.08 to
-0.14, momentum -0.07 to -0.10, dip -0.09 to -0.12), at 5 to 10 trades a day each across six coins. Before fees they were
about break-even. Many variations and filters were tried and none held up. SOXL has too little history to test. Treat
this as a live record to watch, not a source of profit.

War headlines (missile, airstrike, invasion) now count as bad news for every symbol, and the BBC world feed is read for them.

## Strength book (`strength`, paper, apart from the account)

Buys the 4 coins that rose most over the last 14 days and sells short the 4 that rose least, out of 16. $10,000 across
both sides (about $5,000 long and $5,000 short), no stops. The book is cut into seven slices and one is chosen afresh each
day at midnight UTC, so each is held a week. It sends one Telegram message a day, when its holdings change, shows them on
the dashboard, and `go run . strength` prints them. Set `strength.enabled` to false to turn it off.

**What testing showed** (16 coins, fees and funding included, no leverage, average of all seven rebalance days): about
+16% a year in 2021-23 and +12% in 2024-26, with falls of 26% and 37%. Rebalancing on a single weekday gave anything from
-3% to +38% a year depending on the day, which is why it is sliced. The 16 coins are ones that still trade today, which
flatters the result. The paper book does not count funding.

## The whole-bot test (`go run . bench`)

One fixed test of the pullback bot, run before and after a change. It replays the engine and judge the monitor runs,
15 minutes at a time, on 16 coins from 2021 to 26 December 2026, with the account's sizing and limit on open trades, and
compares the result with `bench/baseline.json`. A change to the main strategy passes only if it makes no less in either
set of coins in either period, with no worst fall more than a tenth bigger. `-save` keeps a new result to beat;
`-no-judge`, `-stop`, `-trail` and `-reprice` try a setting without editing `config.json`. The first run downloads about
500 MB of public Binance history into `data/bench`.

It leaves out headlines, SOXL (too little history) and the drawdown cut-off, and uses Binance prices where the bot reads
WEEX and OKX. It reuses the same history every time, so a long run of small "improvements" on it can be luck.

**First findings (2026.12.28.10), profit on $10,000 per set of coins:**

| Setup | Bot coins 2021-23 / 2024-26 | Other coins 2021-23 / 2024-26 |
|---|---|---|
| Before (stop 2, trail 6, hourly moves, judge sizing) | $9,700 / $26,000 | $5,000 / $4,300 |
| **Now**: without hourly moves and judge sizing | $15,300 / $26,500 | $6,400 / $13,300 |
| Old stops (1 and 3), as shipped otherwise | $4,100 / $11,400 | -$3,900 / -$100 |

So the wider stops hold up, while the hourly moves (which a simpler simulation had favoured) and the judge's sizing do
not add profit here.

## The judge (`judge`)

Every pullback order is weighed before it is placed. The verdict is on the screen, in the alert and saved with the trade in
the journal. **It no longer changes the size** (`judgeSizes` false, 2026.12.28.10): with the wider stops, the whole-bot test
made more without the judge's sizing. The warnings are recorded to learn from. Set `judgeSizes` to true to size by them.

**Warnings.** With `judgeSizes` on, these change the size. Each is a warning when it is in the worst fifth seen on 2021-23 trades: the coin's 30-day move
and distance from its 50-day average; Bitcoin's week and distance from its average; how wide and how unusual the swings
are; volume against usual; buying or selling pressure over 4h and 24h; how far the crowd leans; funding; fear & greed.
No warnings, with all 12 known: **1.5x** the usual size (never past the leverage limit). Four or more: **0.5x**.

**One untested rule**, also only with `judgeSizes` on: an adverse headline (hack, ban, lawsuit and the like) from the last 6 hours halves a buy.

**Recorded only,** to learn from later: moves over 4h, 24h and 7d, wicks, open interest, headlines.

**What testing showed with the old stops** (2024 to December 2026, not used to choose the limits, $10,000, six coins):

| | Profit | Largest fall |
|---|---|---|
| Every order at the usual size | about $10,700 | $2,750 |
| Sized by the judge | about $14,800 | $2,180 |

Several ways of judging were compared on those years and this was the best, so expect less. Trend lines, swing structure,
engulfing candles, wicks and room to the last swing did not separate good orders from bad. Models fitted to all the
readings did no better than taking every order. BNB lacks two live readings, so it is never sized up. SOXL is recorded
but not resized. Live readings come from OKX, testing used Binance. Headlines come from Cointelegraph and Yahoo Finance.

## Real-time watch (`watch`)

About every 20 seconds the bot reads 1-minute WEEX prices for each symbol and warns of a sharp move, a long wick, a bounce that
fails at an hourly average, or heavy volume. A warning is sent when it points against an open position, and always for
SOXL; all of them are recorded with the price 1 and 4 hours later. Headlines are recorded the same way.

    go run . watch             # how often price went the way each warning pointed

**It never changes an order or a stop.** Leaving early on signals like these was tested on the pullback trades (15m
candles, 2021 to 2026) and none beat the trailing stop consistently; most did much worse. The live warnings read a rolling
15 minutes, close to but not the same as what was tested, and are not proven to predict anything.

## Market read (information only)

At each hourly and 4h close the bot reads the last 240 candles of every symbol and names what it sees: a base building or
breaking, a sweep past a prior high or low and back (a liquidation flush when open interest also fell 1.5% or more in 4
hours), a volume climax turning, a fake-out, or a stretched move turning. Each is shown on screen, sent to Telegram with
the price that would prove it wrong, recorded with the price 1 and 4 hours later (`go run . watch`), and the latest are
written to `journal/read.json` for other programs. Expect roughly 15 messages a day across the seven symbols.

**It places no orders.** Traded on 2021 to 2026 history (16 coins, stop where the read is wrong, target twice that,
0.075% fees a side), nearly every read lost a little or broke even. The one that was slightly ahead in every period was
an hourly climax turning up while price was above its 10-day average; it is not proven. The test used Binance prices and
open interest; the live bot uses WEEX prices and OKX open interest.

## Paper score (not proven, paper only)

A couple of seconds after each 5-minute candle closes, the app looks for setups on BTC, ETH, SOL, DOGE, BNB and ZEC: sharp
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

## Line shorts and longer-term lines (paper only)

On BTC, ETH, SOL, DOGE, BNB and ZEC the app draws trendlines through the last two swing lows, or highs, of the 8-hour,
daily and weekly candles (wicks, on a log scale, from OKX's public data). They show on the dashboard chart on every
timeframe: **8h sup**, **D** and **W** lines, labelled at the right when they are on screen. A line keeps its name after
price goes through it, so a "res" line under the price is old resistance.

When an 8h candle closes more than 0.1 ATR below the 8h support line, it records a paper short and sends an alert with
the daily and weekly levels. Stop 1.5 ATR above, target 3 times that, out after 10 days, one per coin at a time.

    go run . paper             # these and the scored setups, with results
    go run . paper took L3     # record that you took line short #L3

**What testing showed** (hourly Binance prices, 0.2% a round trip, no funding), average per trade in multiples of the
amount risked:

| | 2018-20 | 2021-23 | 2024-25 | 2026 |
|---|---|---|---|---|
| 8h support breaks, short | +0.18 | +0.17 | +0.25 | +0.11 |
| Shorting any 8h candle, same exits | -0.02 | -0.05 | -0.04 | +0.07 |

About two signals a week. It was picked from about 80 line rules on this history and barely beat random shorts in 2026,
so it is paper only. Using the lines to filter the app's buys did not help consistently. Turn it off with
`paperScore.lineShorts` in `config.json`. The test is `research/score/lines.py`.

## Strategies

| Strategy | Candles | Idea | How it ends |
|---|---|---|---|
| Trail | 4h, and 1h in New York hours (`trailingSwing.timeframes`, `entryHoursUTC`) | A candle closes beyond its 20-candle high, in the direction of the 50-day average; a limit waits 0.1 ATR back from that close | Trailing stop only |
| Pullback | 4h (`pullback`) | A limit waits at the 5-candle average, on the side of the bigger trend (16h close against its 50 average): buy below price, or sell above it | Stop 2 ATR past the limit, then trails 6 ATR |
| Line | 4h (`trailingSwing.trendlineTimeframes`) | A candle closes above a falling trendline, with the same filter and order | Trailing stop only |

Two earlier strategies were removed after testing: a 1-minute trend-channel strategy, which lost on 1m, 5m, 15m and 1h
(six coins, 2021 to December 2026, with perp fees and funding), and a swing retest strategy, which did poorly after 2023.
Ideas they posted stay in the journal and in `history`.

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

The app can message you when a limit order is posted, filled, cancelled or expired, when a stop moves, when a stop is
hit, and on SOXL orders. Put the variables in a `.env` file next to `config.json`, one `NAME=value` per line without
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

**Double size on three coins** (2026.12.28.14). `monitor.tradeSymbols` lists the coins that may get new orders: ETH, SOL,
ZEC, SOXL, and HYPE as a trial (in `perpSymbols`, so pullback orders only; 57 trades and +$278 in testing, too few to
judge). BTC, DOGE and BNB are still watched, and anything already open on them is followed to its stop.
`config.json` risks 1.5% a trade (2% when Bitcoin is calming down, 0.75% when it is getting wilder) and borrows up to
2x. In the whole-bot test, ETH, SOL and ZEC this way made +$20,767 in 2021-23 and +$39,090 in 2024-26 on a fixed
$10,000, with worst falls of $3,468 and $2,159, never hitting the 35% cut-off from any of 60 starting months. The coins
were picked knowing how they did, so expect less. That replay covered the pullback orders only, without SOXL or HYPE.

**First call on the slots** (2026.12.29.2). ETH, SOL and SOXL (`firstSymbols`) come first: 2 of the 6 slots are kept for
them (`heldForFirst`), so ZEC, HYPE and UNI can hold 4 at most between them. Anything still open on a coin with new
orders off is followed as before but no longer takes a slot, so there can briefly be more than 6 positions. No order or
position is cancelled to make room. UNI is a trial like HYPE: pullback orders only. In a replay with both added (SOXL has
too little history), keeping 2 slots changed profit very little; cancelling other coins' waiting orders instead did
slightly worse, as did keeping 3. UNI and HYPE themselves lowered the total, by taking room from ZEC: about $17,000 a
year in 2024-26 against $19,500 without them (fixed $10,000; HYPE has 14 months of history and lost).

**Later, at a $30,000 balance:** sizes follow the balance, so put `riskPct`, `calmRiskPct`, `wildRiskPct` back to 0.75,
1.0, 0.375 and `maxLeverage` to 1. On $30,000 those give three times the first dollar sizes with nothing borrowed. Left
at today's settings, trades there would be twice that.

Set `account.equity` to your trading capital. These limits apply to every strategy and are enforced, not just suggested:

| Rule | Default | What it does |
|---|---|---|
| `riskPct` | 0.75 | Each trade is sized to lose this percent at its first stop |
| `maxOpenTrades` | 3 (config.json: 6) | No new trade while this many are open or waiting. Coins tend to fall together |
| `capPerSlot` | off (config.json: on) | No position larger than `maxLeverage` x equity / `maxOpenTrades`, so a full set never borrows |
| `maxDrawdownPct` | 35 | After finished trades take the balance this far below its best, no new trades open until you resume |
| `maxLeverage` | 1 (config.json: 2) | Largest position, as a multiple of capital |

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

Every entry is posted as a limit order **before** it can fill, with its price, stop
and expiry, so you can place the same order.

- **Filling:** later candles must trade *through* the limit by `fillBufferPct`. Touching it
  isn't enough, because other orders may be ahead in the queue. A gap fills at the better open.
- **Not filled:** an order that expires is logged as "Not filled" and isn't counted as a trade.
- **Conservative rules:** the candle of the fill can stop the trade out.
- **Still not the same as real fills:** queue position and partial fills can't be known from
  candles.

## Run it

    go run .                 # live dashboard
    go run . history         # past trade ideas and their results
    go run . backtest-recorded  # backtest the breakout strategies on recorded data, after fees
    go run . review          # compare results so far with testing
    go run . sweep           # profit to move into long-term spot
    go run . test-alert      # check Telegram and email alerts
    go run . plan            # long-term holdings: how much of each coin to hold now
    go run . data            # recorded data and the space it uses
    go run . help            # all options

Keys: `1`-`9` or `[` `]` chart timeframe · `n` next symbol · `z` wide candles · `a` auto chart · `h` history (`↑`/`↓` to scroll) · `?` help · `q` quit

## Dashboard layouts

The terminal opens on a panelled page: a price strip, the chart, and boxes for positions, the watchlist,
risk and trade history. Its chart has 20 and 50 candle moving averages and automatic trend lines.

**To go back to the original terminal**, press `v` (and `v` again to return), or start with:

    go run . -classic

The classic page keeps its EMA 21/50 chart. The other pages (signals, books, history, help) are the same in both.

## Browser dashboard (optional)

A view-only page in the browser, beside the terminal dashboard, off unless asked for. The terminal does
everything without it, and no browser is needed on the machine running the app.

    go run . -web 127.0.0.1:8787        # then open http://127.0.0.1:8787

It has tiles for the account, an interactive chart (zoom, pan, crosshair) with MA 20, MA 50, trend channels,
volume, entries and exits, cards for positions, a watchlist, and tabs for signals, trades (with CSV
download), performance, books and market context. It resizes to the window, from a phone to a large monitor. On a desktop window
(at least 1181 by 600) everything is on one screen, and long lists scroll inside their own panel.

It only listens on this machine and has no password. On a VPS, keep it that way and open a tunnel from
your own computer, then browse to the same address there:

    ssh -L 8787:127.0.0.1:8787 user@your-vps

The moving averages and trend lines are for reading only; no strategy trades on them. Charts are drawn with
[TradingView Lightweight Charts](https://www.tradingview.com/) 4.2.2 (Apache 2.0, license in
`web/static/vendor/`), served by the app itself, so the page loads nothing from the internet.

## Profit-taking tracker (record only)

With `"shadow": true` in `config.json`, the app records what selling half of a winning trade would have
done, beside the trade it actually holds. No order, stop or balance changes.

| Rule | Sells half | Buys it back |
|---|---|---|
| `channel` | when price reaches the far edge of the medium 4h channel | at the other edge |
| `reject` | when a candle reaches that edge and closes back inside | at the middle of the channel |
| `6r` | once, at six times the risk | never |

Channel sales need the trade at least 1R ahead. Shorts are mirrored: they buy back half at the lower
edge. It reads finished 4h candles, so sales are what resting at those prices would have got, not
confirmed fills. Trades filled before tracking began are worked out from history and totalled apart.

    go run . shadow     # trade by trade; the totals are also on the books page

The record is `journal/shadow.json`. In the 2021-26 replay each of these rules earned less than holding,
with smaller drops; this is to see whether live results say otherwise.

## News watch (record only)

With `"newsWatch": true` in `config.json` (it needs `judge`, which reads the headlines), the app records
what acting on war news would have done. No order, stop or balance changes.

1. A headline reporting fighting between major powers starting, spreading or about to starts a watch.
   It lasts 48 hours from the latest such headline.
2. It is **confirmed** if a 1h Bitcoin candle then closes below the low of the 12 hours before it.
3. For each long open at that moment it compares holding with halving it, closing it, and closing it
   and shorting (first stop 2 four-hour ranges, trailing 6).
4. For longs filled during a watch it also records what half size or skipping them would have done.

    go run . newswatch     # watch by watch; the totals are also on the signals page

You get a message when a watch starts and when it is confirmed. The record is `journal/newswatch.json`.
Headlines are picked by keywords, from the same feeds as the judge (Cointelegraph, BBC World, Yahoo), so
expect false alarms, misses and reports that arrive after price has moved. Russia and Ukraine are left
out, or the watch would never end. The 48 and 12 hours are first guesses. In 2021-26 testing, cutting
longs or shorting on a sharp price drop alone mostly lost money; whether news adds anything is what this
is here to find out.

## Timeframes

`5s 1m 5m 15m 1h 4h 8h 12h 1d`

**On the chart**, keys `1` to `9` switch instantly. This is for viewing only: the strategies
keep running on their own timeframes, so it can't affect an open order.

**Pages** (2026.12.28.11). The dashboard is drawn as bordered sections, split over pages:

| Key | Page |
|---|---|
| `m` | main: account, watchlist, orders, positions, chart |
| `s` | signals: news and judge, warnings, market read |
| `b` | books: fast, strength, SOXL, plan, paper scores |
| `h` | history |

Under the paper account, **OPEN P&L** (2026.12.28.13) shows what closing every filled position at the last price would
make, and the capital that would leave: first before costs, then after entry and exit fees and slippage. Funding is not
counted, and waiting limit orders are left out.

The main page keeps a one-line summary of the other two. Scroll a long page with `j`/`k` or the arrows. Scheduled
news releases and feed problems stay on the main page.

**On a phone.** In a window under 100 characters wide, each order and position takes one line (without the judge's
notes), and the watchlist drops its ATR, sparkline and market columns. Also, each candle is drawn three characters wide, so fewer fit but
their bodies show. Press `z` to switch either way. Turning the phone sideways and using a smaller font helps too; the
dashboard needs at least 44 characters.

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

**For the strategies**, set `trailingSwing.timeframes` and `trendlineTimeframes` in `config.json`.

| Timeframe | Kraken | WEEX, OKX, Kalshi | Test data |
|---|---|---|---|
| 1m 5m 15m 1h 4h 1d | The exchange's candles | The exchange's candles; Kalshi's are combined from 1m and 1h | Sped up |
| 8h 12h | Combined from 4h candles | Combined from 4h candles | Sped up |
| 5s | Built from public trades; a 5s period with no trades has no candle | Not available | True speed |

Kraken returns up to 720 candles, so 8h and 12h charts start with about 360 and 240.
Test data is sped up so long timeframes still move: only 5s runs at its true speed. Scheduled
test orders are posted, because real breakouts are rare.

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

All results are hypothetical.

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
| `symbols` | Pairs to watch |
| `alertBell` | Ring the terminal bell on orders, fills and exits |
| `limitOrders.fillBufferPct` | How far price must trade through a limit to count as filled |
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
