package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

const imagePNGFixture = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aU3sAAAAASUVORK5CYII="

func visionDecoded(t *testing.T, out *httptest.ResponseRecorder) M {
	t.Helper()
	var value M
	if err := json.Unmarshal(out.Body.Bytes(), &value); err != nil {
		t.Fatal(err, out.Body.String())
	}
	return value
}

func visionMessage(data string) []any {
	return []any{M{"role": "user", "content": []any{M{"type": "image", "source": M{"type": "base64", "media_type": "image/png", "data": data}}}}}
}
func TestChatImageValidationBeforeCreditsAndNetwork(t *testing.T) {
	cases := []M{
		{"messages": visionMessage("invalid-base64")},
		{"messages": []any{M{"role": "assistant", "content": core.Object(visionMessage(imagePNGFixture)[0])["content"]}}},
		{"messages": []any{M{"role": "user", "content": []any{M{"type": "image_url", "image_url": M{"url": "https://external.example/image.png"}}}}}},
		{"messages": visionMessage(imagePNGFixture), "llm": M{"baseUrl": "https://api.deepseek.com", "apiKey": "dummy", "model": "deepseek-v4-pro"}},
		{"messages": visionMessage(imagePNGFixture), "llm": M{"baseUrl": "http://localhost:11434/v1", "apiKey": "dummy", "model": "deepseek-flash"}},
	}
	for i, body := range cases {
		s, mux := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("invalid image reached network"); return nil, nil })
		setQuotaDecision(s.app, func(context.Context, string, bool) (core.CreditDecision, error) {
			t.Fatal("invalid image checked credits")
			return core.CreditDecision{}, nil
		})
		observeSettlement(s.app, func(context.Context, string, bool, bool) { t.Fatal("invalid image charged") })
		out := invoke(mux, "POST", "/api/chat", body, "alice")
		if out.Code != 400 {
			t.Fatal(i, out.Code, out.Body.String())
		}
		code := core.String(visionDecoded(t, out)["code"])
		if code != "INVALID_IMAGE" && code != "VISION_UNSUPPORTED_MODEL" {
			t.Fatal(i, code)
		}
	}
}
func TestImageUsesDeepSeekQuotaAndLegacyModelAliasCannotSelectOtherProvider(t *testing.T) {
	charged, checked := 0, 0
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		var body M
		json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Host != "api.deepseek.com" || body["model"] != "deepseek-flash" {
			t.Fatal("request used another provider", r.URL, body["model"])
		}
		blocks := core.Array(core.Object(core.Array(body["messages"])[1])["content"])
		if len(blocks) != 1 || core.Object(blocks[0])["type"] != "image_url" {
			t.Fatal("image dropped", blocks)
		}
		return textStream("图表分析"), nil
	})
	setQuotaDecision(s.app, func(_ context.Context, id string, deep bool) (core.CreditDecision, error) {
		checked++
		if id != "alice" || !deep {
			t.Fatal("wrong quota")
		}
		return core.CreditDecision{Allowed: true, WithinFree: true}, nil
	})
	observeSettlement(s.app, func(_ context.Context, id string, deep, free bool) {
		charged++
		if id != "alice" || !deep || !free {
			t.Fatal("wrong image charge")
		}
	})
	out := invoke(mux, "POST", "/api/chat", M{"messages": visionMessage(imagePNGFixture), "model": "claude"}, "alice")
	if out.Code != 200 || !strings.Contains(out.Body.String(), "图表分析") || checked != 1 || charged != 1 {
		t.Fatal(out.Code, out.Body.String(), checked, charged)
	}
}
func TestCapabilitiesExposeBoundedFlashVisionWithoutSecrets(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) { return mockResponse(`{"status":"ok"}`), nil })
	for _, configured := range []bool{true, false} {
		if !configured {
			s.app.Env["DEEPSEEK_SIGNAL_MODEL"] = "deepseek-v4-pro"
		}
		out := invoke(mux, "GET", "/api/research/capabilities", nil, "alice")
		vision := core.Object(visionDecoded(t, out)["vision"])
		if vision["configured"] != configured || vision["model"] != "kairo-low" || core.Number(vision["maxImageBytes"]) != 5<<20 || len(core.Array(vision["supportedMimeTypes"])) != 4 {
			t.Fatal(vision)
		}
		if strings.Contains(out.Body.String(), "fake") {
			t.Fatal("capability exposed a key")
		}
	}
}
