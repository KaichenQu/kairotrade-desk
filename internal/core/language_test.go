package core

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestLanguage(t *testing.T) {
	for _, tc := range []struct {
		name, query, header, body string
		want                      Language
	}{
		{"default", "", "", "", English},
		{"empty", "?lang=", " , ", "", English},
		{"chinese header", "", "zh-CN,zh;q=0.9,en;q=0.8", "", Chinese},
		{"traditional header", "", " ZH-Hant-TW ", "", Chinese},
		{"english header", "", "en-US", "", English},
		{"first header tag", "", "fr-FR,zh;q=0.8", "", English},
		{"query wins", "?lang=zh", "en-US", "", Chinese},
		{"english query wins", "?lang=en", "zh-CN", "", English},
		{"body wins", "?lang=en", "en-US", "zh", Chinese},
		{"explicit english body", "?lang=zh", "zh-CN", "en", English},
		{"empty body uses header", "", "zh-CN", "", Chinese},
		{"region query wins", "?lang=zh-CN", "en-US", "", Chinese},
		{"region body wins", "?lang=zh-CN", "zh-CN", "en-US", English},
		{"unsupported body uses query", "?lang=zh-CN", "en-US", "fr", Chinese},
		{"unsupported body uses header", "", "zh-CN", "fr", Chinese},
		{"invalid query uses header", "?lang=zh--CN", "zh-CN", "", Chinese},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api"+tc.query, nil)
			r.Header.Set("Accept-Language", tc.header)
			if got := RequestLanguage(r, tc.body); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			r = WithRequestLanguage(r, tc.body)
			if got := ContextLanguage(r.Context()); got != tc.want || RequestLanguage(r) != tc.want {
				t.Fatalf("language lost when carrying request context: %q", got)
			}
		})
	}
}

func TestValidLanguage(t *testing.T) {
	for _, tag := range []string{"", "en", "zh", "en-US", "zh-CN", "ZH-Hant-TW"} {
		if !ValidLanguage(tag) {
			t.Errorf("rejected %q", tag)
		}
	}
	for _, tag := range []string{"fr", "english", "zh-", "zh--CN", "en-#"} {
		if ValidLanguage(tag) {
			t.Errorf("accepted %q", tag)
		}
	}
}
