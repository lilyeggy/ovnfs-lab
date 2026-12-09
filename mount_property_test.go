//go:build !windows

package main

// Mount-path properties for fixes whose behavior is a pure command/report
// codec, without touching a mount:
//  326cdf1  --nfs-nointr must produce a hard,nointr macOS NFS mount command
//           that the live nfsstat report recognises as matching;
//  a95478b  a mount dialing another state's NFS socket/TCP port is foreign;
//  072e161  Windows drive-root spellings are limited to drive mounts;
//  3989cbb  links to the mount's own checkout become relative.
// No mount syscall, daemon or network call is made.

import (
	"fmt"
	"math/rand"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestNFSMountNoIntrCommandProperty(t *testing.T) {
	addr := &net.UnixAddr{Name: "/state/nfs.sock", Net: "unix"}
	rng := rand.New(rand.NewSource(0x4e4f4952))
	for i := 0; i < 100; i++ {
		dir := fmt.Sprintf("/mount/%d", i)
		size := 1 << (12 + rng.Intn(9))
		settings := mountSettings{Atime: i%2 == 0, NFSNoIntr: true, NFSIOSize: size}
		cmd := mountCmd("nfs", addr, dir, settings, "ovnfs", "", "")
		opts := ""
		for j, arg := range cmd {
			if arg == "-o" && j+1 < len(cmd) {
				opts = cmd[j+1]
			}
		}
		for _, want := range []string{
			"port=" + addr.Name, "mountport=" + addr.Name,
			"vers=3", "hard,nointr", "rwsize=" + fmt.Sprint(size),
		} {
			if !strings.Contains(opts, want) {
				t.Fatalf("nointr command options %q missing %q", opts, want)
			}
		}
		// Build an nfsstat report that exactly matches the command's options,
		// then change one option at a time: each must be detected.
		params := []string{}
		for _, option := range strings.Split(opts, ",") {
			key, value, _ := strings.Cut(option, "=")
			switch key {
			case "vers":
				params = append(params, "vers="+value)
			case "port", "mountport", "locallocks", "nobrowse", "nordirplus", "hard", "nointr", "noatime", "atime":
				params = append(params, option)
			case "rwsize":
				params = append(params, "rsize="+value, "wsize="+value)
			}
		}
		report := fmt.Sprintf(`{"src":{"Mount Point":%q,"Current mount parameters":{"NFS parameters":%s}}}`,
			dir, jsonStringArray(params))
		if reason, err := nfsMountMismatch([]byte(report), dir, cmd); err != nil || reason != "" {
			t.Fatalf("matching report rejected: %q, %v", reason, err)
		}
		changed := append([]string(nil), params...)
		for j, p := range changed {
			if p == "nointr" {
				changed[j] = "intr"
			}
		}
		altered := fmt.Sprintf(`{"src":{"Mount Point":%q,"Current mount parameters":{"NFS parameters":%s}}}`,
			dir, jsonStringArray(changed))
		if reason, err := nfsMountMismatch([]byte(altered), dir, cmd); err != nil || reason == "" {
			t.Fatalf("changed nointr to intr was not detected: %q, %v", reason, err)
		}
	}
}

func jsonStringArray(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestForeignServerProperty(t *testing.T) {
	for _, tc := range []struct {
		server, state string
		port          int
		want          bool
	}{
		{"", "a", 0, false},
		{"/a/nfs.sock", "/a", 0, false},
		{"/b/nfs.sock", "/a", 0, true},
		{"/a/x/../nfs.sock", "/a", 0, false},
		{"127.0.0.1:2049", "a", 2049, false},
		{"127.0.0.1:2049", "a", 2050, true},
		{"127.0.0.1:2049", "a", 0, true},
		{"localhost:2049", "a", 2049, true},
		{"[]:2049", "a", 2049, true},
		{"not a host port", "a", 0, true},
	} {
		if got := foreignServer(tc.server, tc.state, tc.port); got != tc.want {
			t.Errorf("foreignServer(%q, %q, %d) = %v, want %v", tc.server, tc.state, tc.port, got, tc.want)
		}
	}
	// The daemon's own socket path is always in its own state directory.
	rng := rand.New(rand.NewSource(0x53544154))
	for i := 0; i < 100; i++ {
		state := fmt.Sprintf("/state/%d", i)
		server := filepath.Join(state, "nfs.sock")
		if foreignServer(server, state, rng.Intn(65536)) {
			t.Fatalf("own socket %q was foreign", server)
		}
		different := filepath.Join(state, "other", "nfs.sock")
		if !foreignServer(different, state, 0) {
			t.Fatal("a different socket path was accepted")
		}
	}
}

func TestMountPathSpellingsProperty(t *testing.T) {
	// mountSpellings gives the reported path and its parent-symlink-resolved
	// form; both must name the same final directory component.
	for _, dir := range []string{"/mnt/a", "/mnt/a/", "./mnt/../mnt/a", "/tmp/../mnt/a"} {
		spellings := mountSpellings(dir)
		if len(spellings) != 2 {
			t.Fatalf("%q: %d spellings", dir, len(spellings))
		}
		if filepath.Base(spellings[0]) != filepath.Base(spellings[1]) {
			t.Fatalf("%q: spellings %v", dir, spellings)
		}
	}
}

func TestMountRelativeRootsProperty(t *testing.T) {
	// On Unix the kernel resolves absolute targets through the mount, so no
	// extra spellings are needed; every link target stays as written.
	for _, target := range []string{"/x", "//srv/share", "C:/x", "../x"} {
		if roots := mountRoots(target); len(roots) != 0 {
			t.Errorf("mountRoots(%q) = %v", target, roots)
		}
	}
}
