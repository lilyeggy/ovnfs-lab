package checkout

// Deterministic properties for two pure refusals:
//
//   - 17f24d1: a search path must stay relative to its root on every OS, so
//     filepath.IsLocal (not IsAbs) decides, and a backslash is refused.
//   - d0b4bef: an rm --if-id with an earlier checkout's id refuses for the
//     stale id before it names this checkout's kept commits.

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
)

// TestSearchPathRelativeProperty checks that every rooted or escaping path is
// refused with the stable "invalid" code before the registry is touched, and
// that the accepted domain is exactly what filepath.IsLocal and the
// backslash rule allow.
func TestSearchPathRelativeProperty(t *testing.T) {
	rejected := []string{
		"/x", "/", "..", "../x", "a/../../x", "a\\b", "\\x", "..\\x",
		"a/..\\..\\x", "C:\\x", "//host/share", "/../x",
	}
	for _, p := range rejected {
		if p != "" && filepath.IsLocal(p) && !strings.ContainsRune(p, '\\') {
			t.Fatalf("test case %q is not rejected by the rule", p)
		}
		r := &Registry{}
		_, err := r.searchRoot(context.Background(), api.SearchArgs{Checkout: "work", Path: p}, &Session{})
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != "invalid" || !strings.Contains(coded.Message, "relative") {
			t.Fatalf("searchRoot(path=%q) = %v, want invalid relative-path refusal", p, err)
		}
	}
	accepted := []string{"a", "a/b", "a/../b", "./a", "a/.", ".a", "a b", "é/ü"}
	for _, p := range accepted {
		if !filepath.IsLocal(p) || strings.ContainsRune(p, '\\') {
			t.Fatalf("test case %q is not accepted by the rule", p)
		}
	}
	if runtime.GOOS == "windows" {
		// Rooted drive-relative spellings that filepath.IsAbs missed are
		// local on Windows only when the rest is a valid path.
		r := &Registry{}
		for _, p := range []string{"C:x", "C:?x"} {
			_, err := r.searchRoot(context.Background(), api.SearchArgs{Checkout: "work", Path: p}, &Session{})
			var coded *Error
			wantRejected := !filepath.IsLocal(p)
			if gotRejected := errors.As(err, &coded); gotRejected != wantRejected {
				t.Fatalf("searchRoot(path=%q) coded=%v, want rejected=%v (err %v)", p, gotRejected, wantRejected, err)
			}
		}
	}
}

// TestStaleIDProperty checks the shared id refusal (d0b4bef; now Registry.
// fenced): an empty or matching id is accepted, any other id is a conflict
// naming the checkout, never the kept commits. The same check runs before
// keepCommits and under the freeze lock.
func TestStaleIDProperty(t *testing.T) {
	r := &Registry{}
	for _, name := range []string{"work", "a b", "é", "checkout-1"} {
		h := &checkoutRecord{meta: checkoutMeta{Name: name, ID: "id-1"}}
		if err := r.fenced(h, api.RmArgs{}); err != nil {
			t.Fatalf("fenced(%q, empty id) = %v, want nil", name, err)
		}
		if err := r.fenced(h, api.RmArgs{IfID: "id-1"}); err != nil {
			t.Fatalf("fenced(%q, own id) = %v, want nil", name, err)
		}
		for _, id := range []string{"id-2", "ID-1", " id-1", "id-10", "id-"} {
			err := r.fenced(h, api.RmArgs{IfID: api.CheckoutID(id)})
			var coded *Error
			if !errors.As(err, &coded) {
				t.Fatalf("fenced(%q, %q) = %v, want a coded error", name, id, err)
			}
			if coded.Code != "conflict" || !strings.Contains(coded.Message, name) || !strings.Contains(coded.Message, "different id") {
				t.Fatalf("fenced(%q, %q) = %+v, want a conflict naming the checkout", name, id, coded)
			}
		}
	}
}
