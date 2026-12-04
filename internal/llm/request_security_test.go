package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestStreamErrorsNeverExposeProviderDetailsOrAcceptCompletion(t *testing.T) {
	for _, payload := range []string{
		`{"type":"error","error":{"message":"private-provider-detail fixture-key"}}`,
		`{"error":{"message":"private-provider-detail fixture-key","type":"server_error"}}`,
	} {
		calls := 0
		c := fakeClient(func(*http.Request) (*http.Response, error) {
			calls++
			return response("data: " + payload + "\n\ndata: [DONE]\n\n"), nil
		})
		w := httptest.NewRecorder()
		err := c.Stream(context.Background(), w, "", nil, nil, nil)
		if err == nil || strings.Contains(err.Error(), "fixture-key") || strings.Contains(err.Error(), "private-provider-detail") || w.Body.Len() != 0 || calls != 1 {
			t.Fatalf("unsafe stream error: err=%v body=%s calls=%d", err, w.Body.String(), calls)
		}
	}
}

func TestSharedModelRequestRejectsUntrustedTargetsBeforeTransport(t *testing.T) {
	for _, mode := range []string{"", "production", "test"} {
		for _, endpoint := range []string{
			"http://api.deepseek.com/chat/completions",
			"https://127.0.0.1/chat/completions",
			"http://169.254.169.254/latest/meta-data",
			"https://[::1]/chat/completions",
			"https://localhost/chat/completions",
			"https://custom.example/chat/completions",
			"https://api.x.ai.attacker.example/v1/chat/completions",
			"https://api.deepseek.com.attacker.example/chat/completions",
			"https://api.deepseek.com./chat/completions",
			"https://user:dummy-secret@api.deepseek.com/chat/completions",
			"https://api.deepseek.com:8443/chat/completions",
			"https://api.deepseek.com:/chat/completions",
			"https://api.deepseek.com/chat/completions?redirect=private",
			"https://api.deepseek.com/chat/completions?",
			"https://api.deepseek.com/chat/completions#fragment",
			"https://api.deepseek.com/chat/completions#",
			"https://dashscope.aliyuncs.com.attacker.example/compatible-mode/v1/chat/completions",
			"https://workspace.cn-beijing.maas.aliyuncs.com.attacker.example/compatible-mode/v1/chat/completions",
			"https://workspace.invalid-region.maas.aliyuncs.com/compatible-mode/v1/chat/completions",
			"https://nested.workspace.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/chat/completions",
			"https://workspace.cn-beijing.maas.aliyuncs.com:8443/compatible-mode/v1/chat/completions",
			"https://dashscope-intl.aliyuncs.com/compatible-mode/v1/chat/completions?key=dummy-secret",
		} {
			c := New(&core.App{Env: map[string]string{"NODE_ENV": mode}, Client: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
				t.Fatal("untrusted model address reached transport")
				return nil, nil
			})}})
			_, err := c.request(context.Background(), endpoint, "dummy-secret", map[string]any{})
			if err == nil || !strings.Contains(err.Error(), "preset") || strings.Contains(err.Error(), "dummy-secret") {
				t.Fatal("model address was not safely rejected", mode, endpoint, err)
			}
		}
	}
}

func TestSharedModelRequestAllowsOnlyExactOfficialHTTPSHosts(t *testing.T) {
	for _, host := range []string{"api.x.ai", "api.deepseek.com", "api.openai.com", "openrouter.ai", "api.moonshot.cn", "api.moonshot.ai", "dashscope.aliyuncs.com", "dashscope-intl.aliyuncs.com", "fixture.cn-beijing.maas.aliyuncs.com", "fixture.cn-hongkong.maas.aliyuncs.com", "fixture.us-east-1.maas.aliyuncs.com", "fixture.ap-southeast-1.maas.aliyuncs.com", "fixture.ap-northeast-1.maas.aliyuncs.com"} {
		for _, port := range []string{"", ":443"} {
			calls := 0
			c := New(&core.App{Env: map[string]string{}, Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Scheme != "https" || r.URL.Host != host+port || r.Header.Get("Authorization") != "Bearer dummy-key" {
					t.Error("trusted model request changed destination or credential")
				}
				return response(`{}`), nil
			})}})
			res, err := c.request(context.Background(), "https://"+host+port+"/v1/chat/completions", "dummy-key", map[string]any{})
			if err != nil || calls != 1 {
				t.Fatal("official provider rejected", host, port, err, calls)
			}
			res.Body.Close()
		}
	}
}

func TestSharedModelRequestDoesNotFollowAnyRedirectOrMutateClientPolicy(t *testing.T) {
	for _, target := range []string{"http://127.0.0.1:8001/token", "https://attacker.example/collect", "https://api.openai.com/v1/chat/completions"} {
		calls, policyCalls := 0, 0
		client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls > 1 {
				t.Fatal("redirect target received a model request")
			}

			return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": []string{target}}, Body: io.NopCloser(strings.NewReader("redirect refused"))}, nil
		}), CheckRedirect: func(*http.Request, []*http.Request) error { policyCalls++; return nil }}
		c := New(&core.App{Env: map[string]string{}, Client: client})
		_, err := c.request(context.Background(), "https://api.deepseek.com/chat/completions", "dummy-key", map[string]any{})
		if err == nil || calls != 1 || policyCalls != 0 || client.CheckRedirect == nil {
			t.Fatal("shared redirect boundary not enforced", err, calls, policyCalls)
		}
		_ = client.CheckRedirect(nil, nil)
		if policyCalls != 1 {
			t.Fatal("request changed the shared caller's redirect policy")
		}
	}
}

func TestLocalCustomModelRequiresExplicitDevelopment(t *testing.T) {
	calls := 0
	c := New(&core.App{Env: map[string]string{"NODE_ENV": "development"}, Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "127.0.0.1:11434" || r.URL.Scheme != "http" {
			t.Error("local development model destination changed")
		}
		return response(`{}`), nil
	})}})
	res, err := c.request(context.Background(), "http://127.0.0.1:11434/v1/chat/completions", "dummy-key", map[string]any{})
	if err != nil || calls != 1 {
		t.Fatal("explicit development custom model rejected", err, calls)
	}
	res.Body.Close()
}
