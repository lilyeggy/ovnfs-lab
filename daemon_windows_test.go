//go:build windows

package main

// Property for 80f7a93: the daemon must start on its own console without a
// window, so the console children it runs (git, net, ssh) inherit that hidden
// console instead of opening their own. DETACHED_PROCESS is the regression:
// it leaves no console to inherit. HideWindow only affects a GUI program and
// must not be relied on.

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestDetachedProcessUsesHiddenConsole(t *testing.T) {
	for range 100 {
		attr := detachedProcess()
		if attr == nil {
			t.Fatal("detachedProcess returned nil")
		}
		flags := attr.CreationFlags
		if flags&windows.CREATE_NO_WINDOW == 0 {
			t.Fatalf("creation flags %#x lack CREATE_NO_WINDOW", flags)
		}
		if flags&windows.DETACHED_PROCESS != 0 {
			t.Fatalf("creation flags %#x still request DETACHED_PROCESS", flags)
		}
		if flags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
			t.Fatalf("creation flags %#x lack CREATE_NEW_PROCESS_GROUP", flags)
		}
		if attr.HideWindow {
			t.Fatal("HideWindow does not hide a console program and must not be relied on")
		}
	}
}
