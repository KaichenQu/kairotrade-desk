package ai

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"kairotrade/internal/core"
)

func TestResearchCapabilitiesRequestLanguage(t *testing.T) {
	// Only an unavailable data service carries a detail, so the language check needs the failing health answer.
	for _, health := range []string{"ok", "down"} {
		checked := 0
		_, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
			return mockResponse(`{"status":"` + health + `"}`), nil
		})
		capabilitiesLanguage(t, mux, &checked)
		if health == "down" && checked != 5 {
			t.Fatal("unavailable data service details checked", checked)
		}
	}
}

func capabilitiesLanguage(t *testing.T, mux *http.ServeMux, checked *int) {
	t.Helper()
	for _, lang := range []string{"", "zh", "en", "zh-CN", "en-US", "unknown"} {
		w := invoke(mux, "GET", "/api/research/capabilities?lang="+lang, nil, "alice")
		if lang == "unknown" {
			if w.Code != 400 {
				t.Fatal(w.Code, w.Body.String())
			}
			continue
		}
		var value struct {
			Agents      []M `json:"agents"`
			Connections []M `json:"connections"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || value.Agents != nil || strings.Contains(w.Body.String(), `"team":`) {
			t.Fatal(w.Code, value)
		}
		// Connection details follow the request language: no Chinese in English, no lowercase English words in Chinese.
		for _, connection := range value.Connections {
			detail, ok := connection["detail"].(string)
			if !ok {
				continue
			}
			han := strings.ContainsFunc(detail, func(r rune) bool { return unicode.Is(unicode.Han, r) })
			chinese := core.LanguageForTag(lang) == core.Chinese
			if !chinese && han || chinese && (!han || lowercaseWord.MatchString(detail)) {
				t.Fatal(lang, connection)
			}
			*checked++
		}
	}
}

func TestResearchRejectsUnsupportedBodyLanguageUsingQueryLanguage(t *testing.T) {
	_, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid language reached the model")
		return nil, nil
	})
	w := invoke(mux, "POST", "/api/research/run?lang=zh-CN", M{"question": "Any news?", "lang": "fr"}, "alice")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "请选择有效的回答语言。") {
		t.Fatal(w.Code, w.Body.String())
	}
}

var lowercaseWord = regexp.MustCompile(`\b[a-z]{2,}\b`)

func TestResearchLanguageContract(t *testing.T) {
	for _, lang := range []string{"zh", "en", ""} {
		body := M{"question": "test", "lang": lang}
		input, err := ValidateResearch(body)
		if err != nil {
			t.Fatal(err)
		}
		prompt, _ := researchPrompt(input, M{})
		if lang != "zh" {
			if !strings.Contains(prompt, "Answer entirely in English") || strings.Contains(prompt, "始终用简体中文回答") {
				t.Fatal(prompt)
			}
		} else if input.Lang != "zh" {
			t.Fatal(input)
		}
	}
	if input, err := ValidateResearch(M{"question": "test"}); err != nil || input.Lang != "en" {
		t.Fatal(input, err)
	}
	for _, lang := range []any{"unknown", nil, 1, false} {
		if _, err := ValidateResearch(M{"question": "test", "lang": lang}); err == nil {
			t.Fatal("invalid language", lang)
		}
	}
}
func TestTranslationTooLongHasStableCode(t *testing.T) {
	_, mux := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("must reject before upstream"); return nil, nil })
	w := invoke(mux, "POST", "/api/translate", M{"text": strings.Repeat("a", 4001), "target": "en"}, "alice")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "TEXT_TOO_LONG") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestUnconfiguredModelUsesNeutralCopyInBothLanguages(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("must reject before upstream"); return nil, nil })
	delete(s.app.Env, "DEEPSEEK_API_KEY")
	for _, tc := range []struct {
		path    string
		status  int
		body    M
		english string
	}{
		{"/api/research/run", 503, M{"question": "test"}, "Research is temporarily unavailable. Please try again later."},
		{"/api/chat", 503, M{"messages": []any{M{"role": "user", "content": "test"}}}, "Chat is temporarily unavailable. Please try again later."},
		{"/api/translate", 400, M{"text": "test", "target": "en"}, "Translation is temporarily unavailable. Please try again later."},
	} {
		for _, lang := range []string{"", "zh", "en"} {
			delete(tc.body, "lang")
			if lang != "" {
				tc.body["lang"] = lang
			}
			w := invoke(mux, "POST", tc.path, tc.body, "alice")
			var value M
			if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
				t.Fatal(err)
			}
			message, _ := value["error"].(string)
			if w.Code != tc.status || value["code"] != "MODEL_UNCONFIGURED" || message == "" {
				t.Fatal(w.Code, value)
			}
			for _, forbidden := range []string{"deepseek", "openai", "provider", "api key", "balance", "密钥", "余额", "服务端"} {
				if strings.Contains(strings.ToLower(message), forbidden) {
					t.Fatal(message)
				}
			}
			if lang != "zh" {
				if message != tc.english {
					t.Fatal(value)
				}
			} else if !strings.Contains(message, "请稍后重试") {
				t.Fatal(value)
			}
		}
	}
}
