package checkout

// Benchmarks for Apply and Land with many changed files. The dry-run forms
// measure the merge path (snapshot, Flatten, compare, text merge) without the
// per-file writes, so a CPU profile shows whether it is compute- or
// syscall-bound; the writing form measures the whole path.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
	"github.com/stencil-hq/ovnfs/overlay"
)

const benchBody = "one\ntwo\nthree\nfour\nfive\n"

func benchRegistry(b *testing.B) *Registry {
	b.Helper()
	reg, err := Open(Config{
		State: b.TempDir(), Mount: b.TempDir(),
		Memory: overlay.NewMemory(64<<20, 1<<20, 0), BlobCache: 64 << 20,
	})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { reg.Close() })
	return reg
}

// benchFolder writes n files below dir and returns their slash paths.
func benchFolder(b *testing.B, dir string, n int) []string {
	b.Helper()
	perDir := min(n, 100)
	dirs := (n + perDir - 1) / perDir
	paths := make([]string, 0, n)
	for d := range dirs {
		sub := filepath.Join(dir, fmt.Sprintf("pkg%03d", d))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			b.Fatal(err)
		}
		for f := range perDir {
			if len(paths) == n {
				break
			}
			p := fmt.Sprintf("pkg%03d/f%04d.go", d, f)
			if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(p)), []byte(benchBody), 0o644); err != nil {
				b.Fatal(err)
			}
			paths = append(paths, p)
		}
	}
	return paths
}

func benchPut(b *testing.B, reg *Registry, co, p, data string) {
	b.Helper()
	var s Session
	if err := reg.Enter(co, &s); err != nil {
		b.Fatal(err)
	}
	defer s.Done()
	if err := s.FS.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		b.Fatal(err)
	}
	f, err := s.FS.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		b.Fatal(err)
	}
	if err := f.Close(); err != nil {
		b.Fatal(err)
	}
}

// benchAwaitCaches waits until the checkout's capture is complete, so folder
// edits made next count as after the capture.
func benchAwaitCaches(b *testing.B, reg *Registry, co string) {
	b.Helper()
	reg.mu.RLock()
	h := reg.checkouts[co]
	reg.mu.RUnlock()
	if h != nil && h.caches != nil {
		h.caches.Wait()
	}
}

// BenchmarkApplyDryRunMerge merges n files changed on both sides (different
// lines) and writes nothing, isolating the CPU cost of the merge path. At 10k
// files one run took 3.12 s, 543 MB and 2.42M allocations, 96% of it in
// syscalls: the path is I/O-bound, not CPU-bound.
func BenchmarkApplyDryRunMerge(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprintf("files=%d", n), func(b *testing.B) {
			src := b.TempDir()
			paths := benchFolder(b, src, n)
			reg := benchRegistry(b)
			ctx := context.Background()
			if _, err := reg.New(ctx, api.NewArgs{Dir: src, Name: "c"}); err != nil {
				b.Fatal(err)
			}
			benchAwaitCaches(b, reg, "c")
			const theirs = "one\ntwo\nthree\nfour\nCHECKOUT\n"
			for _, p := range paths {
				// The folder's own uncommitted edit, outside the capture.
				host := filepath.Join(src, filepath.FromSlash(p))
				if err := os.WriteFile(host, []byte("one\nFOLDER\nthree\nfour\nfive\n"), 0o644); err != nil {
					b.Fatal(err)
				}
				benchPut(b, reg, "c", p, theirs)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				reply, err := reg.Apply(ctx, api.ApplyArgs{Checkout: "c", DryRun: true})
				if err != nil || len(reply.Merged) != n || len(reply.Conflicts) != 0 {
					b.Fatalf("apply: %d merged, %d conflicts, %v", len(reply.Merged), len(reply.Conflicts), err)
				}
			}
		})
	}
}

// BenchmarkApplyDryRunAtomic is the same merge through the atomic two-pass
// path, which also clones the folder bases for its probe.
func BenchmarkApplyDryRunAtomic(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprintf("files=%d", n), func(b *testing.B) {
			src := b.TempDir()
			paths := benchFolder(b, src, n)
			reg := benchRegistry(b)
			ctx := context.Background()
			if _, err := reg.New(ctx, api.NewArgs{Dir: src, Name: "c"}); err != nil {
				b.Fatal(err)
			}
			benchAwaitCaches(b, reg, "c")
			const theirs = "one\ntwo\nthree\nfour\nCHECKOUT\n"
			for _, p := range paths {
				host := filepath.Join(src, filepath.FromSlash(p))
				if err := os.WriteFile(host, []byte("one\nFOLDER\nthree\nfour\nfive\n"), 0o644); err != nil {
					b.Fatal(err)
				}
				benchPut(b, reg, "c", p, theirs)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				reply, err := reg.Apply(ctx, api.ApplyArgs{Checkout: "c", DryRun: true, Atomic: true})
				if err != nil || len(reply.Merged) != n || len(reply.Conflicts) != 0 {
					b.Fatalf("apply: %d merged, %d conflicts, %v", len(reply.Merged), len(reply.Conflicts), err)
				}
			}
		})
	}
}

// BenchmarkApplyAdditions writes n new checkout files into the folder. Each
// iteration opens a fresh checkout and the per-iteration setup (opening it,
// adding the files and removing them again) runs outside the timer: an apply
// records the merge bases of what it took, so a later apply of the same
// checkout would find the folder already holding it.
func BenchmarkApplyAdditions(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprintf("files=%d", n), func(b *testing.B) {
			src := b.TempDir()
			benchFolder(b, src, 1)
			reg := benchRegistry(b)
			ctx := context.Background()
			paths := make([]string, 0, n)
			for d := 0; len(paths) < n; d++ {
				for f := 0; f < 100 && len(paths) < n; f++ {
					paths = append(paths, fmt.Sprintf("new%03d/f%04d.go", d, f))
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				co := fmt.Sprintf("c%d", i)
				b.StopTimer()
				if _, err := reg.New(ctx, api.NewArgs{Dir: src, Name: co}); err != nil {
					b.Fatal(err)
				}
				benchAwaitCaches(b, reg, co)
				for _, p := range paths {
					benchPut(b, reg, co, p, "package new\n")
				}
				b.StartTimer()
				reply, err := reg.Apply(ctx, api.ApplyArgs{Checkout: co})
				if err != nil || len(reply.Applied) != n || len(reply.Conflicts) != 0 {
					b.Fatalf("apply: %d applied, %d conflicts, %v", len(reply.Applied), len(reply.Conflicts), err)
				}
				b.StopTimer()
				for _, p := range paths {
					if err := os.Remove(filepath.Join(src, filepath.FromSlash(p))); err != nil {
						b.Fatal(err)
					}
				}
				if err := reg.Rm(ctx, api.RmArgs{Checkout: co}); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
		})
	}
}

// benchGit runs git for benchmark fixtures with the tests' isolated config.
func benchGit(b *testing.B, dir string, args ...string) string {
	b.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		b.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// BenchmarkLandDryRunMerge lands n committed checkout changes onto a folder
// that edited the same files on different lines, writes nothing and leaves
// the branch alone, isolating the cost of the land plan and merge.
func BenchmarkLandDryRunMerge(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprintf("files=%d", n), func(b *testing.B) {
			src := b.TempDir()
			paths := benchFolder(b, src, n)
			benchGit(b, src, "init", "-q", "-b", "main")
			benchGit(b, src, "config", "user.email", "t@t")
			benchGit(b, src, "config", "user.name", "t")
			benchGit(b, src, "add", "--all")
			benchGit(b, src, "commit", "-qm", "initial")
			reg := benchRegistry(b)
			ctx := context.Background()
			if _, err := reg.New(ctx, api.NewArgs{Dir: src, Name: "c", Rev: "HEAD"}); err != nil {
				b.Fatal(err)
			}
			benchAwaitCaches(b, reg, "c")
			// The folder's own edits, and the checkout's committed ones.
			work := b.TempDir()
			for _, p := range paths {
				if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(p)), []byte("one\nFOLDER\nthree\nfour\nfive\n"), 0o644); err != nil {
					b.Fatal(err)
				}
				name := filepath.Join(work, filepath.FromSlash(p))
				if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
					b.Fatal(err)
				}
				if err := os.WriteFile(name, []byte("one\ntwo\nthree\nfour\nCHECKOUT\n"), 0o644); err != nil {
					b.Fatal(err)
				}
				benchPut(b, reg, "c", p, "one\ntwo\nthree\nfour\nCHECKOUT\n")
			}
			reg.mu.RLock()
			gitdir := reg.gitdirPath(reg.checkouts["c"].meta.dir())
			reg.mu.RUnlock()
			benchGit(b, work, "--git-dir", gitdir, "--work-tree", work, "add", "-A")
			benchGit(b, work, "--git-dir", gitdir, "--work-tree", work, "commit", "-qm", "changes")
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				reply, err := reg.Land(ctx, api.LandArgs{Checkout: "c", DryRun: true, SkipDirty: true})
				if err != nil || len(reply.Merged) != n || len(reply.Conflicts) != 0 {
					b.Fatalf("land: %d merged, %d conflicts, %v", len(reply.Merged), len(reply.Conflicts), err)
				}
			}
		})
	}
}
