package smb

import (
	"encoding/binary"
	"os"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/stencil-hq/ovnfs/ntinfo"
)

// utf16Decode decodes little-endian UTF-16, replacing malformed surrogates.
// Request paths are almost always ASCII, so that case skips the uint16 view
// and utf16.Decode, and builds the string in one buffer.
func utf16Decode(b []byte) string {
	n := len(b) / 2
	ascii := true
	for i := 0; i < n; i++ {
		if b[2*i] >= utf8.RuneSelf || b[2*i+1] != 0 {
			ascii = false
			break
		}
	}
	if ascii {
		var sb strings.Builder
		sb.Grow(n)
		for i := 0; i < n; i++ {
			sb.WriteByte(b[2*i])
		}
		return sb.String()
	}
	u := make([]uint16, n)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	return string(utf16.Decode(u))
}

// utf16Append appends little-endian UTF-16 without an implicit terminator.
func utf16Append(dst []byte, s string) []byte {
	for _, r := range s {
		if r <= 0xffff {
			dst = binary.LittleEndian.AppendUint16(dst, uint16(r))
			continue
		}
		hi, lo := utf16.EncodeRune(r)
		dst = binary.LittleEndian.AppendUint16(dst, uint16(hi))
		dst = binary.LittleEndian.AppendUint16(dst, uint16(lo))
	}
	return dst
}

// utf16Len returns the number of bytes needed to encode s as UTF-16.
func utf16Len(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			n += 2
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r > 0xffff {
			n += 4
		} else {
			n += 2
		}
		i += size
	}
	return n
}

// smbPath converts an SMB pathname without permitting traversal or named streams.
// It scans once, treating '/' and '\' alike, and writes the cleaned path into
// one growable buffer instead of the previous ReplaceAll + Split + Join (three
// allocations per path on the READDIR/handle-lookup hot path).
func smbPath(name string) (string, uint32) {
	if !utf8.ValidString(name) || strings.IndexByte(name, 0) >= 0 {
		return "", statusObjectNameInvalid
	}
	var b strings.Builder
	b.Grow(len(name))
	for start := 0; start <= len(name); {
		end := start
		for end < len(name) && name[end] != '/' && name[end] != '\\' {
			end++
		}
		p := name[start:end]
		start = end + 1
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			return "", statusObjectNameInvalid
		}
		if i := strings.IndexByte(p, ':'); i >= 0 {
			stream := p[i:]
			if !strings.EqualFold(stream, ":$DATA") && !strings.EqualFold(stream, "::$DATA") {
				return "", statusObjectNameNotFound
			}
			p = p[:i]
			if p == "" || p == "." || p == ".." {
				return "", statusObjectNameInvalid
			}
		}
		for i := 0; i < len(p); i++ {
			if c := p[i]; c < 32 || c == '"' || c == '<' || c == '>' || c == '|' || c == '*' || c == '?' {
				return "", statusObjectNameInvalid
			}
		}
		if b.Len() > 0 {
			b.WriteByte('/')
		}
		b.WriteString(p)
	}
	return b.String(), statusSuccess
}

// fileAttributes keeps Unix write permissions separate from DOS read-only immutability.
func (c *conn) fileAttributes(info os.FileInfo) uint32 {
	attrs := ntinfo.Attributes(info)
	if c.posix || c.appleReadDir.Load() {
		attrs &^= 1
	}
	return attrs
}
