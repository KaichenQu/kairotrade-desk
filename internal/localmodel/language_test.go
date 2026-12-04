package localmodel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalConnectionLanguage(t *testing.T) {
	s := localService(t)
	for _, tc := range []struct{ name, query, header, want string }{
		{"default", "", "", "Sign in to your workspace first."},
		{"query", "?lang=zh", "en", "请先登录工作台。"},
		{"header", "", "zh-CN", "请先登录工作台。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := localRequest(http.MethodGet, "/api/local-model/status"+tc.query, "")
			r.Header.Set("Accept-Language", tc.header)
			w := httptest.NewRecorder()
			s.status(w, r)
			if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("got %d %s", w.Code, w.Body)
			}
		})
	}
}
