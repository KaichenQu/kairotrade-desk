package core

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCOTPublicReadBoundary(t *testing.T) {
	for _, path := range []string{"/api/cot", "/api/calendar", "/api/data-sources"} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			if publicRequest(httptest.NewRequest(method, path, nil)) != (method != http.MethodPost) {
				t.Fatal(method)
			}
		}
	}
	if publicRequest(httptest.NewRequest(http.MethodPost, "/api/research/run", nil)) {
		t.Fatal("research must require authentication")
	}
}
