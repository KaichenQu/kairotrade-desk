package ai

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"kairotrade/internal/core"
)

var unsafeFile = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func safeFile(value string) string { return unsafeFile.ReplaceAllString(value, "_") }
func (s *Service) cacheFile(folder, key string) string {
	return filepath.Join(s.app.Root, "cache", folder, safeFile(key)+".json")
}
func readFile(path string) M {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil
	}
	var m M
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}
func writeFile(path string, value any) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	b, e := json.Marshal(value)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".ai-*.tmp")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(name, path)
}
func replay(w http.ResponseWriter, md string) error {
	runes := []rune(md)
	for i := 0; i < len(runes); i += 600 {
		end := i + 600
		if end > len(runes) {
			end = len(runes)
		}
		if e := core.SSE(w, M{"text": string(runes[i:end])}); e != nil {
			return e
		}
	}
	return nil
}
