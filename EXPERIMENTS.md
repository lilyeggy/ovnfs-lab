# ovnfs lab — four experiments

Working copy of ovnfs v0.13.1 at `/Users/mac/Desktop/resume_proj/ovnfs-lab`.
Upstream history cloned separately to `/tmp/ovnfs-upstream` (412 commits, 183 of
them `fix`).

Machine: Apple M4 Pro, macOS 26.4.1, go 1.27.4, git 2.50.1 (Apple Git-155).

## Baseline

| | |
|---|---|
| `go build` | 7.36 s, 27 MB binary |
| `go test ./...` | 35 packages ok, **4 red** (`merge`, `config`, `repo`, `rev`) |
| non-test code | 121,068 lines in 810 files |

The suite is **not green on macOS**. Any "did I break anything" claim has to
start from that.

---

## 1. Make this 100x faster

**Measurement first.** Added `checkout/bench_new_test.go` (in-process create,
no file protocol) and `watch/sync_bench_test.go`.

```
BenchmarkNew/files=100     46.3 ms/op
BenchmarkNew/files=1000    50.9 ms/op
BenchmarkNew/files=10000  106.5 ms/op
```

A flat ~46 ms floor regardless of file count, while the CPU profile showed only
~10 ms of CPU per op. The time was spent **blocked, not computing**.

Block profile → `Watcher.Sync()`. Every `ovnfs new` writes a marker file into
the watched tree and waits for FSEvents to deliver it. `watch/fsevents_darwin.go`
sets `latency = 0.05`: FSEvents holds the event for the whole batching window.

**Fix:** `latency` 0.05 → 0.01 (and `FSEventStreamFlushSync` on the barrier,
which alone was worth only ~9 ms).

| | before | after | |
|---|---|---|---|
| `Watcher.Sync` | 51.5 ms | 11.1 ms | 4.6× |
| create, 100 files | 46.3 ms | 10.8 ms | 4.3× |
| create, 1k files | 50.9 ms | 12.1 ms | 4.2× |
| create, 10k files | 106.5 ms | 32.8 ms | 3.2× |
| `ovnfs new` (CLI, warm) | 72.0 ms | 41.0 ms | 1.75× |

**Cost:** none measured. A 2000-file burst yields 70 callbacks at 0.01 against
72 at 0.05. `go test ./watch ./checkout` passes.

**Why not 100×:** a hello-world Go binary takes **17 ms** to spawn on this
machine, and `ovnfs version` (no RPC, no daemon) takes 27 ms. The remaining 41 ms
of `ovnfs new` is ~17 ms OS process spawn + ~10 ms CLI init + ~11 ms FSEvents
floor (fseventsd will not deliver faster) + ~3 ms mount. The OS sets the ceiling
at roughly 2.4× from here, not 100×.

---

## 2. Delete half the codebase without breaking anything

**Provably dead code:** `golang.org/x/tools/cmd/deadcode` reports 140
unreachable functions — **361 lines, 0.3%**. There is no half to delete.

**Deletion experiment** (`/tmp/ovnfs-min`, a macOS-only tree):

| removed | why it is free |
|---|---|
| `*_windows.go`, `*_windows_test.go` | never compiled on darwin |
| `scripts/` | no importer at all |
| `winfsp/` | only `serve.go`'s Windows branch |
| `kfs/`, `remotefs/`, `share.go` | the `share` command, removed outright |

```
190,713 → 171,817 lines   (−18,896, 9.9%)
121,101 → 106,380 non-test (−14,721, 12.2%)
```

`go build ./...` green. `go test ./...` fails exactly the packages the baseline
already failed, plus one flaky special-file test that passes in isolation.

**Half (60k lines) is unreachable by deletion.** The only way there is to replace
the in-process git implementation (24,613 lines) with the `git` CLI — a rewrite
of `checkout`'s git integration, not a deletion. That is a product decision, not
an optimization.

---

## 3. Turn every bug we've ever fixed into a property test

183 `fix` commits in the upstream history, classified by the invariant they encode:

| category | count |
|---|---|
| platform quirk (windows/macos/nfs/smb/fuse) | 64 (35%) |
| path / name rules | 22 |
| lifetime / staleness | 16 |
| identity / handles | 9 |
| ordering / atomicity / locking | 8 |
| git parity (byte-identical) | 6 |
| error mapping / errno | 6 |
| retry / idempotence | 6 |
| bounds / limits | 4 |
| encoding / unicode / case | 4 |

**35% of all fixes are platform compatibility.** That is the strongest argument
for a Linux-only target: it removes a third of the historical bug surface.

Built so far:

- `git/ignore_diff_test.go` — differential fuzzer against real
  `git check-ignore`. 5,400 random `.gitignore` lines, **zero divergence**: the
  ten ignore fixes in the history have converged.
- `checkout/property_test.go` — P1/P2/P3, below.

---

## 4. Find implicit invariants, prove them or find counterexamples

### Counterexample found and fixed

`git/internal/merge` claims "byte for byte as git writes them". Its own
differential test disagreed on **5,203 of 12,900 random merges**.

Root cause (`merge.go`): git writes `<<<<<<< ` and `>>>>>>> ` with a space even
when the label is empty (`-L ""`); only `=======` has none. ovnfs dropped the
space.

After the fix: 12,900 / 12,900 merges, 336 edge cases and the large-input corpus
all match git.

### Invariants now tested (P1–P3)

`checkout/property_test.go` states and checks the three claims the product rests
on, over randomly generated trees:

| | claim | status |
|---|---|---|
| **P1 transparency** | a fresh checkout presents exactly its source tree | holds, 200 rounds |
| **P2 isolation** | writes in a checkout never change the source | holds, 200 rounds |
| **P3 convergence** | apply lands exactly the checkout's difference | holds, 200 rounds |

Trees include nested directories, unicode / spaced / dashed names, executable
modes, empty files, symlinks, and blobs past the store's 1 MB small-file
boundary.

### Counterexamples found but not fixed

- **3 of the 4 red packages are lying tests**, not bugs:
  - `config`: Apple's git reads `/Library/Developer/CommandLineTools/usr/share/git-core/gitconfig`
    with scope `unknown` even when `GIT_CONFIG_SYSTEM` is set; the `system`
    subtest deletes `GIT_CONFIG_NOSYSTEM` and so leaks the host config.
  - `repo`: `ErrInvalidGitfile` is deliberate (commit `fd79425`); `checkDiscover`
    still expects `ErrNotRepository`.
  - `rev` / `MergeBase`: `MergeBases` matches `git merge-base --all` exactly; only
    the single-base tie-break differs, which git leaves implementation-defined.
- **2 real date bugs** in `git/internal/rev`: `ParseDate("today")` returns
  midnight where git returns *now*; and a `noon`/`tea` plus a relative day word
  (`noon yesterday`) lands one day late. git's approxidate is order-sensitive
  (`noon last friday` ≠ `last friday noon`), so the fix needs a token-flow
  rewrite, not a patch.
