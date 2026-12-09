package export

// Property for fix da1bec4 ("reported sidecar cleanup errors from rmdir and
// rename"): removing or renaming onto a directory the client sees as empty
// succeeds after dropping its AppleDouble sidecars; a visible entry makes it
// ENOTEMPTY and leaves the sidecars alone; a failed sidecar removal surfaces
// that error (not ENOTEMPTY) and changes nothing. Fully enumerated over the
// operation, the number of visible entries (0..2), the number of sidecars
// (0..3), and whether sidecar removal fails.

import (
	"errors"
	"fmt"
	"os"
	"path"
	"syscall"
	"testing"
)

func TestSidecarCleanupEnumerationProperty(t *testing.T) {
	n := newMetadataTestFS(t)
	base := n.Filesystem
	caseNo := 0
	for _, rename := range []bool{false, true} {
		for visible := 0; visible <= 1; visible++ {
			for sidecars := 0; sidecars <= 2; sidecars++ {
				for _, fail := range []bool{false, true} {
					op := "remove"
					if rename {
						op = "rename"
					}
					name := fmt.Sprintf("%s-visible%d-sidecars%d-fail%v", op, visible, sidecars, fail)
					dst := fmt.Sprintf("co/dst-%02d", caseNo)
					src := fmt.Sprintf("co/src-%02d", caseNo)
					caseNo++
					t.Run(name, func(t *testing.T) {
						n.Filesystem = base
						// Unique paths keep cases independent in one export.
						if err := n.MkdirAll(dst, 0o755); err != nil {
							t.Fatal(err)
						}
						var files []string
						for i := range visible {
							files = append(files, path.Join(dst, fmt.Sprintf("v%d", i)))
						}
						for i := range sidecars {
							files = append(files, path.Join(dst, fmt.Sprintf("._s%d", i)))
						}
						createAll(t, n, files...)
						if err := n.MkdirAll(src, 0o755); err != nil {
							t.Fatal(err)
						}
						if rename {
							createAll(t, n, path.Join(src, "file"))
						}
						if fail {
							n.Filesystem = sidecarRemoveFails{base}
						}

						var err error
						if rename {
							err = n.Rename(src, dst)
						} else {
							err = n.Remove(dst)
						}

						wantCleanupFail := fail && visible == 0 && sidecars > 0
						wantNotEmpty := visible > 0
						switch {
						case wantCleanupFail:
							if !errors.Is(err, syscall.ENOSPC) {
								t.Fatalf("got %v, want the sidecar cleanup error ENOSPC", err)
							}
						case wantNotEmpty:
							if !errors.Is(err, syscall.ENOTEMPTY) {
								t.Fatalf("got %v, want ENOTEMPTY", err)
							}
						default:
							if err != nil {
								t.Fatalf("got %v, want success", err)
							}
						}

						if !rename {
							_, statErr := n.Lstat(dst)
							if err == nil {
								if !os.IsNotExist(statErr) {
									t.Fatalf("successful remove kept the destination: %v", statErr)
								}
							} else if statErr != nil {
								t.Fatalf("failed remove lost the destination: %v", statErr)
							}
							for i := range sidecars {
								if err == nil {
									break // the whole directory is gone
								}
								if _, sideErr := n.Lstat(path.Join(dst, fmt.Sprintf("._s%d", i))); sideErr != nil {
									t.Fatalf("failed remove dropped a sidecar: %v", sideErr)
								}
							}
							return
						}
						if err != nil {
							if _, statErr := n.Lstat(path.Join(src, "file")); statErr != nil {
								t.Fatalf("rename returned %v but the source moved: %v", err, statErr)
							}
							for i := range sidecars {
								if _, statErr := n.Lstat(path.Join(dst, fmt.Sprintf("._s%d", i))); statErr != nil {
									t.Fatalf("refused rename dropped a sidecar: %v", statErr)
								}
							}
							return
						}
						if _, statErr := n.Lstat(path.Join(src, "file")); !os.IsNotExist(statErr) {
							t.Fatalf("successful rename kept the source: %v", statErr)
						}
						if _, statErr := n.Lstat(path.Join(dst, "file")); statErr != nil {
							t.Fatalf("renamed source missing: %v", statErr)
						}
						for i := range sidecars {
							if _, statErr := n.Lstat(path.Join(dst, fmt.Sprintf("._s%d", i))); !os.IsNotExist(statErr) {
								t.Fatalf("sidecar kept after a successful rename: %v", statErr)
							}
						}
					})
				}
			}
		}
	}
}
