//go:build darwin

package main

// Property for fixes 13c3b62, 93165ea and 5d00dbf (recovering a stranded macOS
// NFS mount point).
//
// Laws, over the finite state space of a mount point and a mount error:
//   - strandedMountPoint is true exactly for an empty real directory that no
//     mount covers when mount_nfs failed with exit 16; a non-empty directory, a
//     symlink, a file, a missing path or any other error is never moved.
//   - recreateMountPoint gives the new mount point exactly the moved path's
//     permission bits, whatever the umask and whatever kind of path moved is,
//     and fails when the moved path is missing.
//   - removeBusyMountPoints removes only empty, real, valid-stamp
//     <name>.busy-<time> siblings other than the one this attach just moved,
//     and never touches anything else.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func exitError(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("/bin/sh", "-c", "exit "+strconv.Itoa(code)).Run()
	if err == nil {
		t.Fatalf("exit %d succeeded", code)
	}
	return err
}

func TestStrandedMountPointProperty(t *testing.T) {
	base := t.TempDir()
	empty := filepath.Join(base, "empty")
	full := filepath.Join(base, "full")
	file := filepath.Join(base, "file")
	missing := filepath.Join(base, "missing")
	linkTarget := filepath.Join(base, "target")
	link := filepath.Join(base, "link")
	for _, dir := range []string{empty, full, linkTarget} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(full, "entry"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linkTarget, link); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		label string
		mount string
		err   error
		want  bool
	}{
		{"empty dir, exit 16", empty, exitError(t, 16), true},
		{"non-empty dir, exit 16", full, exitError(t, 16), false},
		{"symlink, exit 16", link, exitError(t, 16), false},
		{"file, exit 16", file, exitError(t, 16), false},
		{"missing, exit 16", missing, exitError(t, 16), false},
		{"empty dir, exit 1", empty, exitError(t, 1), false},
		{"empty dir, plain error", empty, errors.New("mount failed"), false},
		{"empty dir, nil", empty, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			if got := strandedMountPoint(tc.mount, tc.err); got != tc.want {
				t.Fatalf("strandedMountPoint = %v, want %v", got, tc.want)
			}
		})
	}
	// The probe changed nothing.
	for _, p := range []string{empty, full, linkTarget} {
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			t.Fatalf("%s changed: %v, %v", p, info, err)
		}
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink changed: %v, %v", info, err)
	}
}

func TestRecreateMountPointProperty(t *testing.T) {
	for mode := 0; mode <= 0o777; mode++ {
		base := t.TempDir()
		moved := filepath.Join(base, "mnt.busy-20260101T000000Z")
		mount := filepath.Join(base, "mnt")
		if err := os.Mkdir(moved, 0o700); err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(mode)
		if err := os.Chmod(moved, want); err != nil {
			t.Fatal(err)
		}
		if err := recreateMountPoint(mount, moved); err != nil {
			t.Fatalf("mode %04o: recreateMountPoint: %v", mode, err)
		}
		info, err := os.Stat(mount)
		if err != nil || !info.IsDir() {
			t.Fatalf("mode %04o: mount point: %v, %v", mode, info, err)
		}
		if info.Mode().Perm() != want.Perm() {
			t.Fatalf("mode %04o: recreated mount point %04o", mode, info.Mode().Perm())
		}
		if movedInfo, err := os.Stat(moved); err != nil || movedInfo.Mode().Perm() != want.Perm() {
			t.Fatalf("mode %04o: moved directory changed: %v, %v", mode, movedInfo, err)
		}
	}

	base := t.TempDir()
	file := filepath.Join(base, "moved-file")
	if err := os.WriteFile(file, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(base, "mount")
	if err := recreateMountPoint(mount, file); err != nil {
		t.Fatalf("recreateMountPoint from a file: %v", err)
	}
	if info, err := os.Stat(mount); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mount point from a file: %v, %v", info, err)
	}
	if err := recreateMountPoint(filepath.Join(base, "mount2"), filepath.Join(base, "missing")); err == nil {
		t.Fatal("recreated a mount point from a missing path")
	}
}

func TestRemoveBusyMountPointsProperty(t *testing.T) {
	const stamp = "20260101T000000Z"
	base := t.TempDir()
	mount := filepath.Join(base, "mnt")
	if err := os.Mkdir(mount, 0o755); err != nil {
		t.Fatal(err)
	}
	type entry struct {
		name string
		kind string // "empty", "full", "file", "link", "invalid"
		held bool
		want bool
	}
	entries := []entry{
		{"mnt.busy-" + stamp, "empty", false, true},
		{"mnt.busy-20260101T000001Z", "full", false, false},
		{"mnt.busy-20260101T000002Z", "link", false, false},
		{"mnt.busy-20260101T000003Z", "file", false, false},
		{"mnt.busy-notatime", "invalid", false, false},
		{"mnt.busy-", "invalid", false, false},
		{"other.busy-20260101T000004Z", "empty", false, false},
		{"mnt.busy-20260101T000005Z", "empty", true, false},
	}
	held := filepath.Join(base, "mnt.busy-20260101T000005Z")
	for i, e := range entries {
		p := filepath.Join(base, e.name)
		switch e.kind {
		case "empty", "full", "invalid":
			if err := os.Mkdir(p, 0o755); err != nil {
				t.Fatal(err)
			}
			if e.kind == "full" {
				if err := os.WriteFile(filepath.Join(p, "x"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		case "file":
			if err := os.WriteFile(p, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		case "link":
			target := filepath.Join(base, "linktarget-"+strconv.Itoa(i))
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	removeBusyMountPoints(mount, held)
	for i, e := range entries {
		_, err := os.Lstat(filepath.Join(base, e.name))
		gone := errors.Is(err, os.ErrNotExist)
		if gone != e.want {
			t.Errorf("entry %d %q (%s held=%v): removed=%v, want %v",
				i, e.name, e.kind, e.held, gone, e.want)
		}
	}

	// The directory this attach just moved aside is held: never removed.
	base = t.TempDir()
	mount = filepath.Join(base, "mnt")
	held = mount + busySuffix + stamp
	if err := os.Mkdir(mount, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(held, 0o755); err != nil {
		t.Fatal(err)
	}
	removeBusyMountPoints(mount, held)
	if _, err := os.Stat(held); err != nil {
		t.Fatalf("held busy mount point removed: %v", err)
	}
}
