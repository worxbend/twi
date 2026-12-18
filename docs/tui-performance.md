# TUI workload performance

Measured on 2026-10-12 with Go 1.27.2, Linux amd64, an AMD Ryzen 7 5700X, two Go workers and a 120x40 viewport. These are reproducible local stress measurements, not Twitch throughput promises or a cross-hardware SLA.

The collector builds one test binary for every benchmark and profile in a cohort. It records a source digest, runtime settings, raw samples, medians, budgets and whether source changed during collection. No credentials, saved config, network services or terminal captures enter the fixtures.

## Workloads

| Case | Channels | Backlog per channel | Arrivals | Animation |
| --- | ---: | ---: | --- | --- |
| quiet-one | 1 | 0 | none | off |
| quiet-many | 100 | 0 | none | fast |
| busy-one | 1 | 2,000 | ten per model frame | off |
| busy-many | 10 | 2,000 | ten per model frame; runtime offers 100/s across ten channels | off |
| busy-animated | 10 | 2,000 | same busy arrivals | fast |

Messages use 64 author identities, changing IDs, representative text and Unicode (`視聴者 😀`). Each model benchmark iteration performs all updates plus one view. Animated iterations advance the 100ms chrome clock and five 20ms reveal steps. Model iterations use a deterministic clock; the native runtime uses the production wall clock and actual Bubble Tea commands. The scrollback cap includes its existing bounded trimming margin.

The runtime suite runs the real Bubble Tea event loop and renderer for three seconds per scenario. A separate producer offers one normalized event every 10ms into a bounded 128-event queue. The normal writer discards output bytes. A fifth case delays each terminal write by 25ms. This makes backlog and loss visible without quietly slowing the offered rate to match the UI. CPU uses process user+system time; 100% means one fully occupied CPU core.

## Model and retained-memory baseline

Values are medians of three samples. MB means 1,000,000 bytes. Retained memory is heap still reachable after GC, measured with the model and warmed active-channel row cache alive. It includes shared model/cache overhead; bytes per channel are an average, not the marginal cost of another channel. Empty channels and inactive backlog are substantially cheaper than an active rendered backlog.

This table was refreshed on 2026-12-18 after iteration 4, with Go 1.27.4 on the same host and `scripts/profile-tui.py`. The October medians ranged from 1.80 to 17.63 ms and from 22,353 to 69,618 allocations per op; busy-one was 14.80 ms, 13.37 MB and 50,201 allocations. The native tables below are still the October run.

| Case | Update+view ms | Allocated MB/op | Allocations/op | GC-live total MB | GC-live MB/channel |
| --- | ---: | ---: | ---: | ---: | ---: |
| quiet-one | 0.25 | 0.12 | 921 | 0.0090 | 0.0090 |
| quiet-many | 0.40 | 0.25 | 2,287 | 0.2183 | 0.0022 |
| busy-one | 0.68 | 0.40 | 2,981 | 5.0288 | 5.0288 |
| busy-many | 0.49 | 0.37 | 1,971 | 16.4210 | 1.6421 |
| busy-animated | 0.59 | 0.46 | 3,080 | 16.4210 | 1.6421 |

## Native event-loop and renderer baseline

View calls and terminal writes differ because Bubble Tea coalesces screen updates. The quiet/off case has no continuous frame command; its single measured view comes from shutdown. Shutdown views and terminal restoration writes are included in the reported rates. Arrival latency measures arrival to model processing, including queue wait; it does not measure physical terminal-emulator display latency.

| Case | CPU/core % | Views/s | Terminal writes/s | View p95 ms | Allocated MB/s |
| --- | ---: | ---: | ---: | ---: | ---: |
| quiet-one | 0.4 | 0.3 | 0.7 | 2.38 | 0.3 |
| quiet-many | 5.9 | 10.3 | 8.0 | 4.63 | 14.4 |
| busy-many | 70.1 | 100.0 | 60.5 | 6.00 | 353.6 |
| busy-animated | 101.9 | 150.1 | 58.6 | 5.80 | 514.2 |
| busy-many-slow-terminal | 38.9 | 54.6 | 29.9 | 6.20 | 194.2 |

| Busy case | Offered | Processed | Overflow drops | Pending at shutdown | Queue peak/128 | Arrival p95 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| busy-many | 300 | 300 | 0 | 0 | 0 | 3.1 |
| busy-animated | 299 | 299 | 0 | 0 | 10 | 78.0 |
| busy-many-slow-terminal | 299 | 169 | 4 | 126 | 128 | 1271.0 |

The delayed terminal reaches the queue bound and drops events. Pending events at intentional shutdown are reported separately from overflow. This fixture has no recorder: it evaluates UI pressure, while recorder durability/slow-output evidence lives in `docs/history-performance.md`. Production capture precedes the UI queue; these numbers do not assert durable-history loss.

## Profiles and regression budgets

The CPU profile attributes about 28% cumulative CPU to `visibleChatRowBlocks`, 33% to Lip Gloss style rendering and 19% to ANSI width calculation. The allocation profile attributes about 55% cumulative allocation to `visibleChatRowBlocks`, with string builders adding about 25%. This is evidence for future work on rebuilding whole-history row blocks and repeated width/style work. No speculative rendering cache or layout refactor was added for this measurement.

The model bounds below are about twice the bytes and allocations and five times the time of the 2026-12-18 medians above; time gets more room because it moves with hardware and load. The retained-memory and native bounds round up the October baselines with roughly twofold headroom, with practical floors for small idle measurements. Slow-terminal overflow varied from about 2% to 12% across stable samples because screen writes coalesce differently; its 25% ceiling rounds up twice the worst measured value and accompanies the minimum processed fraction. Normal-writer overflow remains limited to 1%. The native timing/CPU/throughput gates require comparable idle hardware; CI on slower or heavily shared machines should collect evidence without `--check`, then compare allocation/memory medians and repeat marginal timing failures. They are regression tripwires, not new product guarantees.

| Model case | Max ms/op | Max MB/op | Max allocations/op | Max retained MB/channel |
| --- | ---: | ---: | ---: | ---: |
| quiet-one | 1.3 | 0.25 | 1,900 | 0.096 |
| quiet-many | 2.1 | 0.52 | 4,600 | 0.003 |
| busy-one | 3.4 | 0.80 | 6,000 | 12.000 |
| busy-many | 2.5 | 0.74 | 4,000 | 4.000 |
| busy-animated | 3.0 | 0.93 | 6,200 | 4.000 |

| Native case | Max CPU/core % | Max view p95 ms | Max allocated MB/s | Min processed fraction | Max overflow fraction | Max arrival p95 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| quiet-one | 5 | 10 | 3 | — | — | — |
| quiet-many | 20 | 15 | 35 | — | — | — |
| busy-many | 150 | 25 | 850 | 0.8 | 0.01 | 200 |
| busy-animated | 180 | 25 | 1200 | 0.8 | 0.01 | 200 |
| busy-many-slow-terminal | 100 | 25 | 600 | 0.35 | 0.25 | 3000 |

The collector also requires the fixture queue to remain at capacity 128 and its measured peak never to exceed that bound. The quiet/off unit test verifies that continuous redraw is disabled. Per-channel echo tracking now follows retained scrollback: synthetic IRC IDs are never treated as expected server echoes, acknowledged IDs are pruned on trimming/clear, and either ordering of EventSub observation and HTTP acknowledgement retains one richer observed row. A 1,000-send regression covers the bound.

## Reproduce and inspect

On a Unix host with Go, Python 3 and `rg`:

```sh
python3 scripts/profile-tui.py --output /tmp/twi-tui-performance --check
go tool pprof /tmp/twi-tui-performance/app.test /tmp/twi-tui-performance/runtime.cpu.pprof
go tool pprof -alloc_space /tmp/twi-tui-performance/app.test /tmp/twi-tui-performance/runtime.allocs.pprof
```

The script pins `GOMAXPROCS=2`, `GOGC=100`, `GOMEMLIMIT=off` and clears inherited runtime debug instrumentation. `benchmarks.txt` contains three one-second samples per model case; `memory.txt` contains three GC-live samples. `runtime.json` contains per-scenario counters and latency, `cpu-top.txt`/`alloc-top.txt` identify hotspots, and `cpu-workloads.txt` records workload labels. `summary.json` combines the results and explicit budgets. CPU sampling and allocation sampling have overhead, so native-profile results should be compared against other profile runs with the same settings. The runtime `post_run_live_heap_delta_bytes` is a post-shutdown GC-live delta against the warmed program, so it may be negative when startup buffers are reclaimed; absolute model retention is reported by the separate memory benchmark.

The final cohort, recorded after module tidy, was written to a local output directory that is not kept; its source SHA-256 is `803a91335b31614b24891bfc15f5cd7cf3a7baae5a4c40ec2391481f6e1d7c10`. All measured budgets passed and source was unchanged during this final cohort.

### Package micro-benchmarks

`internal/render`, `internal/theme` and `internal/animation` carry package-level benchmarks for before/after numbers on hotspot fixes: `BenchmarkRows{ASCII,CJK,Emoji,Grouped}`, `BenchmarkFor`, `BenchmarkIdentityColor`, `BenchmarkSequenceFrame` (500 characters, mid-reveal) and `BenchmarkQueueFrames32`. Each uses a fixed clock and reports allocations:

```sh
go test -run '^$' -bench . -benchmem -count 10 ./internal/render ./internal/theme ./internal/animation | tee /tmp/twi-micro.txt
```

Compare two runs with `benchstat` on the same machine and toolchain. The render golden (`internal/render/testdata/rows.golden`) and the cross-preset contrast matrix (`TestTokenPairsReadable`) are the matching correctness pins.

T-163 (render cache-miss path, 2026-11-29, Ryzen 7 5700X, Go 1.27, `GOMAXPROCS=2`). The tokenizer walks the grapheme clusters once and classifies each emoji once. The wrapper segments each fragment once and appends whole runs sliced from the source text instead of one cluster at a time. `emoji.AssetID` builds its ID in one allocation. The host was shared (load average 10 to 40), so the before and after test binaries ran interleaved, ten one-second samples each. Allocations do not depend on load:

| Benchmark | Before µs/op | After µs/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| RowsASCII | 35.3 | 13.9 | 23,954 | 7,536 | 319 | 35 |
| RowsCJK | 35.1 | 19.0 | 23,450 | 11,649 | 147 | 35 |
| RowsEmoji | 34.1 | 20.3 | 64,984 | 56,583 | 379 | 71 |
| RowsMention | 29.8 | 18.9 | 36,564 | 28,995 | 257 | 49 |
| RowsGrouped | 35.8 | 15.1 | 26,307 | 8,240 | 331 | 42 |

Geomean: -49% time, -49% bytes, -84% allocations. `BenchmarkAssetID` (nine clusters, emoji and text mixed) went from 19 to 6 allocations per op.

### Warm model benchmarks

`BenchmarkView`, `BenchmarkViewSize`, `BenchmarkMaxScrollOffset` and `BenchmarkTUIWorkload` run one `View()` and one `maxScrollOffset()` before `b.Loop`. `b.Loop` times its first iteration, so without the warm-up a short run reported the cold row-cache fill (527 ms for the 5,000-message View) instead of a steady frame.

```sh
GOMAXPROCS=2 go test -run '^$' -bench 'BenchmarkTUIWorkload|BenchmarkView|BenchmarkMaxScrollOffset' -benchmem -benchtime=1s -count=5 ./internal/app | tee /tmp/twi-tui-bench.txt
```

T-010 baseline (2026-11-28, same Ryzen 7 5700X and Go 1.27.2, `GOMAXPROCS=2`, medians of five one-second samples). The host was shared with other heavy jobs (load average about 100 on 16 threads), so treat times as an upper bound and compare allocations first. The iteration 4 columns are the same command on 2026-12-18 after iteration 4 (Go 1.27.4, load average under 7):

| Benchmark | T-010 ms/op | Iteration 4 ms/op | T-010 MB/op | Iteration 4 MB/op | T-010 allocs/op | Iteration 4 allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| TUIWorkload/quiet-one | 7.58 | 0.254 | 0.79 | 0.121 | 22,352 | 921 |
| TUIWorkload/quiet-many | 13.69 | 0.408 | 1.39 | 0.254 | 41,094 | 2,287 |
| TUIWorkload/busy-one | 69.01 | 0.680 | 14.78 | 0.397 | 69,984 | 2,981 |
| TUIWorkload/busy-many | 68.42 | 0.495 | 13.03 | 0.366 | 55,086 | 1,971 |
| TUIWorkload/busy-animated | 50.55 | 0.595 | 17.73 | 0.462 | 59,242 | 3,079 |
| View/messages=5000 (warm) | 22.80 | 0.323 | 3.59 | 0.150 | 39,165 | 968 |
| MaxScrollOffset/messages=5000 (warm) | 7.56 | 0.0006 | 2.29 | 0 | 2 | 0 |

Times spread up to 100% between samples on the T-010 host; allocated bytes stayed within 1% for every case except busy-one (11%). The busy cases ran only a few iterations per second, which is why their T-010 allocation counts sit above the October medians.

### Scrolled ingest

`BenchmarkIngestScrolled` ingests 100 messages into a 1,000-message channel scrolled 10 rows back from the live tail, then draws one frame. After each op it restores the backlog and the scroll offset off the clock. That restore invalidates the chat viewport. Until 2026-12-18 the next timed op rebuilt the viewport, so earlier figures include a full `chatViewport.rebuild`. That rebuild was about a fifth of the time and over half of the allocations. The benchmark now rebuilds the viewport before it restarts the timer, and a CPU profile puts every `chatViewport.rebuild` sample under that untimed warm-up.

Corrected baseline (2026-12-18, Ryzen 7 5700X, Go 1.27.4, production code at `acdefa6c`). The old and corrected benchmark binaries ran interleaved; the table gives medians of five one-second samples. A virtual machine was busy on the host, so compare allocations first:

| GOMAXPROCS | Old benchmark ms/op | Corrected ms/op | Old B/op | Corrected B/op | Old allocs/op | Corrected allocs/op |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2 | 3.00 | 2.41 | 2,659,545 | 2,453,270 | 9,165 | 4,152 |
| 16 | 2.99 | 2.36 | 2,660,582 | 2,453,856 | 9,166 | 4,153 |

Use the corrected row as the before figure for scrolled-ingest work.

### Click hit-test

`BenchmarkMessageAtVisibleChatRow` resolves a click on the middle content row of a warm 120x40 pane. A click used to build a block for every retained message and then window the total. It now indexes the same viewport window the renderer draws, so its cost no longer grows with the backlog. Measured on 2026-12-18 (Ryzen 7 5700X, Go 1.27.4, default `GOMAXPROCS=16`, old and new binaries interleaved, medians of six one-second samples):

| Backlog | Before µs/op | After µs/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 100 | 36.7 | 4.48 | 5,392 | 1,146 | 100 | 13 |
| 2,000 | 746 | 4.44 | 108,980 | 1,146 | 2,000 | 13 |

### Frame assembly

`viewContent` used to put the frame together with Lip Gloss. `JoinHorizontal` set the channel sidebar and the activity column beside the chat, and `JoinVertical` stacked the rows. Each join measures every line with `ansi.StringWidth` and pads it, and `paintSizedCanvas` then measured every line again. In a CPU profile of the steady 5,000-message View, the two joins took 56% of View CPU and `ansi.StringWidth` 77%. The layout already sizes every region to the frame's width. `dashboardRows` therefore zips the columns with `widget.JoinColumns` and joins the rows with `strings.Join`. `paintSizedCanvas` keeps its one measuring pass, so a frame of the wrong size still goes to the clipping fallback. Two tests pin this. `TestJoinColumnsMatchesJoinHorizontalForExactBlocks` holds `JoinColumns` to `lipgloss.JoinHorizontal` byte for byte on exact-width blocks. `TestDashboardSweepDrawsExactWidthLines` draws the dashboard with both columns shown from 1x1 to 218x70 and requires the rows to be exactly the window's size before the paint, so no frame in that sweep needs the fallback.

Measured on 2026-12-18 (Ryzen 7 5700X, Go 1.27.4, default `GOMAXPROCS=16`) with `go test -run '^$' -bench 'BenchmarkView|BenchmarkTUIWorkload' -benchmem -count=10 ./internal/app`. The old and new binaries ran interleaved, and the tables give medians of ten one-second samples. Other work on the host (load average 2 to 8) spread the samples by up to 16%. benchstat put every time change at p <= 0.002:

| Benchmark | Before ms/op | After ms/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| View/messages=100 | 0.862 | 0.399 | 308,724 | 158,608 | 1,177 | 1,149 |
| View/messages=1000 | 0.912 | 0.423 | 308,840 | 158,677 | 1,178 | 1,149 |
| View/messages=5000 | 0.794 | 0.374 | 279,850 | 155,700 | 1,176 | 1,149 |
| TUIWorkload/quiet-one | 0.707 | 0.318 | 243,408 | 130,204 | 1,131 | 1,104 |
| TUIWorkload/quiet-many | 1.310 | 0.656 | 506,778 | 297,359 | 3,178 | 3,137 |
| TUIWorkload/busy-one | 1.312 | 0.900 | 673,696 | 533,412 | 3,561 | 3,583 |
| TUIWorkload/busy-many | 1.311 | 0.679 | 739,076 | 500,508 | 2,570 | 2,538 |
| TUIWorkload/busy-animated | 1.505 | 0.870 | 861,309 | 623,780 | 3,941 | 3,902 |
| TUIWorkload/busy-many-batched | 1.292 | 0.653 | 666,913 | 428,848 | 2,535 | 2,501 |

The busy-one allocation count depends on how many iterations a sample runs, because scrollback trimming is spread over them. At a fixed 1,000 iterations, busy-one went from 3,566 to 3,538 allocations and from 674,500 to 525,900 B/op. Against the 20 ms reveal tick, a busy-animated frame now has about 23x headroom (13x before) and a steady View about 53x (25x before).

View time by terminal size, from `BenchmarkViewSize` in the same run. The model has 1,000 messages in one channel, so the sidebar stays hidden and the activity column shows from 100 columns:

| Size | Before ms/op | After ms/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 80x24 | 0.348 | 0.240 | 106,412 | 72,046 | 921 | 907 |
| 120x40 | 0.903 | 0.427 | 308,822 | 158,670 | 1,178 | 1,149 |
| 200x60 | 1.762 | 0.748 | 491,401 | 269,189 | 1,216 | 1,185 |
| 320x90 | 3.532 | 1.386 | 886,230 | 460,986 | 1,237 | 1,203 |

A CPU profile of `BenchmarkView/messages=5000` after the change has no `lipgloss.JoinVertical` or `lipgloss.JoinHorizontal` samples. `ansi.StringWidth` is down to 54% of View CPU. Most of that is the one pass in `paintSizedCanvas` (32% of View CPU) and the line check of the framed pane bodies (15%).

### Minute boundary and the View clock

The row cache keys each message on the clock-dependent text its rows draw. That key used to hold the author's follow and "seen" ages for every row, but only a grouped header at least 46 cells wide draws them. Every author who speaks is in the roster, so a live channel's "seen Nm" changed every minute. Each visible inline row then missed the cache at the minute boundary, and each hit built the key's strings (5 to 8 allocations). Rows that draw no author meta now key on their timestamp alone. The key is `render.TimeKey`, a comparable struct of the unformatted labels `timestampText` and `authorMetaText` print, so a hit allocates nothing. `TestTimeKeyMatchesDrawnText` holds key equality to drawn-text equality.

`View` no longer reads the wall clock. Chat ages use the last frame tick, then an injected clock, then the time the shell was built or last ran `Update`. With motion off no frame tick lands, so ages move on with each `Update`. Bubble Tea calls `View` only at start and after an `Update`, so the drawn ages match what the wall clock gave. `TestViewIsPureWithoutFrameTicks` pins it.

`BenchmarkMinuteBoundaryFrame` now puts every backlog author in the roster. Measured on 2026-12-18 (Ryzen 7 5700X, Go 1.27.4, default `GOMAXPROCS=16`, old and new binaries interleaved, medians of six one-second samples, a VM busy on the host):

| Benchmark | Before ms/op | After ms/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| MinuteBoundaryFrame/steady | 0.417 | 0.422 | 170,874 | 170,197 | 1,158 | 1,114 |
| MinuteBoundaryFrame/boundary | 1.029 | 1.046 | 296,830 | 294,686 | 3,622 | 3,457 |
| IngestScrolled | 1.91 | 1.89 | 2,321,347 | 2,311,646 | 4,124 | 3,680 |

Times did not move beyond noise. `BenchmarkView` fell from 1,149 to 1,138 allocations and busy-one from 3,583 to 3,463. A row cache entry shrank from 96 to 88 bytes, and busy-one retained memory fell 0.8%. The boundary frame still re-renders the 11 visible messages: they are seconds old, so "now" becomes "1m". It is about 2.45x the steady frame before and after this change. The frame-assembly change above halved the steady frame, so the 2x objective below was no longer met. The next section restores it for the inline layout.

### Minute boundary without re-measuring the backlog

At a minute boundary `chatViewport.refreshMetaBucket` moves the retained row counts to the new minute without rebuilding the projection. A minute can change a message's row count only when the time text it draws changes width: "now" becomes "1m", "4m" becomes the clock time, or, in a grouped header that draws author meta, a follow or "seen" age moves to more digits or another unit ("9m" to "10m", "59m" to "1h"). A CPU profile of `BenchmarkMinuteBoundaryFrame/boundary` at `GOMAXPROCS=2` put 18% of the samples in `refreshMetaBucket`. Most of that was `render.RowCountUnchangedAcrossMinute` measuring, cluster by cluster, the cached rows of the 119 inline messages whose timestamp changed width. The rest was two `time.Time.Sub` calls for each of the 2,000 messages. In the grouped layout, every group header in the backlog was rendered again at every boundary, because each author's "seen" age changes every minute. Three changes:

- `termtext.Width` counts runs of printable ASCII without segmenting them. No grapheme rule joins two printable ASCII bytes, so each one is a one-cell cluster. The last byte of a run is segmented together with what follows it, because a combining accent or a keycap can join it. `TestWidthCountsPrintableASCIIRunsAsClusters` and `FuzzClustersAgreeWithAnsi` hold `Width` to the sum of the clusters. The change speeds up every caller of `Width`, not only the row check.
- `render.MinuteShift` keeps the bounds of the two relative-timestamp windows. A message older than both windows is ruled out with two comparisons before the exact width check.
- A grouped header with author meta renders again only when its rows can change. Its cached rows keep their count when the role, tenure and follow flag are unchanged and every clock label keeps its width (`render.TimeKey.SameWidths`). Each label is one word, so the header breaks at the same places. The next View renders any visible header again for its new text, so no stale age is drawn.

`TestFastRowCountCheckAgreesWithFullRender` renders 10,944 cases: inline and grouped, widths 16 to 80, and timestamps, follow ages and "seen" ages next to every unit and digit-count boundary, moved a minute forward, a minute back and an hour forward. Whenever the shortcut keeps a row count, the full render agrees. `TestViewportRowCountsFollowTheClock` holds the retained counts to a full rebuild while the clock moves across timestamp and age boundaries, inline and grouped. `TestMinuteBoundaryRendersOnlyVisibleGroupedHeaders` pins the grouped saving.

Measured on 2026-12-18 (Ryzen 7 5700X, Go 1.27.4) with `go test -run '^$' -bench '^BenchmarkMinuteBoundaryFrame$' -benchmem`, at `-cpu 2` and at the default `GOMAXPROCS=16`. Binaries from before and after the change ran interleaved, and the table gives medians of ten one-second samples. The `grouped-` pair is the same frame drawn in the grouped layout. The benchmark gained it with this change:

| Benchmark | GOMAXPROCS | Before ms/op | After ms/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| MinuteBoundaryFrame/steady | 2 | 0.369 | 0.371 | 160,890 | 160,887 | 930 | 930 |
| MinuteBoundaryFrame/boundary | 2 | 0.886 | 0.709 | 277,990 | 278,002 | 2,937 | 2,937 |
| MinuteBoundaryFrame/grouped-steady | 2 | 0.372 | 0.416 | 160,958 | 160,924 | 965 | 965 |
| MinuteBoundaryFrame/grouped-boundary | 2 | 16.903 | 1.899 | 12,181,026 | 926,114 | 50,766 | 5,616 |
| MinuteBoundaryFrame/steady | 16 | 0.386 | 0.375 | 160,962 | 160,944 | 930 | 930 |
| MinuteBoundaryFrame/boundary | 16 | 0.907 | 0.702 | 278,135 | 278,118 | 2,937 | 2,937 |
| MinuteBoundaryFrame/grouped-steady | 16 | 0.397 | 0.375 | 160,972 | 160,972 | 965 | 965 |
| MinuteBoundaryFrame/grouped-boundary | 16 | 17.505 | 1.997 | 12,183,150 | 926,459 | 50,766 | 5,616 |

The grouped-steady samples at `GOMAXPROCS=2` were noisy (0.36 to 0.60 ms after the change); nothing in a steady frame changed. With the inline layout, which is the default, the boundary frame went from 2.40x to 1.91x the steady one at `GOMAXPROCS=2`, and from 2.35x to 1.87x at 16. The 2x objective is met, with little margin: across the ten paired samples the ratio ranged from 1.70x to 2.59x. Against the 20 ms reveal tick, the boundary frame now has about 28x headroom (22x before). In the same CPU profile, `refreshMetaBucket` fell from 18% to 5% of the samples and `RowCountUnchangedAcrossMinute` from 11% to 1.7%. The profile also covers the untimed rewind, which crosses the minute back. Most of the remaining 0.34 ms is the repaint of the 11 visible messages whose label changes. `render.Rows` is 11% of the samples, and `styleChatRowWindow`, which restyles their 22 rows with one `lipgloss.Style.Render` per fragment, is 27%. That repaint has to stay, or the rows would draw stale timestamps. The other benchmarks did not regress: `BenchmarkView`, `BenchmarkTUIWorkload` and `BenchmarkIngestScrolled` were 1% to 4% faster, and `render.BenchmarkRows*` up to 13% faster (`BenchmarkRowsMention`), with unchanged allocations.

The grouped boundary frame went from 45x to about 5x the steady one: 4.6x at `GOMAXPROCS=2` against the noisy grouped-steady median above, 5.1x against the steadier before-change one, and 5.3x at 16. An independent interleaved rerun (ten pairs each) measured 5.25x at `GOMAXPROCS=2` (4.91x to 5.47x) and 5.30x at 16, with the inline ratio at 1.91x for both. The 2x objective is not met for the grouped layout. Its CPU profile puts 42% of the samples in rendering the 119 headers whose timestamp changed width again, although only the header rows depend on the clock. Another 19% goes to the roster lookup and key comparison for each of the 2,000 headers. Neither needs stale text to remove. Counting only the header rows, and checking the author ages once per author rather than once per message, are left for a follow-up. The TUI overhaul took the first of them and met the objective (next section).

### Grouped minute boundary: retimed headers

The TUI overhaul brought the grouped boundary frame under the 2x objective. A grouped header is one row whenever it fits the pane, and its width is the sum of its parts: avatar, name (and login), badges, the clock and the author meta. Only the clock and the author meta depend on the minute. Four changes:

- `render.KeepsRowCount` adds up those widths, without drawing, for a header whose clock labels changed width. The header keeps its row count when it fits on one row at both minutes. `chatViewport.refreshMetaBucket` asks it about each of the 2,000 headers through pointers, so no `render.Options` (840 bytes) or `twitch.ChatMessage` (400 bytes) is copied per header, and `display.NormalizeLayoutMode` and `NormalizeBadgeMode` return a value that already names a mode without lowercasing it. Its first check, whether every clock label keeps its width, replaces `TimeKey.SameWidths`.
- `render.Retime` redraws only the clock fragments of such a header: the timestamp and the author meta, built into one buffer each. The row cache keeps the body rows and their painted lines and paints only the header line again. The 119 headers that used to render again at every boundary now render none.
- `Row.TerminalString` writes a one-line fragment in `#rrggbb` colors without strikethrough as its SGR sequence directly, as `widget.StyledText` already did, and passes any other fragment to `lipgloss.Style.Render`. `TestWriteFragmentMatchesLipgloss` holds the two byte for byte. This cut the repaint of the 11 visible inline rows whose timestamp changed.
- The canvas ink (the SGR around each frame line, and the pane gutter) is formatted once per theme on `activeTheme`, and the help-strip memo lives on the model's own `surfaceState.helpBar` pointer. Neither is on `channelStateSet` any more, and `paintCanvas` takes the ink instead of the channel set.

`TestFastRowCountCheckAgreesWithFullRender` now runs `KeepsRowCount` and `Retime` themselves over 13,680 cases, with badges, text badges and logins beside names added: whenever `KeepsRowCount` keeps a row count the full render agrees, and whenever `Retime` redraws a header its rows equal `render.Rows`. `TestHeaderCellsMatchDrawnHeader` holds the arithmetic to the drawn header cell for cell. `TestMinuteBoundaryWarmFrameMatchesCold` holds a frame drawn from the warm cache after the clock moves a minute, an hour or forty days to the frame an empty cache draws.

Measured on 2026-12-18 (Ryzen 7 5700X, Go 1.27.4) with `go test -run '^$' -bench '^BenchmarkMinuteBoundaryFrame$' -benchmem -cpu 2`. Test binaries built from `ebc61c93`, before the TUI overhaul, and from the tree after it ran interleaved, and the table gives medians of five 300 ms samples:

| Benchmark | Before ms/op | After ms/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| MinuteBoundaryFrame/steady | 0.329 | 0.284 | 160,807 | 157,927 | 930 | 858 |
| MinuteBoundaryFrame/boundary | 0.653 | 0.408 | 277,974 | 245,796 | 2,937 | 1,430 |
| MinuteBoundaryFrame/grouped-steady | 0.331 | 0.276 | 160,873 | 157,028 | 965 | 879 |
| MinuteBoundaryFrame/grouped-boundary | 1.903 | 0.531 | 926,160 | 170,344 | 5,617 | 1,034 |

The grouped boundary frame went from 5.75x to 1.92x the grouped steady frame in time (1.90x to 1.94x across the five pairs) and from 5.8x to 1.18x in allocations. The objective is met, with little margin in time. The inline boundary frame went from 1.99x to 1.44x, and 1.67x in allocations. Most of what is left in the grouped frame is the per-header check itself: in a CPU profile, `refreshMetaBucket` is 40% of the boundary frame: about half of that is the row cache and roster map lookups for the 2,000 headers, and about a third the label and width checks. `paintSizedCanvas` measuring each frame line is another 19%, in the steady frame too.

The same binaries, interleaved the same way at the default `GOMAXPROCS=16`, give the View and workload benchmarks below. Every frame got faster, and only `InspectView` allocates more: the two-column field table of the overhaul costs 36 allocations (+2%) and 9.6 KB (+7%) per View, under the 10% line, while its time fell 8%. The `render.BenchmarkRows*` times moved by +1% to +6%, with unchanged allocations except `RowsGrouped`, which makes 21 instead of 22: its timestamp is one string now. A second run, interleaving a build from just before these four changes, put `RowsASCII` and `RowsGrouped` about 5% slower before them and level after them, so the 5% came with the overhaul's earlier card and body work, under the 10% line.

| Benchmark | Before ms/op | After ms/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| View/messages=5000 | 0.319 | 0.265 | 150,340 | 147,764 | 968 | 866 |
| ViewSize/80x24 | 0.186 | 0.152 | 67,246 | 65,704 | 748 | 695 |
| ViewSize/120x40 | 0.367 | 0.307 | 153,316 | 146,352 | 968 | 866 |
| ViewSize/320x90 | 1.287 | 1.201 | 454,102 | 425,730 | 986 | 900 |
| TUIWorkload/quiet-many | 0.407 | 0.351 | 254,399 | 255,716 | 2,287 | 1,038 |
| TUIWorkload/busy-one | 0.659 | 0.460 | 387,111 | 357,473 | 2,953 | 1,499 |
| TUIWorkload/busy-animated | 0.576 | 0.440 | 461,250 | 445,312 | 3,082 | 1,696 |
| ComposerViewWithMentions | 0.501 | 0.422 | 125,672 | 120,792 | 916 | 686 |
| CommandPaletteView | 0.331 | 0.296 | 138,898 | 140,505 | 1,163 | 1,049 |
| ChannelPickerView | 0.387 | 0.352 | 188,637 | 186,832 | 1,153 | 1,014 |
| InspectView | 0.437 | 0.401 | 131,885 | 141,462 | 1,668 | 1,704 |

### Update copies and span styling

Bubble Tea passes the model by value, so each `Update` copies `shellModel` to the heap twice: once for the value receiver and once for the `tea.Model` it returns. The active theme was 1,488 of the model's 3,760 bytes. A built theme never changes, so the model now holds a `*activeTheme` and `setTheme` swaps in a new one. A warm busy-one `Update(frameMsg)` fell from 8,216 to 4,632 bytes, at 3 allocations both times.

`trimScrollback` copies the kept messages into a fresh array so the dropped ones can be collected. That array had no spare capacity, so the first append after a trim copied the whole backlog again. The array now has room for every append up to the next trim.

`lipgloss.Style.Render` runs its whole block layout (wrapping, padding, borders, margins) even for a one-line span. In a busy-animated CPU profile it was 35% of the time. `widget.StyledText` now writes a line with no newline, carriage return or tab as its SGR sequence directly, and passes any other text to lipgloss. `BackgroundSpaces`, `BackgroundStyledLine`, the message rail and icon, and each cluster of gradient text draw through it. After the change `Style.Render` is 18% of busy-animated CPU, and the view goldens and generated screenshots are byte-identical.

Measured on 2026-12-18 (Ryzen 7 5700X, Go 1.27.4, default `GOMAXPROCS=16`) with `go test -run '^$' -bench 'BenchmarkTUIWorkload|BenchmarkView' -benchmem -count=10 ./internal/app`. The binaries from before and after the change ran interleaved, and the table gives medians of ten one-second samples:

| Benchmark | Before B/op | After B/op | Before allocs/op | After allocs/op |
| --- | ---: | ---: | ---: | ---: |
| View/messages=5000 | 155,637 | 150,338 | 1,138 | 968 |
| TUIWorkload/quiet-one | 130,204 | 120,951 | 1,104 | 921 |
| TUIWorkload/quiet-many | 297,358 | 254,410 | 3,137 | 2,287 |
| TUIWorkload/busy-one | 532,138 | 396,670 | 3,463 | 2,981 |
| TUIWorkload/busy-many | 500,674 | 367,148 | 2,479 | 1,971 |
| TUIWorkload/busy-animated | 622,186 | 461,502 | 3,878 | 3,079 |
| TUIWorkload/busy-many-batched | 425,254 | 324,691 | 2,444 | 1,935 |

The host load rose to 19 during that run, so its times were too noisy to compare. A second interleaved run of ten samples, at a load of 2 to 9, measured the times below. benchstat put each change at p <= 0.007:

| Benchmark | Before ms/op | After ms/op | Change |
| --- | ---: | ---: | ---: |
| TUIWorkload/quiet-many | 0.694 | 0.420 | -39% |
| TUIWorkload/busy-one | 0.918 | 0.761 | -17% |
| TUIWorkload/busy-animated | 0.857 | 0.661 | -23% |

Against the 20 ms reveal tick, a busy-animated frame now has about 30x headroom.

### Iteration 4 frame-time headroom

Measured on 2026-12-18 (Ryzen 7 5700X, Go 1.27.4, default `GOMAXPROCS=16`) with `go test -run '^$' -bench '^(BenchmarkView|BenchmarkTUIWorkload|BenchmarkMinuteBoundaryFrame|BenchmarkIngestScrolled)$' -benchmem ./internal/app`. Test binaries built from `acdefa6c`, before iteration 4, and from the tree after its render and allocation changes ran interleaved; the table gives medians of five one-second samples. Headroom is the 20 ms reveal tick divided by the time per op:

| Benchmark | Before ms/op | After ms/op | Before headroom | After headroom |
| --- | ---: | ---: | ---: | ---: |
| View/messages=5000 (steady View) | 0.808 | 0.331 | 25x | 60x |
| TUIWorkload/busy-one | 1.311 | 0.706 | 15x | 28x |
| TUIWorkload/busy-animated | 1.506 | 0.599 | 13x | 33x |
| MinuteBoundaryFrame/boundary | 1.513 | 0.905 | 13x | 22x |
| IngestScrolled | 2.98 | 1.71 | 6.7x | 11.7x |

Two of these benchmarks changed during the iteration as well as the code they measure. The old `BenchmarkIngestScrolled` timed a viewport rebuild; against the corrected 2.36 ms baseline above, its headroom went from 8.5x to 11.7x. The old `BenchmarkMinuteBoundaryFrame` left the roster empty.

Warm View allocations, which `TestViewAllocBudget` pins, went from 1,088 to 880 for busy-one, from 1,844 to 1,397 for busy-many and from 3,108 to 2,217 for quiet-many. Under `-race` they went from 1,169 to 898, from 1,948 to 1,415 and from 3,259 to 2,236.

### Budget tests

`internal/app/perf_budget_test.go` holds the phase 7 scaling contracts and the allocation pins added since. They count bytes, allocations or renders, not wall time, so they run in the blocking `go test ./...` and `go test -race ./...` jobs.

| Test | Contract | Enabled by | Measured before the fix |
| --- | --- | --- | --- |
| `TestIngestAllocsIndependentOfBacklog` | Scrolled Update+View allocated bytes at backlog 2,000 < 1.5x backlog 200 | T-154 | 1.76 MB/op vs 5.40 MB/op, ratio 3.07 |
| `TestMinuteBoundaryDoesNotRerenderOldMessages` | With every author in the roster, crossing a minute re-renders 0 of 500 inline messages older than five minutes and a 2-minute-old one once; grouped headers whose "seen" age changed re-render | T-153 | 500 of 500 re-rendered |
| `TestMinuteBoundaryRendersOnlyVisibleGroupedHeaders` | With every author's "seen" age changing within its width, a minute boundary re-renders only the grouped headers on screen: at least one, and no more than the pane has rows, of 500 | iteration 4 | 500 of 500 re-rendered |
| `TestRowCacheHitDoesNotAllocate` | A row cache hit allocates nothing, inline or grouped | iteration 4 | 8 allocations per hit |
| `TestAnimationOffRendersOnce` | With motion off, `render.Rows` runs once per message | T-156 | already passed at T-010: one render per message |
| `TestViewAllocBudget` | Warm 120x40 View allocations within 25% of the TUI overhaul counts: busy-one 1,015, busy-many 1,185, quiet-many 1,215 | T-158; tightened in iterations 4 and 5 and the TUI overhaul | 41,248 busy-one allocations per warm View at T-010; 1,088 before iteration 4, under a single 28,090 budget |
| `TestUpdateFrameAllocationPin` | Warm busy-one `Update(frameMsg)` within 25% of 3 allocations and 4,632 B | iteration 4 | 3 allocations, 8,216 B |
| `TestGroupedMinuteBoundaryAllocationPin` | The warm grouped busy-one frame that crosses a minute, every author in the roster, within 25% of 1,034 allocations and at most twice the grouped steady frame's | iteration 5; lowered in the TUI overhaul | 5,616 allocations, about 5.8x the grouped steady frame |
| `TestMinuteBoundaryWarmFrameMatchesCold` | After the clock moves a minute, an hour or forty days, the frame drawn from the warm row cache equals the one an empty cache draws, inline and grouped, at the tail and scrolled back | TUI overhaul | new with the retimed headers it guards |
| `TestTrimScrollbackLeavesAppendHeadroom` | After a trim, the appends up to the next trim allocate nothing | iteration 4 | the first append after a trim copied the backlog |

The ingest test compares allocated bytes because the per-message backlog rebuild is a few large slices: the allocation count barely moves (about 42,000 vs 47,000) while the bytes triple.

The View budgets sit at most 25% above the counts of 815, 949 and 973 allocations measured on 2026-12-18, which repeat exactly from run to run and are the same under `-race`. Iteration 4 set them at about twice its counts (1,800, 2,800 and 4,400), replacing a single busy-one budget of 28,090, about 26 times the count, which a View that allocated 20 times as much still passed. Iteration 5 tightened them to a quarter over its counts of 880, 1,397 and 2,217, and the TUI overhaul to a quarter over its own: 201 extra allocations in `shellModel.View` now fail the busy-one case. `TestUpdateFrameAllocationPin` measured the same 3 allocations and 4,632 B on 2026-12-18: the help memo pointer the model gained still fits the same allocation size class.

`TestGroupedMinuteBoundaryAllocationPin` measures the `grouped-boundary` case of `BenchmarkMinuteBoundaryFrame` with the same fixture. It was 5,616 allocations, about 5.8 times the 965 of the grouped steady frame, when iteration 5 pinned it. The TUI overhaul brought it to 1,034, 1.18 times the 879 of the steady frame, the same under `-race`, and lowered the pin to that count. The test also measures the steady frame and fails when the boundary frame allocates more than twice as much, the allocation half of the <= 2x objective below. The time half is measured by the benchmark, not gated: it is too noisy on shared runners.

### CI performance evidence

The `perf-evidence` job in `.github/workflows/ci.yml` runs `BenchmarkTUIWorkload` and `BenchmarkAppendBatch100*` with `GOMAXPROCS=2` through `scripts/bench-compare.sh`, comparing a pull request with its base commit and a push to `main` with the commit before it. The script builds both sides' test binaries once, the base's in a temporary git worktree, runs six rounds that alternate the sides so runner noise falls on both, and compares them with `benchstat`, which it runs pinned through `go run` so it stays out of `go.mod`. The comparison goes to the job summary, under a title that names the base commit the script measured (it writes that commit's id to `base-commit`), and `base.txt`, `base-commit`, `head.txt` and `benchstat.txt` are uploaded as the `perf-evidence` artifact. When the base is not in the clone, as after a force push, or does not build, only the head runs and the title says no base was measured. The job never blocks a merge: shared runners vary too much to gate on time. `scripts/bench-compare.sh /tmp/twi-bench origin/main` makes the same comparison locally. The budget tests above are the blocking gate.

### Service-level objectives

These targets apply to the model benchmark on the reference machine with `GOMAXPROCS=2`. They are set at or slightly above the expected post-fix baselines (PERF-025) and are the phase 7 exit criteria. The regression budgets above stay as looser tripwires for any hardware.

| Objective | Target | Owning work |
| --- | --- | --- |
| busy-one Update+View | <= 12 ms/op | PERF-003 step 1 (T-018), then T-154 |
| Minute-boundary frame | <= 2x a normal frame | T-153 (`BenchmarkMinuteBoundaryFrame`). 2026-12-18, after the TUI overhaul: met for the inline layout at 1.44x and for the grouped layout at 1.92x, 1.18x in allocations (see "Grouped minute boundary: retimed headers"). `TestGroupedMinuteBoundaryAllocationPin` holds the grouped frame within 25% of its 1,034 allocations and under twice the steady frame's |
| quiet-many Update+View | <= 3 ms/op | T-159 |

T-159 (2026-11-30, Ryzen 7 5700X, Go 1.27.4, `GOMAXPROCS=2`, `scripts/profile-tui.py --check`). The chrome clock follows the fastest motion on screen, and the sidebar styles only the lines its pane keeps. quiet-many model median 2.77 ms/op, 1.30 MB/op, 36,914 allocs/op. Native quiet-many: 5.3 views/s at 2.8% CPU/core (October baseline 10.3 views/s at 5.9%).

T-160 (2026-11-30, Ryzen 7 5700X, Go 1.27.4, `GOMAXPROCS=2`, `go test -bench BenchmarkTUIWorkload/quiet-many -benchmem -benchtime=1s -count=3 -cpu=2`). The sidebar window follows the highlighted channel. quiet-many model median 2.80 ms/op, 1.29 MB/op, 36,912 allocs/op. That workload leaves the highlight on the first channel, so it styles the same row count as the prefix clip. Native views/s were not re-sampled.

T-155 (2026-12-01, Ryzen 7 5700X, Go 1.27.4, `GOMAXPROCS=2`, `scripts/profile-tui.py` three one-second samples). The live chat read takes up to 64 messages already waiting and folds them into one Update. `BenchmarkTUIWorkload/busy-many-batched` median: 2.00 ms/op, 1.15 MB/op, 16,755 allocs/op, 500 frames/s. The same run's busy-many, ten separate Updates, was 2.01 ms/op, 1.20 MB/op, 16,788 allocs/op, 498 frames/s. A frame is still the 2,000-message view, so ten arrivals barely move frames/s. An idle channel defers its viewport until the first read. quiet-many retained memory median on this host: 1,842 B/channel, under the 3,000 budget.

T-161 (2026-12-01, Ryzen 7 5700X, Go 1.27.4, `go test -run '^$' -bench Retained -benchmem ./internal/app`). Filters read traits stored at ingest. With a tag map on every message, busy-one retained 4,852,384 B/channel and busy-one-tags (20 IRC tags on each of 2,000 messages) retained 7,343,096 B/channel, +51.3%. That is over the 25% line, so a channel keeps those maps for the newest 200 settled messages and drops the rest as scrollback trims. The same command after that change: busy-one 4,863,488 B/channel, busy-one-tags 5,099,664 B/channel, +4.9%. Three further samples at `GOMAXPROCS=1` put the medians at 4,826,712 and 5,094,816 (+5.6%). Untagged busy-one stayed inside the existing retained budget. Inspect of a message outside that window reports no raw tags; the error filter still matches from the bit taken at ingest.

### Composer and overlay views

T-164 (2026-12-03, Ryzen 7 5700X, Go 1.27.4, `GOMAXPROCS=2`, `go test -run '^$' -bench 'ComposerView|PaletteView|PickerView|InspectView' -benchmem -benchtime=1s -count=5 ./internal/app`). Medians of five one-second samples. Each sample is one warm `View` on a 120x40 animation-off shell: a mention draft `@a` over a 4,096 roster, the command palette, the channel picker with 500 follows, or inspect of one message. Load average was about 6 on 16 threads, so treat the times as an upper bound and compare allocations first. No view code changed. Completions already keep the top matches, and the palette and picker each build their visible list once per View. A full frame here is about 1 ms. The second inspect redact was left in place: this bench does not isolate it, and no view edit was kept without a measured win.

| Benchmark | ms/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| BenchmarkComposerViewWithMentions | 1.296 | 491,580 | 5,822 |
| BenchmarkCommandPaletteView | 1.101 | 473,402 | 6,732 |
| BenchmarkChannelPickerView | 1.249 | 651,697 | 8,469 |
| BenchmarkInspectView | 1.032 | 404,539 | 4,890 |
