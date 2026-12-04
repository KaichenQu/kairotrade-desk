package accounts

import (
	"net/http"
	"strings"
	"testing"
)

func TestSentimentServesBothLanguagesFromOneDigest(t *testing.T) {
	machine, mux := sentimentFixture(t, sentimentEnv(), func(map[string]any) *http.Response {
		return modelReply(`[{"symbol":"CL","bias":"bullish","points":[{"tone":"bullish","text":"库存下降","textEn":"Inventories fell"}],
			"themes":["库存"],"themesEn":["Inventories"],"posts":[{"i":0,"tone":"bullish","gist":"原油库存下降","gistEn":"Crude inventories fell","onTopic":true}]},
			{"symbol":"ES","bias":"neutral","points":[],"themes":[],"posts":[]}]`)
	})
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, sentimentBody("https://example.com/p", 1)); w.Code != http.StatusAccepted {
		t.Fatal(w.Code, w.Body.String())
	}
	idle(t)
	stored := invoke(mux, "GET", "/api/sentiment", nil, "", "owner", "").Body.String()
	if strings.Contains(stored, "textEn") || strings.Contains(stored, "gistEn") ||
		!strings.Contains(stored, "Inventories fell") || !strings.Contains(stored, "Crude inventories fell") {
		t.Fatal(stored)
	}
	zh := invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "").Body.String()
	if !strings.Contains(zh, "库存下降") || !strings.Contains(zh, "原油库存下降") || strings.Contains(zh, "Inventories fell") {
		t.Fatal(zh)
	}
}
