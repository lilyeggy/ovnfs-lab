package checkout

import (
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sourcePropRead is the part of billy.File reads use.
type sourcePropRead interface {
	io.Reader
	io.ReaderAt
	io.Seeker
	io.Closer
}

// sourcePropContent returns deterministic multi-line content.
func sourcePropContent(rng *rand.Rand) string {
	var b strings.Builder
	for line := 0; line < 1+rng.Intn(4); line++ {
		if line > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.Repeat(string(rune('a'+rng.Intn(6))), 1+rng.Intn(8)))
	}
	return b.String() + "\n"
}

// sourcePropMutate changes the source file after the checkout opened it, using
// both in-place changes (which alter the open inode) and path aliases (which
// leave it pointing at the captured inode).
func sourcePropMutate(t *testing.T, rng *rand.Rand, path, content string) {
	t.Helper()
	switch rng.Intn(6) {
	case 0:
		if err := os.Truncate(path, 0); err != nil {
			t.Fatal(err)
		}
	case 1:
		if err := os.WriteFile(path, []byte("short"), 0o644); err != nil {
			t.Fatal(err)
		}
	case 2:
		if err := os.WriteFile(path, []byte(content+strings.Repeat("longer", 3)), 0o644); err != nil {
			t.Fatal(err)
		}
	case 3:
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("appended"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	case 4:
		replacement := path + ".new"
		if err := os.WriteFile(replacement, []byte("replacement"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(replacement, path); err != nil {
			t.Fatal(err)
		}
	case 5:
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("recreated"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSourceReadsFallBackToCapturedContent checks that a checkout file opened
// while its source still matched the capture keeps serving the captured bytes
// after the source is truncated, rewritten or replaced through another name. A
// read that paired the old attributes with the new inode would return the
// wrong bytes or an early EOF.
func TestSourceReadsFallBackToCapturedContent(t *testing.T) {
	f := newFixture(t)
	rng := rand.New(rand.NewSource(0xcc3a3ae))
	const cases = 24
	for c := range cases {
		t.Run(fmt.Sprintf("case%d", c), func(t *testing.T) {
			name := fmt.Sprintf("reads%d", c)
			content := sourcePropContent(rng)
			path := filepath.Join("src", fmt.Sprintf("f%d.txt", c))
			dir := folder(t, map[string]string{filepath.ToSlash(path): content})
			f.newCheckout(dir, name)
			var s Session
			if err := f.reg.Enter(name, &s); err != nil {
				t.Fatal(err)
			}
			defer s.Done()
			handles := make([]sourcePropRead, 1+rng.Intn(3))
			for i := range handles {
				file, err := s.FS.Open(filepath.ToSlash(path))
				if err != nil {
					t.Fatal(err)
				}
				handles[i] = file
				defer file.Close()
			}
			sourcePropMutate(t, rng, filepath.Join(dir, path), content)
			for i, h := range handles {
				switch rng.Intn(4) {
				case 0:
					data, err := io.ReadAll(h)
					if err != nil || string(data) != content {
						t.Fatalf("case %d handle %d: read after source change = %q, %v; want captured %q", c, i, data, err, content)
					}
				case 1:
					size := 1 + rng.Intn(5)
					var got strings.Builder
					buf := make([]byte, size)
					for {
						n, err := h.Read(buf)
						got.Write(buf[:n])
						if err == io.EOF {
							break
						}
						if err != nil {
							t.Fatalf("case %d handle %d: chunked read: %v", c, i, err)
						}
					}
					if got.String() != content {
						t.Fatalf("case %d handle %d: chunked read after source change = %q; want captured %q", c, i, got.String(), content)
					}
				case 2:
					off := rng.Intn(len(content) + 1)
					if _, err := h.Seek(int64(off), io.SeekStart); err != nil {
						t.Fatal(err)
					}
					data, err := io.ReadAll(h)
					if err != nil || string(data) != content[off:] {
						t.Fatalf("case %d handle %d: read from %d after source change = %q, %v; want %q", c, i, off, data, err, content[off:])
					}
				case 3:
					off := rng.Intn(len(content))
					n := 1 + rng.Intn(len(content)-off)
					buf := make([]byte, n)
					got, err := h.ReadAt(buf, int64(off))
					if err != nil && err != io.EOF {
						t.Fatalf("case %d handle %d: ReadAt: %v", c, i, err)
					}
					if string(buf[:got]) != content[off:off+n] || got != n {
						t.Fatalf("case %d handle %d: ReadAt(%d, %d) = %q, %v; want %q", c, i, off, n, buf[:got], err, content[off:off+n])
					}
				}
			}
		})
	}
}
