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

| Case | Update+view ms | Allocated MB/op | Allocations/op | GC-live total MB | GC-live MB/channel |
| --- | ---: | ---: | ---: | ---: | ---: |
| quiet-one | 1.80 | 0.80 | 22,353 | 0.0396 | 0.0396 |
| quiet-many | 3.28 | 1.40 | 41,091 | 0.1151 | 0.0012 |
| busy-one | 14.80 | 13.37 | 50,201 | 4.8717 | 4.8717 |
| busy-many | 12.10 | 12.35 | 51,134 | 15.7523 | 1.5752 |
| busy-animated | 17.63 | 17.95 | 69,618 | 15.7523 | 1.5752 |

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

Numeric upper bounds below round up measured busy-case baselines with roughly twofold headroom, with practical floors for small idle measurements. Slow-terminal overflow varied from about 2% to 12% across stable samples because screen writes coalesce differently; its 25% ceiling rounds up twice the worst measured value and accompanies the minimum processed fraction. Normal-writer overflow remains limited to 1%. The native timing/CPU/throughput gates require comparable idle hardware; CI on slower or heavily shared machines should collect evidence without `--check`, then compare allocation/memory medians and repeat marginal timing failures. They are regression tripwires, not new product guarantees.

| Model case | Max ms/op | Max MB/op | Max allocations/op | Max retained MB/channel |
| --- | ---: | ---: | ---: | ---: |
| quiet-one | 5 | 1.5 | 45,000 | 0.096 |
| quiet-many | 9 | 3.0 | 90,000 | 0.003 |
| busy-one | 40 | 30.0 | 130,000 | 12.000 |
| busy-many | 35 | 28.0 | 125,000 | 4.000 |
| busy-animated | 45 | 40.0 | 170,000 | 4.000 |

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

Recorded final cohort after module tidy: `/tmp/twi-tui-performance-final-module`; source SHA-256 `803a91335b31614b24891bfc15f5cd7cf3a7baae5a4c40ec2391481f6e1d7c10`. All measured budgets passed and source was unchanged during this final cohort.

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

`BenchmarkView`, `BenchmarkMaxScrollOffset` and `BenchmarkTUIWorkload` run one `View()` and one `maxScrollOffset()` before `b.Loop`. `b.Loop` times its first iteration, so without the warm-up a short run reported the cold row-cache fill (527 ms for the 5,000-message View) instead of a steady frame.

```sh
GOMAXPROCS=2 go test -run '^$' -bench 'BenchmarkTUIWorkload|BenchmarkView|BenchmarkMaxScrollOffset' -benchmem -benchtime=1s -count=5 ./internal/app | tee /tmp/twi-tui-bench.txt
```

T-010 baseline (2026-11-28, same Ryzen 7 5700X and Go 1.27.2, `GOMAXPROCS=2`, medians of five one-second samples). The host was shared with other heavy jobs (load average about 100 on 16 threads), so treat times as an upper bound and compare allocations first:

| Benchmark | ms/op | MB/op | Allocations/op |
| --- | ---: | ---: | ---: |
| TUIWorkload/quiet-one | 7.58 | 0.79 | 22,352 |
| TUIWorkload/quiet-many | 13.69 | 1.39 | 41,094 |
| TUIWorkload/busy-one | 69.01 | 14.78 | 69,984 |
| TUIWorkload/busy-many | 68.42 | 13.03 | 55,086 |
| TUIWorkload/busy-animated | 50.55 | 17.73 | 59,242 |
| View/messages=5000 (warm) | 22.80 | 3.59 | 39,165 |
| MaxScrollOffset/messages=5000 (warm) | 7.56 | 2.29 | 2 |

Times spread up to 100% between samples on that host; allocated bytes stayed within 1% for every case except busy-one (11%). The busy cases ran only a few iterations per second, which is why their allocation counts sit above the October medians. Rerun on an idle host before using these as a before figure.

### Budget tests

`internal/app/perf_budget_test.go` holds the phase 7 scaling contracts. Each test has its final assertion and stays skipped until the named task deletes its `t.Skip` line. They count bytes, allocations or renders, not wall time, so they run in plain `go test ./...` once enabled.

| Test | Contract | Enabled by | Measured at T-010 (unskipped) |
| --- | --- | --- | --- |
| `TestIngestAllocsIndependentOfBacklog` | Scrolled Update+View allocated bytes at backlog 2,000 < 1.5x backlog 200 | T-154 | 1.76 MB/op vs 5.40 MB/op, ratio 3.07 |
| `TestMinuteBoundaryDoesNotRerenderOldMessages` | Crossing a minute re-renders 0 of 500 messages older than an hour; a 2-minute-old one re-renders once | T-153 | 500 of 500 re-rendered |
| `TestAnimationOffRendersOnce` | With motion off, `render.Rows` runs once per message | T-156 | passes: one render per message |
| `TestViewAllocBudget` | Warm 120x40 busy-one View <= post-fix allocations x2 | T-158 | 41,248 allocations per warm View |

The ingest test compares allocated bytes because the per-message backlog rebuild is a few large slices: the allocation count barely moves (about 42,000 vs 47,000) while the bytes triple.

### CI performance evidence

The `perf-evidence` job in `.github/workflows/ci.yml` runs `BenchmarkTUIWorkload` and `BenchmarkAppendBatch100*` five times with `GOMAXPROCS=2` and uploads `bench.txt` as the `perf-evidence` artifact. It never blocks a merge: shared runners vary too much to gate on time. To compare a branch, download its artifact and one from a `main` run and run `benchstat main.txt branch.txt`. The budget tests above are the blocking gate.

### Service-level objectives

These targets apply to the model benchmark on the reference machine with `GOMAXPROCS=2`. They are set at or slightly above the expected post-fix baselines (PERF-025) and are the phase 7 exit criteria. The regression budgets above stay as looser tripwires for any hardware.

| Objective | Target | Owning work |
| --- | --- | --- |
| busy-one Update+View | <= 12 ms/op | PERF-003 step 1 (T-018), then T-154 |
| Minute-boundary frame | <= 2x a normal frame | T-153 (`BenchmarkMinuteBoundaryFrame`) |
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
