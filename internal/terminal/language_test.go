package terminal

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestTerminalLanguage(t *testing.T) {
	for _, tc := range []struct{ name, lang, all, option, want string }{
		{"default", "", "", "", "Usage"},
		{"language environment", "zh_CN.UTF-8", "", "", "用法"},
		{"all locales", "en_US.UTF-8", "zh_CN.UTF-8", "", "用法"},
		{"explicit English", "zh_CN.UTF-8", "", "en", "Usage"},
		{"explicit Chinese", "", "", "zh", "用法"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LANG", tc.lang)
			t.Setenv("LC_ALL", tc.all)
			args := []string{}
			if tc.option != "" {
				args = append(args, "--lang", tc.option)
			}
			var out bytes.Buffer
			if err := Run(t.Context(), append(args, "--help"), strings.NewReader(""), &out, io.Discard, "test"); err != nil || !strings.Contains(out.String(), tc.want) {
				t.Fatalf("got %q (%v), want %q", out.String(), err, tc.want)
			}
		})
	}
}
