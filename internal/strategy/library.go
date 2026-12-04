package strategy

import (
	"embed"
	"strings"
)

//go:embed library/*.json
var builtinLibrary embed.FS

var coreDefinition = func() []byte {
	raw, err := builtinLibrary.ReadFile("library/c41-core-v2.json")
	if err != nil {
		panic(err)
	}
	return raw
}()

func builtinSlugs() []string {
	entries, err := builtinLibrary.ReadDir("library")
	if err != nil {
		panic(err)
	}
	slugs := make([]string, 0, len(entries))
	for _, entry := range entries {
		slugs = append(slugs, strings.TrimSuffix(entry.Name(), ".json"))
	}
	return slugs
}

// CoreV2 returns a fresh copy; callers can change params without changing the
// embedded default or another caller's definition. Fusion is only a test fixture.
func CoreV2() Definition {
	d, err := Decode(coreDefinition)
	if err != nil {
		panic(err)
	}
	return d
}
