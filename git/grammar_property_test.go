package git

// Properties for the in-process text grammars used when git config and
// gitattributes are read and edited (fix d341221: config text read as git
// does). The encoder/decoder round trips pin the invariant that an edit never
// changes a variable's meaning; the attribute state parser checks that git's
// spelling and ovnfs's state agree over a generated vocabulary.

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func gpConfigItems(config string) []configItem {
	var out []configItem
	for it := range configItems(config) {
		out = append(out, it)
	}
	return out
}

func TestConfigTextScanAndValueLaws(t *testing.T) {
	rng := rand.New(rand.NewSource(3091))
	keys := []string{"url", "ignorecase", "helper", "name", "path"}
	sections := []string{"core", "remote", "credential", "http", "a-b"}
	values := []string{"true", "1", "a b", `"quoted value"`, `a\ b`, "", "x # not a comment", `line\`, "  spaced  "}
	for i := 0; i < 1500; i++ {
		var b strings.Builder
		if rng.Intn(4) == 0 {
			b.WriteString(configBOM)
		}
		for j := 0; j < 1+rng.Intn(4); j++ {
			sec := sections[rng.Intn(len(sections))]
			key := keys[rng.Intn(len(keys))]
			val := values[rng.Intn(len(values))]
			if rng.Intn(2) == 0 {
				fmt.Fprintf(&b, "[%s \"Sub%d\"]\n", sec, j)
			} else {
				fmt.Fprintf(&b, "[%s]\n", sec)
			}
			fmt.Fprintf(&b, "\t%s = %s\n", key, val)
		}
		text := b.String()
		items := gpConfigItems(text)
		if len(items) == 0 {
			t.Fatalf("case %d: no items in %q", i, text)
		}
		for _, it := range items {
			if it.at < 0 || it.end > len(text) || it.end <= it.at {
				t.Fatalf("case %d: item out of range: %+v in %q", i, it, text)
			}
			if it.kind == configHeader && !it.sub && it.name == "" {
				t.Fatalf("case %d: valid header lost its name", i)
			}
			if it.kind == configVariable {
				v := configVariableValue(text, it)
				if strings.ContainsAny(v, "\n") && !strings.Contains(text, `\n`) {
					t.Fatalf("case %d: invented newline in %q", i, v)
				}
			}
		}
		// Appending text after a continued value must not swallow it.
		ended := endConfigText(text)
		appended := gpConfigItems(ended + "[new]\n\tk = v\n")
		if len(appended) < len(items) {
			t.Fatalf("case %d: appending lost items", i)
		}
		last := appended[len(appended)-1]
		if last.kind != configVariable || last.name != "k" || configVariableValue(ended+"[new]\n\tk = v\n", last) != "v" {
			t.Fatalf("case %d: appended variable swallowed: %+v", i, last)
		}
	}
}

func TestConfigEditPreservesOtherVariables(t *testing.T) {
	rng := rand.New(rand.NewSource(3097))
	keys := []string{"a", "b", "c", "d"}
	for i := 0; i < 1000; i++ {
		var b strings.Builder
		b.WriteString("[core]\n")
		for _, k := range keys {
			fmt.Fprintf(&b, "\t%s = %d\n", k, rng.Intn(1000))
		}
		text := b.String()
		all := gpConfigItems(text)
		var items []configItem
		for _, it := range all {
			if it.kind == configVariable {
				items = append(items, it)
			}
		}
		if len(items) != len(keys) {
			t.Fatalf("case %d: want %d variables, got %d", i, len(keys), len(items))
		}
		n := rng.Intn(len(keys))
		it := items[n]
		before := configVariableValue(text, it)
		repl := fmt.Sprintf("%s = replaced%d\n", it.name, i)
		edited := applyConfigEdits(text, []configEdit{{from: it.at, to: it.end, repl: repl}})
		allGot := gpConfigItems(edited)
		var gotItems []configItem
		for _, it := range allGot {
			if it.kind == configVariable {
				gotItems = append(gotItems, it)
			}
		}
		if len(gotItems) != len(items) {
			t.Fatalf("case %d: edit changed item count", i)
		}
		if name, val := gotItems[n].name, configVariableValue(edited, gotItems[n]); name != it.name || val == before {
			t.Fatalf("case %d: edited variable %q = %q (was %q)", i, name, val, before)
		}
		for j, other := range items {
			if j == n {
				continue
			}
			if configVariableValue(edited, gotItems[j]) != configVariableValue(text, other) {
				t.Fatalf("case %d: edit changed unrelated variable %q", i, other.name)
			}
		}
	}
}

func TestAttrStateRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3103))
	names := []string{"text", "eol", "filter", "working-tree-encoding", "diff", "merge"}
	states := []string{"", "-", "!", "=lf", "=crlf", "=text"}
	for i := 0; i < 2000; i++ {
		var b strings.Builder
		want := []attrState(nil)
		for j := 0; j < 1+rng.Intn(5); j++ {
			if j > 0 {
				b.WriteByte(' ')
			}
			prefix := states[rng.Intn(len(states))]
			name := names[rng.Intn(len(names))]
			tok := prefix + name
			if strings.HasPrefix(prefix, "=") {
				tok = name + prefix
			}
			b.WriteString(tok)
			st := attrState{name: name, kind: attrSet}
			switch {
			case prefix == "-":
				st.kind = attrUnset
			case prefix == "!":
				st.kind = attrUnspecified
			case strings.HasPrefix(prefix, "="):
				st.kind = attrValue
				value, _ := strings.CutPrefix(prefix, "=")
				st.value = value
			}
			want = append(want, st)
		}
		got, ok := parseAttrStates(b.String())
		if !ok || !slices.Equal(got, want) {
			t.Fatalf("case %d: parseAttrStates(%q) = %+v %v, want %+v", i, b.String(), got, ok, want)
		}
		// Every accepted name round-trips through the validity check and
		// rejects the builtin namespace git reserves.
		for _, st := range got {
			if !validAttrName(st.name) {
				t.Fatalf("case %d: accepted invalid attribute name %q", i, st.name)
			}
			if _, ok := parseAttrStates("builtin_" + st.name); ok {
				t.Fatalf("case %d: accepted builtin attribute", i)
			}
		}
	}
}

func TestEndConfigTextIsIdempotent(t *testing.T) {
	for _, text := range []string{"", "\n", "[core]\n\ta = b", "[core]\n\ta = b\\\n", "\\\n", "[core]\n\ta = \"x\\\n"} {
		once := endConfigText(text)
		twice := endConfigText(once)
		if once != twice {
			t.Fatalf("not idempotent: %q -> %q -> %q", text, once, twice)
		}
		if once != "" && !strings.HasSuffix(once, "\n") {
			t.Fatalf("no trailing newline: %q", once)
		}
	}
}
