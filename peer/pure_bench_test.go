package peer

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stencil-hq/ovnfs/internal/search/grep"
	"github.com/stencil-hq/ovnfs/manifest"
	"github.com/stencil-hq/ovnfs/rules"
	"github.com/stencil-hq/ovnfs/store"
)

func benchOffer(n int) Offer {
	files := make([]Entry, n)
	for i := range files {
		files[i] = Entry{
			Path:  "dir/file.go",
			Mode:  store.ModeFile,
			ID:    store.HashBytes("blob", []byte("data")),
			Size:  4,
			Mtime: 1,
		}
	}
	return Offer{
		Node: "node", Source: "host:/src", Name: "app", Tree: store.EmptyTree,
		Lock:  manifest.Lock{Rules: []manifest.LockRule{{Class: rules.Source, Text: "*", Origin: "builtin:1"}}},
		Files: files, Roots: map[string]rules.Class{"": rules.Source},
	}
}

func BenchmarkEncodeOffer(b *testing.B) {
	o := benchOffer(200)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := encodeOffer(o); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeOffer(b *testing.B) {
	payload, err := encodeOffer(benchOffer(200))
	if err != nil {
		b.Fatal(err)
	}
	body, err := checkHello(payload, "bench")
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := decodeOffer(body); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRequestRoundTrip(b *testing.B) {
	reqs := make([]request, 64)
	for i := range reqs {
		reqs[i] = request{tag: uint32(i + 1), id: store.HashBytes("blob", []byte("x")), path: "dir/file.go"}
	}
	frames := encodeRequests(reqs)
	if len(frames) != 1 {
		b.Fatalf("got %d frames", len(frames))
	}
	payload := frames[0][headerSize:]
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := decodeRequests(payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFrame(b *testing.B) {
	parts := [][]byte{[]byte("0123456789"), []byte("abcdefghij"), []byte("longer payload slice")}
	b.SetBytes(int64(len(parts[0]) + len(parts[1]) + len(parts[2]) + headerSize))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		f := frame(frameRequest, parts...)
		if len(f) != headerSize+40 {
			b.Fatal("bad frame")
		}
	}
}

func BenchmarkSearchRoundTrip(b *testing.B) {
	q, err := json.Marshal(grep.Query{Pattern: "hello"})
	if err != nil {
		b.Fatal(err)
	}
	wants := make([]Want, 32)
	for i := range wants {
		wants[i] = Want{ID: store.HashBytes("blob", []byte("x")), Path: "dir/file.go"}
	}
	next := uint32(1)
	frames, _ := encodeSearch(&next, q, wants)
	payload := frames[0][headerSize:]
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, _, err := decodeSearch(bytes.Clone(payload)); err != nil {
			b.Fatal(err)
		}
	}
}
