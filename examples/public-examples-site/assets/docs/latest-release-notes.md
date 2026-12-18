# Latest Release Notes

This docs-site page mirrors the first section returned by
`tools/changelogcheck.LatestEntry(CHANGELOG.md)`.

## v8.1.0 — repo consolidation (`exp/`), Go 1.23–1.27 adoption, crash/observability hardening, and Chromium DOM speedup

Version 8.1.0 is a minor release on the `v8` module path that consolidates all
21 experimental packages under `exp/` (plus `research/`, `agents/`, and
`security/` under `docs/`) so the module root stays focused on the stable core
and supported companions, adopts Go 1.23–1.27 standard library and generic-method
ergonomics, overhauls the browser rendering microarchitecture and JS/Wasm bridge,
hardens crash containment and observability, and fixes `sql.Rows.Err()` handling
across example database loops. All stable core and supported companion APIs
remain 100% backwards-compatible (`tools/api_compat_guard` passes for both native
and `js/wasm`). The toolchain pin advances to `go1.27.5` (`go 1.27.0` language
floor).

### Experimental Package Relocation (`exp/`)

Per the documented `Experimental` stability policy in
[docs/REFERENCE_MANUAL/15-design-notes-and-boundaries.md](docs/REFERENCE_MANUAL/15-design-notes-and-boundaries.md),
the following 21 experimental packages moved from the module root into `exp/`:

- `agentbridge`, `agentui`, `compute`, `db` (`sqlite`, `offthread`, `durability`),
  `delta`, `deprecation`, `domain`, `escalate`, `gcpacing`, `kvstate`,
  `localfirst`, `projection`, `query` (`devtools`), `scheduler`,
  `servercomponents`, `serverfn`, `textutil`, `timetravel` (`devpanel`), `trace`,
  `wholestack`, `workbench` (`fixtures`, `gallery`) → `github.com/monstercameron/GoWebComponents/v8/exp/<pkg>`
- Non-code root directories `research/`, `agents/`, and `security/` moved under
  `docs/research/`, `docs/agents/`, and `docs/security/`.

### Highlights

- **Rendering microarchitecture & JS/Wasm bridge (`__gwcBatchV2`):**
  - Replaced `WeakRef` + `FinalizationRegistry` node bookkeeping with direct `refs[]` indexing, lazy `ensureValue()`, O(1) `batchID` equality, unified ASCII varint mutation opcodes (`a`/`c`/`r`/`t`/`x`/`f`), O(N) `firstChild`/`nextSibling` child binding (`__gwcBindChildrenByID`), single-call `__gwcAppendHTMLByID`, and `__gwcRemoveTailByID`.
  - Replaced eager render-time DOM binding with lazy commit-time `bindNeededSerializedChildren` (0 bridge calls on refreshes and trailing appends), added `[256]uint8` HTML-escape lookup tables and pooled mount buffers, unwrapped single-child pass-through component wrappers for `AppendHTMLFragment`, and skipped clean subtrees/childless leaves in `workLoop` and `commitWorkFiber`.
  - Added a zero-map two-pointer in-order subsequence keyed reconciler for list filtering, recycled `childrenSlab`/`hooksSlab` pools, positional compact host-attribute diffing, compiled zero-reflection struct equality plans in `ui.Typed`, pointer-based `tagPtr` HTML constructors, and bitwise-OR prop/event scans.
  - Fixed 0-dependency `GoUseMemo`/`GoUseMemoFor`/`GoUseCallback` recomputation via `initialized bool` (0 extra bytes) and consolidated per-effect `defer recover()` into a single `defer` per fiber. `unsafe.Sizeof(Fiber{})` stays bounded at `<= 264` bytes.
- **Measured Chromium performance (Example 201 vs production React 19.2.4, `go1.27.5`, 7 iterations / 2 warmups / seed 20101 on `windows/arm64`):**
  - Worker-Relevant DOM Score improved from **18 → 24** (+33%), Full-Surface from **20 → 24** (+20%), with `Primitive Render` at **3.87 ms vs 6.29 ms** (**1.62× faster than React 19.2.4**), `Core Render` down 45% (**6.61 → 3.64 ms**), `Content Render` down 40% (**16.23 → 9.76 ms**), `Primitive Append` down 40% (**10.80 → 6.46 ms**), and `Core Append` down 38% (**22.69 → 14.10 ms**).
- **Go 1.23–1.27 API & ergonomic upgrades:**
  - **Generic methods (Go 1.27):** `exp/query.Cache` (`Fetch[T]`, `SWR[T]`, `Mutate[T]`, `MutateAsync[T]`, `Snapshot[T]`, `PeekAs[T]`, `SetTyped[T]`), `exp/query.Result[T].Map[U]`, `state.Snapshot` (`GetAs[T]`, `GetKey[T]`, `SetKey[T]`), `Signal[T].Derive[U]` / `ComputedSignal[T].Derive[U]`, `router.Query.As[V]` / `SearchParams.As[V]` / `SearchParams.Decode[T]` / `Location.ParamAs[V]` / `Location.DecodeQuery[T]` / `Attrs.As[T]`, `fetch.Result.JSON[T]` / `Query[T].Select[U]`, and `ui.State[T].Select[U]`.
  - **Typed UI & iterator helpers (`iter`):** `ui.CreateElementTyped[P]`, `ui.Context[T].Provide`, `html.MapSeq` / `MapKeyedSeq` / `FlatMapSeq` / `FilterMapSeq`, `router` `Params.All()` / `Query.All()` / `SearchParams.All()`, and `exp/trace.Recorder.All()` (0 allocs).
  - **Stdlib UUIDv7 (`uuid`), `os.OpenRoot`, & `http.CrossOriginProtection`:** UUIDv7 IDs in `exp/trace.NewCorrelationID`, `fetch` mutation IDs, and `exp/localfirst.NewClientID` / `NewAutoReplica` / `NewAutoText`; `http.CrossOriginProtection`, strict streaming JSON decoding (`RejectUnknownMembers`, with optional `encoding/json/v2` under `GOEXPERIMENT=jsonv2`), `Handler[Req, Resp]` + `WithMiddleware`/`WithTimeout`/`Client`/`CallWith` in `exp/serverfn`; `os.OpenRoot` confinement in `prerender` and `tools/gwc`; optional `gwc_no_raw_html` build-tag lockdown and CBOR SSR bootstrap support.
- **Crash protection, logging, observability & deterministic testing:**
  - Hardened runtime render-phase convergence recovery, added `ErrorBoundary` consecutive-recovery circuit breaker (max 10 before escalating), cancelled unmounted `AsyncBoundary` watcher goroutines, preserved commit/effect/cleanup panic fiber context, scrubbed secrets in panic reports, and isolated streaming SSR boundary fallbacks.
  - Added `logging.NewSlogHandler`, `logging.SetSinks` (`slog.MultiHandler`), and `logging.EnableInlineSecretRedaction`; added `diagnostics.FlightRecorder`, `InspectGoroutineLeaks`, `InspectProcessMemory`, and `exp/gcpacing.PauseBudgetGuard`.
  - Added `testkit/async` (`testing/synctest` `Bubble` + `goroutineleak` assertions), migrated flaky sleep-based concurrency tests across `exp/projection`, `exp/agentbridge`, `exp/kvstate`, `interop`, and `plugin`, and added missing `sql.Rows.Err()` checks across `examples/server/atlas-commerce-os/server/db` and `examples/testing/v5-load-harness`.

## v8.0.0 — dependency slimming, core rendering overhaul, and toolchain cleanup

Version 8 moves the module path from `github.com/monstercameron/GoWebComponents/v7`
to `github.com/monstercameron/GoWebComponents/v8` because root `go.mod`/`go.sum`
drops `modernc.org/sqlite` (and 8 transitive packages), consolidates SQLite onto
`github.com/ncruces/go-sqlite3`, and upgrades `golang.org/x/net` to `v0.63.0`
(fixing `GO-2026-6860` and `GO-2026-6866`). All exported v7 Go APIs remain
compatible (`tools/api_compat_guard` passes on both native and `js/wasm`); Go 1.27
remains the required toolchain floor.

### Migration from v7 to v8

1. Update your `go.mod` requirement and import paths from
   `github.com/monstercameron/GoWebComponents/v7` to
   `github.com/monstercameron/GoWebComponents/v8`.
2. Run `go mod tidy` to pick up the smaller dependency graph (no `modernc.org/sqlite`
   transitive closure).
3. If your app opened SQLite directly using the legacy `"sqlite"` driver name
   registered by `modernc.org/sqlite`, switch to `"sqlite3"` (registered by
   `github.com/ncruces/go-sqlite3`) or use `db/sqlite`.

### Highlights & Measured Performance

- **Core rendering engine & `Fiber` compaction:** Moved 12 cold profiling,
  boundary, event-callback, and fine-grained subscription fields behind a lazily
  allocated `*fiberCold` pointer, packed Cache Line 0 (`parent/child/sibling/alternate`,
  traversal flags, `typeOf`, `hooks`), moved the scalar tail outside Go GC `ptrdata`,
  and removed double-zeroing on reused fibers. `unsafe.Sizeof(Fiber{})` shrank from
  **424 → 264 bytes (-37.7%)** (128-fiber mount slabs: **54.3 → 33.8 KB**).
- **Zero-`reflect` `isSameType` & streaming SSR escaping:** Fast-pathed component
  function/singleton comparisons without `reflect.ValueOf` and replaced per-string
  `html.EscapeString` allocations in `ssr.go`/`ssr_stream.go` with single-compare
  streaming writes.
- **Head + tail keyed diff & zero-DOM-readback child-order repair:** Trims both
  common prefix and common keyed suffix before map hashing; repairs direct host and
  single-root component lists from Go fiber pointer ranks with **0 `GetFirstChild`/
  `GetNextSibling`/`IsSameDOMNode` DOM read-backs**; upgrades fallback child-order
  matching to bidirectional cursor probing (`O(N)` on reversed lists).
- **Hookless components, CSS rule construction, SSR scope & atom notifications:**
  Lazy `&Hooks{}` allocation for hookless components, inline single-declaration
  `css.Rule`, precomputed CSS unit tables, zero-overhead unobserved SSR, lazy SSR
  `AtomRegistry`, and stack-buffered atom notifications.
- **Wails `v3.1.0` Windows desktop upgrade & expanded native APIs:** Advanced
  `third_party/wails` from `v3.0.0-beta.17` to `v3.1.0` (rebasing the fork's
  scoped menu-ownership and popup-command fixes cleanly onto `v3.1.0`), added
  multi-directory pickers (`OpenDirectories`), `TaskDialogIndirect` custom
  question buttons, sub-1.0 Windows zoom, window `show`/`hide`/`close`/`reload`/
  `snap-assist`/`set-ignore-mouse-events`/`set-enabled` + border/screen metadata,
  in-place tray updates with `Label`/`DarkModeIcon`/ICO/`position-window`,
  extended caller-owned child-window controls and DWM backdrop templates, and
  additional `v3.1.0` window events (`shown`, `hidden`, `unfullscreen`,
  `unminimized`, `unmaximized`, `dpi-changed`, `zoom-changed`).
- **Repository & CI hygiene:** Consolidated API compatibility gating onto the
  single cross-platform `tools/api_compat_guard` JSON baseline (removing 26
  scattered `api_baseline.txt` files and `internal/apidump`), retired the `parse`-prefix
  local variable convention, split oversized reconciler files, and upgraded
  `golang.org/x/net` to `v0.63.0`.

Representative 5-sample `-tags production` (`windows/arm64`) before/after medians:

| Workload | Before → After | Delta |
| --- | ---: | ---: |
| `BenchmarkPerformUnitOfWorkFunctionComponentLeaf` | 427.5 → 115.1 ns/op (656 → 16 B/op) | **-73.1%** (-97.6% B) |
| `BenchmarkPerformUnitOfWorkFunctionComponentNoPropsLeaf` | 462.1 → 118.0 ns/op (656 → 16 B/op) | **-74.5%** (-97.6% B) |
| `BenchmarkFoldRuleConstructionOnly` | 483.5 → 154.8 ns/op (15 → 2 allocs) | **-68.0%** (-86.7% allocs) |
| `BenchmarkApplyCommittedChildOrderCurrentVsLegacy/current` | 104,608 → 56,860 ns/op | **-45.6%** |
| `Fiber` struct footprint (`unsafe.Sizeof`) | 424 → 264 B/fiber | **-37.7%** |
| `BenchmarkRenderToStringMicro` | 1,198 → 796.2 ns/op (14 → 5 allocs) | **-33.5%** (-64.3% allocs) |
| `BenchmarkFoldWarmFourBundles` | 849.5 → 627.0 ns/op (16 → 3 allocs) | **-26.2%** (-81.3% allocs) |
| `BenchmarkFineGrainedKeyedDashboardReactiveTextUpdate16` | 1,724 → 1,554 ns/op (160 → 88 B/op) | **-9.9%** (-45.0% B) |
| `BenchmarkReconcileChildrenStableList16` | 1,133 → 1,027 ns/op (0 allocs) | **-9.4%** |
| `BenchmarkSSRRenderToString100Rows` | 362.6 → 329.8 µs/op (276.5 → 260.5 KB) | **-9.0%** (-5.8% B) |

## v7.0.8 — production benchmark correction

This patch includes the v7.0.7 rendering and correctness improvements below
and corrects how the Example 201 browser benchmark measures production Go/Wasm.
The public API, module path, and Go 1.27 requirement are unchanged.

Production Example 201 Go/Wasm benchmark builds exclude the development
example logger; development builds retain it. The logger ran inside scored
click actions in the historical Go browser comparisons while the React
fixture had no matching logger. A same-run, four-block Hook Grid Render A/B
measured logger-on medians of 4.6 and 5.0 ms and logger-off medians of 3.0
and 3.2 ms: **35.4% less measured DOM-ready time** by the mean of block
medians, with 40 samples and 40 rendered hook nodes per block. This measures
benchmark instrumentation overhead, **not a core-library speedup or an
overall React-relative improvement**. The published v7.0.7 results remain
historical measurements with that instrumentation present. See
[#90](https://github.com/monstercameron/GoWebComponents/pull/90), the
[same-run A/B](https://github.com/monstercameron/GoWebComponents/actions/runs/39956875326),
and [benchmark evidence](docs/benchmarks/V7-RELEASE-EVIDENCE.md).

## v7.0.7 — runtime performance and correctness patch

This patch reduces work in common rendering paths. Stable child-order commits avoid materializing an observed-node slice; exact child-order prefixes append only the remaining nodes, and a confirmed adjacent swap is repaired with one `InsertBefore`. Additional fast paths cover canonical scheduler origins, key-only element props, hook-owner lookup, retained DOM props, clean reused fibers, typed-prop comparability, and tracked atom revision writes. Derived atoms reject stale recomputations when a newer dependency write occurs, and deleting then re-registering an intermediate derived atom preserves its downstream consumers. The router query-revalidation Wasm test now waits for the loaded value to render before fixture cleanup, avoiding a test-lifecycle race. The native benchmark-drift gate balances base and candidate samples in ABBA order and aggregates all four reports without changing its 15% per-entry threshold. The public API and Go 1.27 requirement are unchanged. See [#73](https://github.com/monstercameron/GoWebComponents/pull/73), [#74](https://github.com/monstercameron/GoWebComponents/pull/74), [#75](https://github.com/monstercameron/GoWebComponents/pull/75), [#76](https://github.com/monstercameron/GoWebComponents/pull/76), [#77](https://github.com/monstercameron/GoWebComponents/pull/77), [#78](https://github.com/monstercameron/GoWebComponents/pull/78), [#79](https://github.com/monstercameron/GoWebComponents/pull/79), [#80](https://github.com/monstercameron/GoWebComponents/pull/80), [#81](https://github.com/monstercameron/GoWebComponents/pull/81), [#82](https://github.com/monstercameron/GoWebComponents/pull/82), [#83](https://github.com/monstercameron/GoWebComponents/pull/83), [#84](https://github.com/monstercameron/GoWebComponents/pull/84), [#85](https://github.com/monstercameron/GoWebComponents/pull/85), [#86](https://github.com/monstercameron/GoWebComponents/pull/86), and [#87](https://github.com/monstercameron/GoWebComponents/pull/87).

Representative before/after measurements for the PRs in this release are below. Percentages are **reductions in operation time**, not additive speedups. Most workloads are microbenchmarks or use a mock DOM; they do not measure whole-app or React-relative performance.

| PR | Measured time reduction | Workload |
| --- | ---: | --- |
| [#73](https://github.com/monstercameron/GoWebComponents/pull/73) | No reliable time gain | Stable child order; one allocation removed. |
| [#74](https://github.com/monstercameron/GoWebComponents/pull/74) | 90.6–96.3% | Exact canonical scheduler-origin lookup, native microbenchmark. |
| [#75](https://github.com/monstercameron/GoWebComponents/pull/75) | About 35–40% | Key-only props copy, isolated microbenchmark. |
| [#76](https://github.com/monstercameron/GoWebComponents/pull/76) | 35.5% | 40-fiber × 20-hook-group render under Node/Wasm; resolver alone fell 84.3%. |
| [#77](https://github.com/monstercameron/GoWebComponents/pull/77) | 19.7% native; 19.5% Wasm | Five-property DOM update using a mock DOM. |
| [#78](https://github.com/monstercameron/GoWebComponents/pull/78) | About 27% Wasm | Whole-runtime no-op refresh of a 128-row tree using a mock DOM; native result was noisy. |
| [#79](https://github.com/monstercameron/GoWebComponents/pull/79) | 50.0% native; 49.8% Wasm | 1,000-row exact-order suffix append using a mock DOM. |
| [#80](https://github.com/monstercameron/GoWebComponents/pull/80) | 19.6% Wasm | Whole-runtime 12-card content refresh using a mock DOM; native timing was inconclusive. |
| [#81](https://github.com/monstercameron/GoWebComponents/pull/81) | 72–75% | Direct adjacent-swap repair at 256–1,000 children using a mock DOM. |
| [#82](https://github.com/monstercameron/GoWebComponents/pull/82), [#83](https://github.com/monstercameron/GoWebComponents/pull/83) | Not measured | CI reporting and benchmark-gate changes. |
| [#84](https://github.com/monstercameron/GoWebComponents/pull/84), [#85](https://github.com/monstercameron/GoWebComponents/pull/85) | Not measured | Derived-atom correctness fixes. |
| [#86](https://github.com/monstercameron/GoWebComponents/pull/86) | Not measured | Wasm test fix. |
| [#87](https://github.com/monstercameron/GoWebComponents/pull/87) | 15.6% tracked `SetAtom`; 1.80% native-suite geometric mean | Node/Wasm microbenchmark: 153.2→129.3 ns/op, allocations unchanged. Balanced native CI: 176 entries, 22 improved, 2 regressed below the 15% limit, 152 within noise. |

The final Go 1.27.3 Node/Wasm A/B for #87 used the exact #85 source as its baseline; the balanced native CI compared #87 against main after #86. Neither result measures browser or React-relative performance.

A fair React 19.2.4 comparison on `main` at `40dd11ac` found GoWebComponents faster in 6 of 19 scenarios. The four reported overall React/GWC ratios were 0.863, 0.915, 0.897, and 0.922 (all below 1). In the paired browser comparison, v7's geometric mean was 3.51% slower than v6; the maintainer accepted this measured cost. These results describe the measured runs and do not establish parity with React. See the [fair browser comparison workflow](.github/workflows/fair-example201.yml) and [report visibility change in #82](https://github.com/monstercameron/GoWebComponents/pull/82).

## v7.0.6 — performance patch

`ComputedSignal.Text` no longer copies its private source-ID slice before
reactive text construction filters and joins the IDs. A focused two-source
benchmark fell from 9 allocations and 648 B to 8 allocations and 616 B per
operation. The public defensive-copy behavior of
`ReactiveRegionSourceIDs`, rendered text, API, and Go 1.27 requirement are
unchanged.

The [native drift rerun](https://github.com/monstercameron/GoWebComponents/actions/runs/39668432879)
passed across 164 shared benchmarks with a 0.13% slower geometric mean; its
previously flagged, unchanged hydration entry was 0.77% slower, within noise.
The [same-runner native comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39667994389)
passed across 185 shared entries with a 0.68% slower geometric mean.
The [direct v7.0.5 browser rerun](https://github.com/monstercameron/GoWebComponents/actions/runs/39668858776)
passed all 19 scenarios with a 0.41% faster geometric mean. An earlier
[browser capture](https://github.com/monstercameron/GoWebComponents/actions/runs/39668036316)
was 1.21% slower in aggregate without any scenario beyond its noise limit.
The [same-runner Wasm comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39667999519)
was 0.03% slower across 154 shared entries. Its strict per-entry gate flagged
an unchanged legacy child-placement benchmark at +18.26% against a 15% limit;
that benchmark does not call the changed state code. A repeat measurement was
scheduled to investigate the outlier.

## v7.0.5 — performance patch

Child-order repair now sizes its observed-node scratch slice from the expected
child count, with a minimum capacity of four. A direct 128-child reorder
benchmark against v7.0.4 fell from 12 to 7 allocations and from 11,072 B to
8,960 B per operation. The slice is temporary; a sparse DOM after external
mutation can reserve more space than the number of nodes observed. Child order,
the public API, and the Go 1.27 requirement are unchanged.

The [direct v7.0.4 browser comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39659570762)
passed all 19 scenarios with a 0.85% faster geometric mean. The
[same-runner native comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39660285250)
was 0.18% faster across 185 shared entries; the changed child-order path was
1.86% faster. The [same-runner Wasm comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39660285216)
passed its 15% per-entry gate across 154 shared entries with a 0.69% slower
geometric mean. Its changed child-order path was 0.34% slower, within noise.
One [native drift run](https://github.com/monstercameron/GoWebComponents/actions/runs/39660492852)
flagged the unchanged `FiberSiblingWalk256` benchmark at +20.5%; the dedicated
native comparison measured that entry at +0.81%.

## v7.0.4 — performance patch

Committed child-order repair now keeps each longest-increasing-subsequence tail
value beside its source index in one scratch slice. A direct 128-child reorder
benchmark fell from 4 to 3 allocations per call, with bytes unchanged at
3,200 B. Child movement, the public API, and the Go 1.27 requirement are
unchanged.

Native `gwc bench` runs now use `-trimpath` so checkout path length does not
change stack-capturing benchmark allocations. In a same-source Windows control,
two checkout paths reported 4,046 B and 3,806 B per operation before this
change; both reported 3,286 B with `-trimpath`.

The [Example 201 browser comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39645462626)
passed all 19 scenarios with a 0.95% faster geometric mean. The
[same-runner native comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39645466871)
completed 184 shared entries with a 1.02% slower geometric mean; the changed
child-order path was 1.47% slower, within its noise threshold. The
[same-runner Wasm comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39645471633)
passed its 15% per-entry gate across 153 shared entries with a 0.23% slower
geometric mean.

## v7.0.3 — performance patch

Nested fragments now flatten into one pooled scratch slice instead of borrowing
one slice per nesting level. In a focused eight-level, 16-child benchmark, this
reduced allocation from 192 B and 8 allocations per reconciliation to 24 B
and 1 allocation. The public API, child order, nil slots, and Go 1.27
requirement are unchanged.

Diagnostics stack parsing now removes frame offsets without an intermediate
split slice. Five local runs of `BenchmarkNewReport` consistently moved from
44 to 39 allocations and from 6,783 B to 6,623 B per report. Frame locations
and line numbers are covered by a focused test.

The [combined Example 201 browser comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39631334597)
passed all 19 scenarios with a 1.68% faster geometric mean. The
[same-runner native comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39631225924)
was 2.35% faster across 183 shared entries. Its stack-capturing diagnostics
entries were about 44% slower than the v7.0.2 baseline; a
[fragment-only control](https://github.com/monstercameron/GoWebComponents/actions/runs/39628425661)
reproduced this with unchanged diagnostics source. The
[same-runner Wasm comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39631967281)
passed its 15% per-entry gate across 152 shared entries, with a 0.46% slower
geometric mean.

## v7.0.2 — performance patch

Host elements with event-only or special-property props now avoid allocating
an unused compact attribute view. A focused native benchmark fell from 216 B
and 3 allocations per element to 152 B and 2 allocations; string-only props
were unchanged. The public `CreateElement` props-copy contract, exported API,
and Go 1.27 requirement are unchanged.

The [same-runner Wasm suite](https://github.com/monstercameron/GoWebComponents/actions/runs/39613566908)
passed with 148 matched entries and a 0.21% faster geometric mean. The
[Example 201 browser comparison](https://github.com/monstercameron/GoWebComponents/actions/runs/39618939912)
passed all 19 scenarios with a 6.36% faster geometric mean. The
[native drift suite](https://github.com/monstercameron/GoWebComponents/actions/runs/39618937798)
passed all per-entry gates across 158 matches; its overall geometric mean was
2.70% slower in that run, including slower unrelated projection and
virtualization entries. CI also balances browser capture order and gives one
asynchronous router Wasm test a longer scheduling deadline.
