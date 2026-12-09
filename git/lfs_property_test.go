package git

// Properties of LFS pointer detection and filter-command recognition (fix
// 81c8731: LFS objects compared as pointers, and git-lfs followed even when
// it is spelled through a path or `git lfs`). String is git-lfs's canonical
// clean output; ParseLFSPointer must invert it, and only that exact grammar
// may count as a pointer. Fixed seeds keep counterexamples reproducible.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func lpOID(rng *rand.Rand) string {
	const hex = "0123456789abcdef"
	var b strings.Builder
	for i := 0; i < 64; i++ {
		b.WriteByte(hex[rng.Intn(len(hex))])
	}
	return b.String()
}

func TestLFSPointerCanonicalRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3151))
	for i := 0; i < 2000; i++ {
		p := LFSPointer{OID: lpOID(rng), Size: int64(rng.Int63n(1 << 40))}
		text := p.String()
		got, ok := ParseLFSPointer([]byte(text))
		if !ok || got != p {
			t.Fatalf("case %d: round trip %+v -> %+v, %v", i, p, got, ok)
		}
		if got, ok := ParseLFSPointer([]byte(strings.ReplaceAll(text, "\n", "\r\n"))); !ok || got != p {
			t.Fatalf("case %d: CRLF pointer rejected", i)
		}
		if got, ok := ParseLFSPointer([]byte(" \n" + text + "\n \n")); !ok || got != p {
			t.Fatalf("case %d: whitespace-padded pointer rejected", i)
		}
		// Any reordering of the three lines is content, not a pointer.
		lines := strings.Split(strings.TrimSpace(text), "\n")
		for a := range lines {
			for b := range lines {
				if a >= b {
					continue
				}
				swapped := append([]string{}, lines...)
				swapped[a], swapped[b] = swapped[b], swapped[a]
				if _, ok := ParseLFSPointer([]byte(strings.Join(swapped, "\n"))); ok {
					t.Fatalf("case %d: reordered pointer accepted: %v", i, swapped)
				}
			}
		}
		// Uppercase hexadecimal is not the lowercase form git-lfs writes.
		upper := strings.Replace(text, p.OID, strings.ToUpper(p.OID), 1)
		if _, ok := ParseLFSPointer([]byte(upper)); ok {
			t.Fatalf("case %d: uppercase oid accepted", i)
		}
		if _, ok := ParseLFSPointer([]byte(strings.Replace(text, "size ", "size -", 1))); ok {
			t.Fatalf("case %d: negative size accepted", i)
		}
		if _, ok := ParseLFSPointer([]byte(text + "ext-0-foo bar\n")); ok {
			t.Fatalf("case %d: extension line accepted", i)
		}
		if _, ok := ParseLFSPointer(make([]byte, LFSPointerLimit)); ok {
			t.Fatalf("case %d: oversized blob accepted", i)
		}
	}
}

func TestRunsGitLFSSkipFlagLaw(t *testing.T) {
	rng := rand.New(rand.NewSource(3157))
	commands := []string{"git-lfs", "git-lfs.exe", "/usr/bin/git-lfs", "/opt/bin/git-lfs.exe", "git lfs"}
	skips := []string{"-s", "--skip", "--skip=true", "-s=true", "--skip=1"}
	notSkips := []string{"--skip=false", "-s=false", "--skip=0"}
	for i := 0; i < 1500; i++ {
		cmd := commands[rng.Intn(len(commands))]
		smudge := cmd + " smudge"
		if !runsGitLFS(smudge, "smudge") {
			t.Fatalf("case %d: %q not recognized as git-lfs smudge", i, smudge)
		}
		skip := skips[rng.Intn(len(skips))]
		if runsGitLFS(smudge+" "+skip, "smudge") {
			t.Fatalf("case %d: skip flag %q ignored", i, skip)
		}
		ok := notSkips[rng.Intn(len(notSkips))]
		if !runsGitLFS(smudge+" "+ok, "smudge") {
			t.Fatalf("case %d: non-skip %q treated as skip", i, ok)
		}
		// After "--" git-lfs sees a file name, not an option.
		if !runsGitLFS(smudge+" -- "+skip, "smudge") {
			t.Fatalf("case %d: option after -- treated as skip", i)
		}
		if runsGitLFS(smudge, "clean") {
			t.Fatalf("case %d: smudge accepted for clean", i)
		}
	}
	_ = fmt.Sprint
}
