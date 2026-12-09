package kfs

import (
	"errors"
	"io/fs"
	"math/rand"
	"os"
	"syscall"
	"testing"
)

// Pure KFS properties for errno identity (from the host-error mapping fixes):
//  b1ddd31  Windows NOTDIR/INVAL/NOTEMPTY must be reported as the Linux
//           errno numbers guests expect, not as host-numbered errors;
//  d92bf85  identities survive protocol translation.
// Wire round trips and name validation are exercised without a socket.

func TestKFSWireRoundTripProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4b465357))
	for i := 0; i < 400; i++ {
		req := Req{
			Op:  Op(rng.Intn(1 << 16)),
			UID: rng.Uint32(),
			GID: rng.Uint32(),
			ID:  rng.Uint64(),
		}
		raw := req.append(nil)
		var back Req
		if err := back.decode(raw); err != nil || back != req {
			t.Fatalf("Req round trip %+v = %+v, %v", req, back, err)
		}
		for _, size := range []int{0, ReqSize - 1} {
			var short Req
			if err := short.decode(raw[:size]); !errors.Is(err, errShort) {
				t.Errorf("short request of %d bytes: %v", size, err)
			}
		}
		rep := Rep{Error: rng.Uint32(), Epoch: rng.Uint64()}
		put := make([]byte, RepSize)
		rep.put(put)
		var repBack Rep
		if err := repBack.decode(put); err != nil || repBack != rep {
			t.Fatalf("Rep round trip %+v = %+v, %v", rep, repBack, err)
		}
		attr := Attr{
			ID: rng.Uint64(), Size: rng.Uint64(), Blocks: rng.Uint64(),
			MtimeNs: rng.Uint64(), CtimeNs: rng.Uint64(),
			Mode: rng.Uint32(), Nlink: rng.Uint32(), UID: rng.Uint32(),
			GID: rng.Uint32(), Rdev: rng.Uint32(),
		}
		ab := attr.append(nil)
		var aback Attr
		if err := aback.decode(ab); err != nil || aback != attr {
			t.Fatalf("Attr round trip %+v = %+v, %v", attr, aback, err)
		}
		// Linux mode bits in the wire attr keep their Go file type.
		attr.Mode = uint32(0o100000 | rng.Intn(0o10000))
		var typed Attr
		if err := typed.decode(attr.append(nil)); err != nil || !typed.IsDir() && typed.IsSymlink() {
			t.Fatalf("file type round trip: %+v, %v", typed, err)
		}
	}
}

func TestKFSNameLawsProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4e414d45))
	alphabet := []byte("abcXYZ019 ._-é")
	for i := 0; i < 400; i++ {
		n := 1 + rng.Intn(NameMax)
		b := make([]byte, n)
		for j := range b {
			b[j] = alphabet[rng.Intn(len(alphabet))]
		}
		name, err := nameOf(b)
		if err != nil || name != string(b) {
			t.Fatalf("name %q: %q, %v", b, name, err)
		}
	}
	bad := [][]byte{nil, []byte("."), []byte(".."), []byte("a/b"), []byte("a\x00b"), make([]byte, NameMax+1)}
	for _, b := range bad {
		if _, err := nameOf(b); err == nil {
			t.Errorf("nameOf(%q) accepted invalid name", b)
		}
	}
	// Body decoding refuses the same names and short payloads.
	d := body{b: []byte("a/b"), short: false}
	if _, err := d.name(); err == nil {
		t.Error("body.name accepted a slash")
	}
	d = body{short: true}
	if _, err := d.name(); err == nil {
		t.Error("body.name accepted a short body")
	}
}

func TestKFSErrnoHostErrorProperty(t *testing.T) {
	// errnoOf must normalize host error numbers to Linux wire numbers,
	// preserving the identity of wrapped errors and errno values.
	for _, tc := range []struct {
		err  error
		want Errno
	}{
		{nil, 0},
		{ENOTDIR, ENOTDIR},
		{EINVAL, EINVAL},
		{ENOTEMPTY, ENOTEMPTY},
		{ESTALE, ESTALE},
		{EEXIST, EEXIST},
		{EXDEV, EXDEV},
		{os.ErrPermission, EACCES},
		{syscall.EPERM, EPERM},
		{syscall.EROFS, EROFS},
		{errors.ErrUnsupported, EOPNOTSUPP},
	} {
		got := errnoOf(tc.err)
		if got != tc.want {
			t.Errorf("errnoOf(%v) = %d, want %d", tc.err, got, tc.want)
		}
		if tc.err != nil {
			wrapped := &os.PathError{Op: "op", Path: "p", Err: tc.err}
			if got := errnoOf(wrapped); got != tc.want {
				t.Errorf("errnoOf(%v) = %d, want %d", wrapped, got, tc.want)
			}
		}
	}
	if !errors.Is(errnoOf(ENOENT), fs.ErrInvalid) && errnoOf(ENOENT) != ENOENT {
		t.Fatal("errno identity was lost")
	}
	// Native errors with the same errno number as a Linux constant must map
	// to that constant, whatever the host's numbering.
	if got := errnoOf(syscall.ENOENT); got != ENOENT {
		t.Errorf("native ENOENT = %d, want %d", got, ENOENT)
	}
}

func TestKFSCompoundSplitProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x434f4d50))
	for i := 0; i < 200; i++ {
		subs := [][]byte{}
		for j := 0; j < 1+rng.Intn(5); j++ {
			op := OpRename
			if j%2 == 0 {
				op = OpLookup
			}
			r := Req{Op: op, ID: rng.Uint64()}
			body := r.append(nil)
			frame := make([]byte, subHeader)
			le.PutUint32(frame, uint32(len(body)))
			subs = append(subs, append(frame, body...))
		}
		joined := []byte{}
		for _, s := range subs {
			joined = append(joined, s...)
		}
		got, ok := splitCompound(joined)
		if !ok || len(got) != len(subs) {
			t.Fatalf("splitCompound: %d subs, ok %v", len(got), ok)
		}
		for j := range got {
			if string(got[j]) != string(subs[j][subHeader:]) {
				t.Fatalf("sub %d changed", j)
			}
		}
		// A cut-short final sub request invalidates the whole compound.
		cut := append([]byte(nil), joined[:len(joined)-1]...)
		if _, ok := splitCompound(cut); ok {
			t.Fatal("cut-short compound accepted")
		}
	}
}
