# Machine-checked identity proofs

`identities.py` encodes ovnfs's identity and file-id arithmetic in Z3 and asks
the solver for a counterexample to each law. `unsat` means the law holds for
every input in the model; `sat` prints the counterexample. It proves:

| law | why it matters |
|---|---|
| `New` injective | two entries never share an identity |
| `New` round-trip | `Space()`/`Value()` recover what `New` packed |
| valid ID width | a valid identity is nonzero and fits 41 bits |
| `Named` range | named folder files stay in the Capture space above node numbers |
| `NTFSRecord` idempotent | re-reading an NTFS reference does not change its record |
| `NTFSRecord` width / injective | the 48-bit record number keeps every bit |
| `fileID` round-trip / injective | `splitFileID` inverts `fileID`; one id names one entry |
| `fileID` below 2^53 | ids stay exactly representable in JavaScript runtimes |
| live ids avoid reserved ids | a live slot never produces the root/marker ids |
| slot range contiguous | `slotIDs` names exactly a slot's first and last id |
| bit budget | 12 slot bits + 41 identity bits = 53 |

Run:

```sh
python3 -m pip install --user z3-solver
python3 proofs/identities.py
```

Result on 2026-12-09: **14/14 proved, 0 counterexamples**.

## What this is not

This is a proof of the arithmetic encodings, not a refinement proof of the Go
program. It does not model the filesystem, the overlay, protocol state
machines, or concurrency. Those are covered by the property, exhaustive and
fuzz suites documented in `EXPERIMENTS.md`; the distinction is stated there.
The solver proves the model, and the model is kept line-for-line close to
`internal/ident/ident.go` and `export/ids.go` so that a divergence is a visible
edit, not a hidden assumption.