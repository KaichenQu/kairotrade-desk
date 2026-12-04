package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Each error comes from the registered handler, after the development auth boundary.
func TestAPILanguages(t *testing.T) {
	preview, private := testApplication(t, false), testApplication(t, true)
	for _, route := range []struct {
		name, method, path, zh, en string
		status                     int
	}{
		{"core", "GET", "/api/credits", "请重新登录。", "Please sign in again.", 401},
		{"accounts", "GET", "/api/credits", "请先登录。", "Not authenticated", 401},
		{"ai", "POST", "/api/research/run", "研究问题不能为空，且不超过 2000 个字符。", "Enter a research question of up to 2,000 characters.", 400},
		{"llm", "POST", "/api/llm-test", "请填写 API 地址、密钥和模型。", "Base URL, API key, and model are required.", 400},
		{"market", "GET", "/api/news/stream?category=unknown", "新闻分类无效。", "Choose a valid news category.", 400},
		{"priceaction", "POST", "/api/price-action/evaluate", "请提供最多 500 根按时间递增的 OHLC K 线。", "Provide up to 500 OHLC bars in chronological order.", 400},
		{"scan", "GET", "/api/scan", "请先登录。", "Please sign in.", 401},
		{"strategy", "GET", "/api/strategies", "请先登录。", "Please sign in.", 401},
	} {
		t.Run(route.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, query, header, body, want string
			}{
				{"default", "", "", "{}", route.en},
				{"query", "lang=zh", "en", "{}", route.zh},
				{"header", "", "zh-CN", "{}", route.zh},
			} {
				t.Run(tc.name, func(t *testing.T) {
					path := route.path
					if tc.query != "" {
						if strings.Contains(path, "?") {
							path += "&" + tc.query
						} else {
							path += "?" + tc.query
						}
					}
					r := httptest.NewRequest(route.method, path, strings.NewReader(tc.body))
					r.Host, r.RemoteAddr = "127.0.0.1:3000", "127.0.0.1:50000"
					r.Header.Set("Origin", "http://127.0.0.1:5174")
					r.Header.Set("Accept-Language", tc.header)
					w := httptest.NewRecorder()
					handler := preview
					if route.name == "core" {
						handler = private
					}
					handler.ServeHTTP(w, r)
					var body struct{ Error string }
					if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Error != tc.want || w.Code != route.status {
						t.Fatalf("got %d %s, want %d %q", w.Code, w.Body, route.status, tc.want)
					}
				})
			}
		})
	}
}

func TestAPIBodyLanguageOverridesQueryAndHeader(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/price-action/evaluate?lang=en", strings.NewReader(`{"bars":[],"lang":"zh"}`))
	r.Header.Set("Accept-Language", "en-US")
	w := httptest.NewRecorder()
	testApplication(t, false).ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "数据不足。") {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}
