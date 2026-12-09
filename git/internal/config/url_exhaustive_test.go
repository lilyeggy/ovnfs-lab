package config

// Exhaustive bounded proofs for URL normalization, the pure core of
// <section>.<url>.<key> matching. Domains:
//
//   - normalizeEscapes: every string of length <= 4 over 18 bytes containing
//     every class it treats specially: '%', hex digits in both cases, an
//     invalid hex byte, unreserved bytes, URL punctuation, a space, DEL and
//     0x01 (111,151 inputs).
//   - normalizePath: every string of length <= 6 over {a, /, ., ?, #, %, 2, F}
//     (299,593 inputs), so dot segments and escapes can combine with queries
//     and fragments.
//
// Bounded exhaustion only: these laws hold on the enumerated inputs, not for
// every possible URL.

import (
	"fmt"
	"strings"
	"testing"
)

const urlPunct = ":/?#[]@!$&'()*+,;="

func isUnreserved(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '-' || c == '.' || c == '_' || c == '~'
}

func upperHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'F'
}

// urlModelEscape is an independent restatement of normalizeEscapes.
func urlModelEscape(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' {
			if i+2 >= len(s) || !upperHex(s[i+1]) && !(s[i+1] >= 'a' && s[i+1] <= 'f') ||
				!upperHex(s[i+2]) && !(s[i+2] >= 'a' && s[i+2] <= 'f') {
				return "", false
			}
			d := fromHex(s[i+1])<<4 | fromHex(s[i+2])
			i += 2
			if isUnreserved(d) {
				b.WriteByte(d)
			} else {
				fmt.Fprintf(&b, "%%%02X", d)
			}
			continue
		}
		if isUnreserved(c) || strings.IndexByte(urlPunct, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String(), true
}

func fromHex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

func urlModelPath(tail string) (string, bool) {
	pathPart, query := tail, ""
	if i := strings.IndexAny(tail, "?#"); i >= 0 {
		pathPart, query = tail[:i], tail[i:]
	}
	var ok bool
	if pathPart, ok = urlModelEscape(pathPart); !ok {
		return "", false
	}
	if query, ok = urlModelEscape(query); !ok {
		return "", false
	}
	if !strings.HasPrefix(pathPart, "/") {
		pathPart = "/" + pathPart
	}
	var out []string
	segments := strings.Split(pathPart[1:], "/")
	for i, seg := range segments {
		last := i == len(segments)-1
		switch seg {
		case ".":
			if last {
				out = append(out, "")
			}
		case "..":
			if len(out) == 0 {
				return "", false
			}
			out = out[:len(out)-1]
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, seg)
		}
	}
	return "/" + strings.Join(out, "/") + query, true
}

func urlInputs(alphabet []byte, maxLen int) []string {
	all := []string{""}
	var grow func(string, int)
	grow = func(prefix string, left int) {
		if left == 0 {
			return
		}
		for _, c := range alphabet {
			next := prefix + string(c)
			all = append(all, next)
			grow(next, left-1)
		}
	}
	grow("", maxLen)
	return all
}

func TestNormalizeEscapesLawsExhaustive(t *testing.T) {
	alphabet := []byte{'a', '%', '0', '2', 'F', 'f', 'g', '/', '?', '#', ' ', '~', '.', '[', ']', ':', 0x7f, 0x01}
	for _, in := range urlInputs(alphabet, 4) {
		got, err := normalizeEscapes(in)
		want, ok := urlModelEscape(in)
		if (err == nil) != ok {
			t.Fatalf("normalizeEscapes(%q): error %v, model accepts %v", in, err, ok)
		}
		if err != nil {
			if got != "" {
				t.Fatalf("normalizeEscapes(%q): error but returned %q", in, got)
			}
			continue
		}
		if got != want {
			t.Fatalf("normalizeEscapes(%q) = %q, model %q", in, got, want)
		}
		if again, err := normalizeEscapes(got); err != nil || again != got {
			t.Fatalf("normalizeEscapes not idempotent on %q: %q -> %q, %v", in, got, again, err)
		}
		// Every output byte is either allowed literally or introduced by an
		// uppercase %XX escape.
		for i := 0; i < len(got); i++ {
			c := got[i]
			if c == '%' {
				if i+2 >= len(got) || !upperHex(got[i+1]) || !upperHex(got[i+2]) {
					t.Fatalf("normalizeEscapes(%q) = %q: lowercase or truncated escape at %d", in, got, i)
				}
				i += 2
				continue
			}
			if !isUnreserved(c) && strings.IndexByte(urlPunct, c) < 0 {
				t.Fatalf("normalizeEscapes(%q) = %q: unescaped byte %#x", in, got, c)
			}
		}
	}
}

func TestNormalizePathLawsExhaustive(t *testing.T) {
	alphabet := []byte{'a', '/', '.', '?', '#', '%', '2', 'F'}
	for _, in := range urlInputs(alphabet, 6) {
		got, err := normalizePath(in)
		want, ok := urlModelPath(in)
		if (err == nil) != ok {
			t.Fatalf("normalizePath(%q): error %v, model accepts %v", in, err, ok)
		}
		if err != nil {
			if got != "" {
				t.Fatalf("normalizePath(%q): error but returned %q", in, got)
			}
			continue
		}
		if got != want {
			t.Fatalf("normalizePath(%q) = %q, model %q", in, got, want)
		}
		if !strings.HasPrefix(got, "/") {
			t.Fatalf("normalizePath(%q) = %q: not rooted", in, got)
		}
		if again, err := normalizePath(got); err != nil || again != got {
			t.Fatalf("normalizePath not idempotent on %q: %q -> %q, %v", in, got, again, err)
		}
		// The path proper never keeps "." or ".." as a component.
		pathPart := got
		if i := strings.IndexAny(got, "?#"); i >= 0 {
			pathPart = got[:i]
		}
		for _, seg := range strings.Split(pathPart[1:], "/") {
			if seg == "." || seg == ".." {
				t.Fatalf("normalizePath(%q) = %q keeps dot segment %q", in, got, seg)
			}
		}
	}
}
