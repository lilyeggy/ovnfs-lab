package kfs

// Fuzz the pure wire codecs against their own encoders. Laws:
//   - decode never panics, whatever the bytes (short, huge lengths, garbage);
//   - a short buffer is an error and leaves no partial value to trust;
//   - if decode accepts b, re-encoding the value and decoding it again yields
//     the same fields, and re-encoding is idempotent;
//   - a decoded Dirent consumed exactly one padded entry and its name length
//     matches the header.
//
// These complement the exhaustive errno/status tables with adversarial wire
// input; they do not prove the codecs for all byte strings, they fuzz them.

import (
	"bytes"
	"testing"
)

func FuzzReqRoundTrip(f *testing.F) {
	for _, r := range []Req{{}, {Op: OpLookup, UID: 1000, GID: 1000, ID: 42}, {Op: OpHello, ID: ^uint64(0)}} {
		f.Add(r.append(nil))
	}
	f.Add([]byte{})
	f.Add(make([]byte, ReqSize-1))
	f.Add(bytes.Repeat([]byte{0xff}, ReqSize))
	f.Fuzz(func(t *testing.T, b []byte) {
		var r Req
		err := r.decode(b)
		if len(b) < ReqSize {
			if err == nil {
				t.Fatalf("decode(%d bytes) accepted a short request", len(b))
			}
			return
		}
		if err != nil {
			t.Fatalf("decode(%d bytes) = %v", len(b), err)
		}
		enc := r.append(nil)
		if len(enc) != ReqSize {
			t.Fatalf("encoded request is %d bytes, want %d", len(enc), ReqSize)
		}
		var again Req
		if err := again.decode(enc); err != nil || again != r {
			t.Fatalf("round trip %+v -> %+v, %v", r, again, err)
		}
		enc2 := again.append(nil)
		if !bytes.Equal(enc, enc2) {
			t.Fatalf("request encoding not idempotent: %x -> %x", enc, enc2)
		}
	})
}

func FuzzAttrRoundTrip(f *testing.F) {
	for _, a := range []Attr{{}, {ID: 42, Size: 1 << 20, Mode: 0o100644, Nlink: 1}, {Mode: ^uint32(0)}} {
		f.Add(a.append(nil))
	}
	f.Add([]byte{})
	f.Add(make([]byte, AttrSize-1))
	f.Add(bytes.Repeat([]byte{0xff}, AttrSize))
	f.Fuzz(func(t *testing.T, b []byte) {
		var a Attr
		err := a.decode(b)
		if len(b) < AttrSize {
			if err == nil {
				t.Fatalf("decode(%d bytes) accepted a short attribute", len(b))
			}
			return
		}
		if err != nil {
			t.Fatalf("decode(%d bytes) = %v", len(b), err)
		}
		enc := a.append(nil)
		if len(enc) != AttrSize {
			t.Fatalf("encoded attribute is %d bytes, want %d", len(enc), AttrSize)
		}
		var again Attr
		if err := again.decode(enc); err != nil || again != a {
			t.Fatalf("round trip %+v -> %+v, %v", a, again, err)
		}
		if !bytes.Equal(enc, again.append(nil)) {
			t.Fatalf("attribute encoding not idempotent")
		}
	})
}

func FuzzDirentRoundTrip(f *testing.F) {
	for _, d := range []Dirent{
		{},
		{Attr: Attr{ID: 7, Size: 42, Mode: 0o100644}, Name: "some-file-name.go"},
		{Name: string(bytes.Repeat([]byte{'n'}, NameMax))},
	} {
		f.Add(d.append(nil))
	}
	f.Add([]byte{})
	f.Add(make([]byte, DirentHeader-1))
	f.Add(bytes.Repeat([]byte{0xff}, DirentHeader+8))
	f.Fuzz(func(t *testing.T, b []byte) {
		var d Dirent
		n, err := d.decode(b)
		if len(b) < DirentHeader {
			if err == nil {
				t.Fatalf("decode(%d bytes) accepted a short entry", len(b))
			}
			return
		}
		if err != nil {
			// The header may name more bytes than the buffer holds.
			return
		}
		if n%direntAlignment != 0 || n < len(d.Name)+DirentHeader || n > len(b) {
			t.Fatalf("decoded entry consumed %d bytes for name %d of %d", n, len(d.Name), len(b))
		}
		enc := d.append(nil)
		if len(enc) != n {
			t.Fatalf("re-encoded entry is %d bytes, decoded took %d", len(enc), n)
		}
		var again Dirent
		n2, err := again.decode(enc)
		if err != nil || n2 != n || again.Attr != d.Attr || again.Name != d.Name {
			t.Fatalf("round trip %+v -> %+v (took %d/%d), %v", d, again, n, n2, err)
		}
		if !bytes.Equal(enc, again.append(nil)) {
			t.Fatalf("dirent encoding not idempotent")
		}
	})
}

const direntAlignment = 8
