package ntinfo

// Pure path properties for ntinfo link handling:
//  438172b  drive and UNC targets are absolute, so relative links do not follow them
//  3989cbb  mount-internal targets become relative to the link's checkout.

import (
	"math/rand"
	"path"
	"strings"
	"testing"
)

func TestIsAbsProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x41425358))
	for i := 0; i < 500; i++ {
		prefix := []string{"", "/", "//", "C:", "c:", "1:", "x/", "C:/x/"}[rng.Intn(8)]
		suffix := string(rune('a' + rng.Intn(26)))
		target := prefix + suffix
		want := strings.HasPrefix(target, "/") || len(target) >= 3 && target[1] == ':' &&
			target[2] == '/' && ('A' <= target[0] && target[0] <= 'Z' || 'a' <= target[0] && target[0] <= 'z')
		if got := IsAbs(target); got != want {
			t.Errorf("IsAbs(%q) = %v, want %v", target, got, want)
		}
	}
}

// TestMountRelativeProperty generalizes 3989cbb: a target naming link's own
// checkout through a mount root becomes a path relative to the link's parent;
// a target in another checkout or outside the mount must be untouched.
func TestMountRelativeProperty(t *testing.T) {
	roots := []string{"O:/", "//127.0.0.1/ovnfs/"}
	rng := rand.New(rand.NewSource(0x52454c41))
	for i := 0; i < 400; i++ {
		co := "co" + string(rune('a'+rng.Intn(4)))
		dirs := []string{co + "/src", co + "/src/deep", co + "/src/deep/nested"}
		from := dirs[rng.Intn(len(dirs))]
		to := dirs[rng.Intn(len(dirs))]
		link := from + "/link"
		for _, root := range roots {
			target := root + to + "/item"
			got := MountRelative(target, link, roots)
			want := path.Join(relPath(from, to), "item")
			if got != want {
				t.Fatalf("root %q target %q link %q: got %q, want %q", root, target, link, got, want)
			}
			if strings.HasPrefix(got, "/") || len(got) >= 2 && got[1] == ':' || strings.HasPrefix(got, "//") {
				t.Fatalf("relative target still absolute: %q", got)
			}
			other := MountRelative(target, "other/src/link", roots)
			if other != target {
				t.Fatalf("other checkout: got %q, want %q", other, target)
			}
		}
		for _, target := range []string{"C:/" + co + "/src", "//other/" + co + "/src", "../src"} {
			if got := MountRelative(target, link, roots); got != target {
				t.Errorf("outside target %q rewritten to %q", target, got)
			}
		}
	}
}

// relPath computes the lexical relative path from dir to base.
func relPath(dir, base string) string {
	from, to := strings.Split(dir, "/"), strings.Split(base, "/")
	common := 0
	for common < len(from) && common < len(to) && from[common] == to[common] {
		common++
	}
	rel := strings.Repeat("../", len(from)-common) + strings.Join(to[common:], "/")
	if rel == "" {
		return "."
	}
	return rel
}
