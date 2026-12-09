//go:build windows

package main

// Pure Windows mount-path property for 072e161: drive-root spellings apply
// only to a bare drive root, never to a path inside a drive. No drive is
// mapped or mounted.

import (
	"reflect"
	"testing"
)

func TestWindowsDriveRootSpellingsProperty(t *testing.T) {
	for _, mount := range []string{`O:`, `o:\`, `X:\`, `C:\a`, `C:\a\b`, `\\server\share`, `relative\path`} {
		got := mountSpellings(mount)
		root := len(mount) == 2 && mount[1] == ':' ||
			len(mount) == 3 && mount[1] == ':' && mount[2] == '\\'
		if !root {
			if !reflect.DeepEqual(got, []string{mount}) {
				t.Errorf("non-root %q: spellings %v", mount, got)
			}
			continue
		}
		v := mount[:2]
		if len(got) != 5 || got[0] != mount || got[1] != v+"/" ||
			got[2] != `//127.0.0.1/ovnfs/` || got[3] != v+"/" || got[4] != `\\ovnfs\`+v[:1]+`\` {
			t.Errorf("drive root %q: spellings %v", mount, got)
		}
		// Every spelling must be recognized as a root alias by mountRoots.
		roots := mountRoots(mount)
		if !reflect.DeepEqual(roots, []string{v + "/", `//127.0.0.1/ovnfs/`}) {
			t.Errorf("mountRoots(%q) = %v", mount, roots)
		}
	}
}
