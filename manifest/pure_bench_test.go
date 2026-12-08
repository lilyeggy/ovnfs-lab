package manifest

import (
	"testing"

	"github.com/stencil-hq/ovnfs/rules"
)

const benchYAML = `rules: |
  source  .env.local
  local   data/**
  hidden  shared
cache:
  node_modules: { rebuild: npm ci, key: [package-lock.json] }
  ./web/dist: { rebuild: make }
env:
  image: alpine
  setup: [rustup show]
`

func benchLock() Lock {
	return Lock{
		Rules: []LockRule{
			{Class: rules.Source, Text: "*", Origin: "builtin:7"},
			{Class: rules.Local, Text: "data/**", Origin: ".o2/ovnfs.yml:3"},
			{Class: rules.Cache, Text: "node_modules", Origin: "builtin:4"},
		},
		Cache: map[string]Cache{"node_modules": {Rebuild: "npm ci", Key: []string{"package-lock.json"}}},
		Env:   Env{Image: "alpine", Setup: []string{"rustup show"}},
		Files: []string{".o2/ovnfs.yml"},
	}
}

func BenchmarkParseLayer(b *testing.B) {
	data := []byte(benchYAML)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := parseLayer(data, ".o2/ovnfs.yml", false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLockHash(b *testing.B) {
	l := benchLock()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = l.Hash()
	}
}

func BenchmarkLockSet(b *testing.B) {
	l := benchLock()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := l.Set(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLockRoundTrip(b *testing.B) {
	l := benchLock()
	m := Manifest{Rules: rules.Set{Rules: rules.Builtins()}, Cache: l.Cache, Env: l.Env, Files: l.Files}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = m.Lock().Hash()
	}
}
