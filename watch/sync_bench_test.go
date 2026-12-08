package watch

import (
	"testing"
)

// BenchmarkSync measures the barrier that every checkout create pays for: it
// writes a marker into the watched tree and waits for FSEvents to deliver it.
func BenchmarkSync(b *testing.B) {
	w, err := New(func([]Change) {})
	if err != nil {
		b.Fatal(err)
	}
	defer w.Close()
	dir := b.TempDir()
	if err := w.Add(dir); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		if err := w.Sync(); err != nil {
			b.Fatal(err)
		}
	}
}
