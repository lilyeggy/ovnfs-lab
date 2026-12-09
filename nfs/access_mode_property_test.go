package nfs

// Property for fix 03d6f3d ("merged mode-aware access replies"): ACCESS on
// both protocols reports the rights the object's mode permits, masked to the
// request, not the request itself. The bounded domain is the 9 permission
// bits crossed with regular file/directory and every 6-bit request; a fixed
// seed samples it, plus a deterministic sweep over the class-boundary modes
// (none, each single class bit, and full).

import (
	"math/rand"
	"os"
	"runtime"
	"testing"
)

func TestAccessModePropertyAcrossProtocols(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("host chmod does not implement Unix permission classes")
	}
	fs := newTestFS(t)
	if err := os.WriteFile(fs.host("file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(fs.host("dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	v3 := v3server(t, fs)
	_, addr := v4serve(t, fs, nil)
	v4 := v4dial(t, addr)

	type accessCase struct {
		dir  bool
		mode os.FileMode
		want uint32
	}
	var cases []accessCase
	for _, mode := range []os.FileMode{0o000, 0o001, 0o002, 0o004, 0o111, 0o222, 0o444, 0o600, 0o601, 0o644, 0o666, 0o700, 0o755, 0o777} {
		for _, dir := range []bool{false, true} {
			cases = append(cases, accessCase{dir: dir, mode: mode, want: access4All})
		}
	}
	rng := rand.New(rand.NewSource(7831))
	for i := 0; i < 48; i++ {
		cases = append(cases, accessCase{
			dir:  rng.Intn(2) == 1,
			mode: os.FileMode(rng.Intn(512)),
			want: uint32(rng.Intn(64)),
		})
	}

	for i, tc := range cases {
		name := "file"
		if tc.dir {
			name = "dir"
		}
		if err := os.Chmod(fs.host(name), tc.mode); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(fs.host(name))
		if err != nil {
			t.Fatal(err)
		}
		supported, granted := accessOf(info, tc.want)
		id := fs.FileID(name)

		st, d := v3.v3call(v3Access, func(e *encoder) { e.fh(id, 0); e.u32(tc.want) })
		if st != stOK {
			t.Fatalf("case %d (%s %04o want %#x): v3 status %d", i, name, tc.mode, tc.want, st)
		}
		if attrs := d.bool(); attrs {
			t.Fatalf("case %d: v3 returned optional attributes", i)
		}
		got3 := d.u32()
		if d.err != nil || len(d.buf) != 0 {
			t.Fatalf("case %d: malformed v3 reply", i)
		}

		r := v4.run(v4PutFH(id), v4Access(tc.want))
		r.skip(op4PutFH)
		d4 := r.next(op4Access, stOK)
		gotSupported, gotGranted := d4.u32(), d4.u32()
		r.end()

		if got3 != gotGranted {
			t.Errorf("case %d (%s %04o want %#x): v3 granted %#x, v4 granted %#x", i, name, tc.mode, tc.want, got3, gotGranted)
		}
		if gotSupported != supported || gotGranted != granted {
			t.Errorf("case %d (%s %04o want %#x): v4 supported/granted %#x/%#x, want %#x/%#x", i, name, tc.mode, tc.want, gotSupported, gotGranted, supported, granted)
		}
		if granted&^tc.want != 0 || supported&^tc.want != 0 {
			t.Errorf("case %d (%s %04o want %#x): granted %#x supported %#x exceed the request", i, name, tc.mode, tc.want, granted, supported)
		}
		// Invariants of the fix, independent of accessOf: LOOKUP and DELETE
		// are directory rights, EXECUTE needs an executable regular file,
		// and (when the daemon owns this test's file) READ needs a read bit.
		if !tc.dir && granted&(access4Lookup|access4Delete) != 0 {
			t.Errorf("case %d: file granted directory rights %#x", i, granted)
		}
		execBit := tc.mode & 0o100
		if os.Geteuid() == 0 {
			// root executes a file when any execute bit is set
			execBit = tc.mode & 0o111
		}
		if !tc.dir && execBit == 0 && granted&access4Execute != 0 {
			t.Errorf("case %d (%04o): non-executable file granted EXECUTE", i, tc.mode)
		}
		if os.Geteuid() != 0 && tc.mode&0o400 == 0 && granted&access4Read != 0 {
			t.Errorf("case %d (%04o): unreadable file granted READ", i, tc.mode)
		}
	}
}
