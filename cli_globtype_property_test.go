package main

import (
	"testing"
)

// globTypeParse parses args and returns glob's type pointer, nil for an
// omitted --type, and the parse error.
func globTypeParse(args []string) (*string, error) {
	var v verbs
	parser, err := newCLIParser(&cli{}, args, &v)
	if err != nil {
		return nil, err
	}
	if _, err := parser.Parse(args); err != nil {
		return nil, err
	}
	return v.Glob.Type, nil
}

// TestGlobTypeEnumProperty exhausts the finite domain of --type spellings:
// omitting it leaves Type nil and lists every kind, each enum value sets that
// kind, and every spelling outside the enum is refused before the daemon is
// reached (#87, #88). Before the fix an omitted --type either failed the enum
// (empty default) or an empty value appeared in the enum and completion.
func TestGlobTypeEnumProperty(t *testing.T) {
	valid := []string{"file", "dir", "symlink"}
	invalid := []string{
		"", "socket", "File", "FILE", "file,dir", "file dir",
		" dir", "dir ", "symlink\n", "directory", "link", "0",
	}
	argsFor := func(value string, joined bool) []string {
		if joined {
			return []string{"glob", "*.go", "--type=" + value}
		}
		return []string{"glob", "*.go", "--type", value}
	}

	// Omitted: nil through kong's enum check, no empty string in the domain.
	if typ, err := globTypeParse([]string{"glob", "*.go"}); err != nil || typ != nil {
		t.Fatalf("glob without --type = type %v, %v; want nil, no error", typ, err)
	}

	for _, want := range valid {
		for _, joined := range []bool{false, true} {
			typ, err := globTypeParse(argsFor(want, joined))
			if err != nil {
				t.Fatalf("glob --type %q (joined=%v): %v", want, joined, err)
			}
			if typ == nil || *typ != want {
				t.Fatalf("glob --type %q (joined=%v) = %v; want %q", want, joined, typ, want)
			}
		}
	}
	for _, bad := range invalid {
		for _, joined := range []bool{false, true} {
			if typ, err := globTypeParse(argsFor(bad, joined)); err == nil {
				t.Errorf("glob --type %q (joined=%v) = %q, want the enum to refuse it", bad, joined, *typ)
			}
		}
	}

	// A pattern and an optional target do not change the enum's verdict.
	for _, target := range []string{"", "sub/dir", "checkout"} {
		args := []string{"glob", "*.go"}
		if target != "" {
			args = append(args, target)
		}
		if typ, err := globTypeParse(append(args, "--type", "symlink")); err != nil || typ == nil || *typ != "symlink" {
			t.Fatalf("glob target %q with --type symlink = %v, %v", target, typ, err)
		}
		if typ, err := globTypeParse(append(args, "--type", "socket")); err == nil {
			t.Fatalf("glob target %q with --type socket = %q, want a refusal", target, *typ)
		}
	}
}
