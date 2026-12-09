package overlay

import (
	"errors"
	"path"
	"syscall"
	"testing"
	"unicode/utf8"
)

// TestNameRuleProperties checks the volume name rule's equivalence relation
// and its interaction with claimName: folded names of one directory may not
// coexist, invalid UTF-8 is refused where the volume refuses it, and a name
// may always be claimed by itself or its own rename source.
func TestNameRuleProperties(t *testing.T) {
	names := []string{
		"a", "A", "Case", "case", "CASE", "é", "é", "ü", "ü",
		"dir/é", "dir/é", "dir/A", "dir/a", "dir/\xff", "dir/\xfe\xff", "a#b",
	}
	// key is an equivalence relation: it is reflexive, symmetric and
	// transitive on the generated names.
	for _, rule := range []nameRule{{}, {foldCase: true}, {foldNorm: true}, {foldCase: true, foldNorm: true}, {rejectInvalid: true}} {
		for _, p := range names {
			if rule.key(p) != rule.key(p) {
				t.Fatalf("key(%q) not reflexive", p)
			}
		}
		for _, a := range names {
			for _, b := range names {
				if (rule.key(a) == rule.key(b)) != (rule.key(b) == rule.key(a)) {
					t.Fatalf("key not symmetric for %q %q", a, b)
				}
			}
		}
		for _, a := range names {
			for _, b := range names {
				for _, c := range names {
					if rule.key(a) == rule.key(b) && rule.key(b) == rule.key(c) && rule.key(a) != rule.key(c) {
						t.Fatalf("key not transitive for %q %q %q", a, b, c)
					}
				}
			}
		}
	}
	// Build a fake index of claimed names and check claimName against an
	// independent reference for every rule and pair of generated names.
	for _, rule := range []nameRule{{}, {foldCase: true}, {foldNorm: true}, {foldCase: true, foldNorm: true}, {rejectInvalid: true}, {foldNorm: true, rejectInvalid: true}} {
		for _, held := range names {
			f := &FS{volume: rule, index: &Layer{folded: map[string]string{}}}
			f.index.folded[foldedPath(parent(held), rule.key(path.Base(held)))] = held
			for _, p := range names {
				err := f.claimName("create", p, "")
				base := path.Base(p)
				wantInvalid := rule.rejectInvalid && !utf8.ValidString(base)
				wantExist := false
				if !wantInvalid && rule.folds() {
					q, ok := f.index.folded[foldedPath(parent(p), rule.key(base))]
					wantExist = ok && q != p
				}
				if wantInvalid && !errors.Is(err, syscall.EILSEQ) {
					t.Fatalf("rule %+v held %q claim %q: %v, want EILSEQ", rule, held, p, err)
				}
				if wantExist && !errors.Is(err, syscall.EEXIST) {
					t.Fatalf("rule %+v held %q claim %q: %v, want EEXIST", rule, held, p, err)
				}
				if !wantInvalid && !wantExist && err != nil {
					t.Fatalf("rule %+v held %q claim %q: %v, want nil", rule, held, p, err)
				}
			}
		}
	}
	// A rename's own source is always an exception to the EEXIST rule.
	f := &FS{volume: nameRule{foldCase: true}, index: &Layer{folded: map[string]string{}}}
	f.index.folded[foldedPath("d", f.volume.key("Case"))] = "d/Case"
	if err := f.claimName("rename", "d/CASE", "d/Case"); err != nil {
		t.Fatalf("rename of own name: %v", err)
	}
}
