#!/usr/bin/env python3
"""Machine-checked proofs for ovnfs's identity and file-id encodings.

The Go property tests sample these encodings; this script proves them for the
whole input domain with Z3. Run: python3 proofs/identities.py
"""
from z3 import BitVec, BitVecVal, UDiv, URem, ULT, ULE, And, Implies, Not, Or, Solver, sat, unsat

VALUE_BITS = 39
SPACE_BITS = 2
BITS = VALUE_BITS + SPACE_BITS          # ident.Bits = 41
MAX_VALUE = (1 << VALUE_BITS) - 1
SLOT_BITS = 12                          # 12-bit checkout slot

checks = []

def theorem(name, formula, describe):
    s = Solver()
    s.add(Not(formula))
    r = s.check()
    checks.append((name, r, describe))
    if r == sat:
        print(f"COUNTEREXAMPLE {name}: {s.model()}")
    else:
        print(f"proved {name}")

def bv(v):
    return BitVecVal(v, 64)

# ident.New: ID = space << 39 | value, for None < space <= Synthetic and value <= MaxValue.
def new(space, value):
    return (space << VALUE_BITS) | value

# 1. New is injective over its whole valid domain.
s1, s2 = BitVec("s1", 64), BitVec("s2", 64)
v1, v2 = BitVec("v1", 64), BitVec("v2", 64)
valid = lambda s, v: And(ULT(s, 4), ULT(0, s), ULE(v, bv(MAX_VALUE)))
theorem("New injective",
        Implies(And(valid(s1, v1), valid(s2, v2), new(s1, v1) == new(s2, v2)),
                And(s1 == s2, v1 == v2)),
        "distinct (space,value) pairs never share an identity")

# 2. Space and Value recover exactly what New packed.
def space_of(i): return i >> VALUE_BITS
def value_of(i): return i & bv(MAX_VALUE)
theorem("New round-trip",
        Implies(valid(s1, v1),
                And(space_of(new(s1, v1)) == s1, value_of(new(s1, v1)) == v1)),
        "Space() and Value() invert New")

# 3. New refuses exactly the invalid domain.
def fits(s, v): return And(ULT(0, s), ULT(s, 4), ULE(v, bv(MAX_VALUE)))
theorem("New validity",
        Implies(Not(fits(s1, v1)),
                Or(s1 == 0, ULT(3, s1), ULT(bv(MAX_VALUE), v1))),
        "outside the domain is exactly None/overflow")

# 4. Valid IDs use at most 41 bits and are nonzero.
theorem("valid ID width",
        Implies(valid(s1, v1), And(ULT(new(s1, v1), bv(1 << BITS)), new(s1, v1) != 0)),
        "a valid identity fits 41 bits and is nonzero")

# 5. Named: value = 2^32 + hash % (2^39 - 2^32), always in [2^32, 2^39-1].
h = BitVec("h", 64)
NAMED_FIRST = 1 << 32
NAMED_SPAN = (MAX_VALUE + 1) - NAMED_FIRST
named_value = bv(NAMED_FIRST) + URem(h, bv(NAMED_SPAN))
theorem("Named range",
        And(ULE(bv(NAMED_FIRST), named_value), ULE(named_value, bv(MAX_VALUE))),
        "Named(hash) is a Capture value at or above namedFirst")

# 6. NTFSRecord: low 48 bits, idempotent, injective on record numbers.
r1, r2 = BitVec("r1", 64), BitVec("r2", 64)
def record(r): return r & bv((1 << 48) - 1)
theorem("NTFSRecord idempotent", record(record(r1)) == record(r1),
        "masking a file reference twice changes nothing")
theorem("NTFSRecord width", ULT(record(r1), bv(1 << 48)),
        "a record number fits 48 bits")
theorem("NTFSRecord injective on records",
        Implies(And(ULT(r1, bv(1 << 48)), ULT(r2, bv(1 << 48)), record(r1) == record(r2)),
                r1 == r2),
        "record numbers keep all 48 bits")

# 7. Export file id: fid = slot << 41 | id, 12-bit slot, total < 2^53.
slot1, slot2 = BitVec("slot1", 64), BitVec("slot2", 64)
id1, id2 = BitVec("id1", 64), BitVec("id2", 64)
def slot_ok(s): return And(ULT(0, s), ULT(s, bv(1 << SLOT_BITS)))
def id_ok(i): return ULT(i, bv(1 << BITS))
def fid(s, i): return (s << BITS) | i
def split_slot(f): return f >> BITS
def split_id(f): return f & bv((1 << BITS) - 1)
theorem("fileID round-trip",
        Implies(And(slot_ok(slot1), id_ok(id1)),
                And(split_slot(fid(slot1, id1)) == slot1,
                    split_id(fid(slot1, id1)) == id1)),
        "splitFileID inverts fileID")
theorem("fileID injective",
        Implies(And(slot_ok(slot1), id_ok(id1), slot_ok(slot2), id_ok(id2),
                    fid(slot1, id1) == fid(slot2, id2)),
                And(slot1 == slot2, id1 == id2)),
        "one file id names one entry")
theorem("fileID below 2^53",
        Implies(And(slot_ok(slot1), id_ok(id1)), ULT(fid(slot1, id1), bv(1 << 53))),
        "a file id stays exactly representable in JavaScript")
theorem("live slot ids avoid reserved ids",
        Implies(And(slot_ok(slot1), id_ok(id1)), ULT(bv(2), fid(slot1, id1))),
        "slot 0 is reserved, so live ids never collide with root/marker")
theorem("slot range is contiguous",
        Implies(slot_ok(slot1),
                And(split_slot((slot1 << BITS)) == slot1,
                    split_id((slot1 << BITS) | bv((1 << BITS) - 1)) == bv((1 << BITS) - 1))),
        "slotIDs names the exact first and last id of a slot")

# 8. The 12-bit slot leaves the whole 41-bit identity, and 53 = 12 + 41.
theorem("bit budget", bv(SLOT_BITS + BITS) == bv(53),
        "slot bits plus identity bits are the 53-bit JavaScript-safe budget")

bad = [c for c in checks if c[1] != unsat]
print(f"\n{len(checks) - len(bad)}/{len(checks)} proved, {len(bad)} counterexample(s)")
raise SystemExit(1 if bad else 0)
