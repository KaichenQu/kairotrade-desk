package terminal

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode"

	"kairotrade/internal/ai"
	"kairotrade/internal/core"
	"kairotrade/internal/localmodel"
	"kairotrade/knowledge"
)

type Event struct {
	Text    string `json:"text"`
	Phase   string `json:"phase"`
	Message string `json:"message"`
	Warning string `json:"warning"`
	Error   string `json:"error"`
}

type Runtime struct {
	base, secret string
	server       *http.Server
	client       *http.Client
	cache        *core.Cache
	cancel       context.CancelFunc
	local        *localmodel.Service
}

func StartRuntime(parent context.Context, store *Store, config Config) (*Runtime, error) {
	return startRuntime(parent, store, config, nil)
}

func startRuntime(parent context.Context, store *Store, config Config, upstream *http.Client) (*Runtime, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, core.Copy("无法启动本机授权回调", "Could not start the local sign-in callback.")
	}
	secret, err := opaqueID()
	if err != nil {
		listener.Close()
		return nil, err
	}
	base := "http://" + listener.Addr().String()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	files, err := fs.Sub(knowledge.Files, "patrol-l1")
	if err != nil {
		listener.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 20 * time.Second
	client := &http.Client{Transport: transport, Timeout: 130 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	app := &core.App{Root: store.Root, KnowledgeFS: files, Client: client, Cache: core.NewCache(""), Env: map[string]string{
		"NODE_ENV": "development", "HOST": "127.0.0.1", "PORT": port,
		"KAIRO_LOCAL_SUBSCRIPTIONS": "true", "PUBLIC_APP_URL": base, "PUBLIC_API_URL": base,
	}}
	if upstream != nil {
		app.Client = upstream
	}
	api := http.NewServeMux()
	local := localmodel.New(app)
	if config.ClaudeIdentity != "" {
		if err := local.RestoreClaudeBinding(config.Owner, config.ClaudeIdentity); err != nil {
			cancel()
			listener.Close()
			app.Cache.Close()
			return nil, err
		}
	}
	ai.NewWithLocalModels(app, local).Register(api)
	guard := runtimeHandler(api, config.Owner, secret, listener.Addr().String())
	server := &http.Server{Handler: guard, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16384, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() { _ = server.Serve(listener) }()
	return &Runtime{base: base, secret: secret, server: server, client: client, cache: app.Cache, cancel: cancel, local: local}, nil
}

// The browser can reach only the PKCE callback. CLI API calls require an ephemeral
// capability and receive a local profile identity, never a client-supplied owner.
func runtimeHandler(api http.Handler, owner, secret, host string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		remote, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || remote != "127.0.0.1" || r.Host != host {
			http.Error(w, "Forbidden", 403)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/api/local-model/callback" {
			api.ServeHTTP(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+secret)) != 1 {
			http.Error(w, "Forbidden", 403)
			return
		}
		allowed := r.URL.Path == "/api/chat" || r.URL.Path == "/api/research/run" || strings.HasPrefix(r.URL.Path, "/api/local-model/")
		if !allowed {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		api.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), core.User{ID: owner})))
	})
}

func (r *Runtime) Close() {
	r.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = r.server.Shutdown(ctx)
	_ = r.server.Close()
	r.client.CloseIdleConnections()
	_ = r.cache.Close()
}

func (r *Runtime) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var data []byte
	var err error
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.secret)
	req.Header.Set("Origin", r.base)
	req.Header.Set("Accept-Language", core.ContextLanguage(ctx).Text("zh-CN", "en"))
	req.Header.Set("Content-Type", "application/json")
	return r.client.Do(req)
}

func (r *Runtime) JSON(ctx context.Context, method, path string) (map[string]any, error) {
	response, err := r.request(ctx, method, path, nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var value map[string]any
	if err := json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&value); err != nil {
		return nil, core.Copy("本机服务返回格式无效", "The local service returned an invalid response.")
	}
	if response.StatusCode != 200 {
		if message, ok := value["error"].(string); ok {
			return nil, errors.New(safeText(message))
		}
		return nil, fmt.Errorf(core.ContextLanguage(ctx).Text("本机请求失败：HTTP %d", "Local request failed (HTTP %d)."), response.StatusCode)
	}
	return value, nil
}

func (r *Runtime) Stream(ctx context.Context, path string, body any, onEvent func(Event)) (string, error) {
	response, err := r.request(ctx, "POST", path, body)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		var value map[string]any
		_ = json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&value)
		if message, ok := value["error"].(string); ok {
			return "", errors.New(safeText(message))
		}
		return "", fmt.Errorf(core.ContextLanguage(ctx).Text("请求失败：HTTP %d", "Request failed (HTTP %d)."), response.StatusCode)
	}
	return readStream(ctx, response.Body, path == "/api/research/run", onEvent)
}

func readStream(ctx context.Context, body io.Reader, research bool, onEvent func(Event)) (string, error) {
	scanner := bufio.NewScanner(io.LimitReader(body, 16<<20))
	scanner.Buffer(make([]byte, 4096), 2<<20)
	var output strings.Builder
	complete := !research
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			if !complete || output.Len() == 0 {
				return "", core.Copy("回答未完成，未保存到会话", "The answer was incomplete and was not saved.")
			}
			return output.String(), nil
		}
		var event Event
		if json.Unmarshal([]byte(data), &event) != nil {
			return "", core.Copy("模型返回格式无效", "The model returned an invalid response.")
		}
		if event.Error != "" {
			return "", errors.New(safeText(event.Error))
		}
		if output.Len()+len(event.Text) > 1<<20 {
			return "", core.Copy("回答超过终端会话上限", "The answer exceeds the session limit.")
		}
		output.WriteString(event.Text)
		if event.Phase == "complete" {
			complete = true
		}
		if onEvent != nil {
			onEvent(event)
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", core.Copy("连接中断，未保存不完整回答", "The connection closed before the answer finished. The incomplete answer was discarded.")
}

func safeText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
}

func openBrowser(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "auth.openai.com" || u.User != nil {
		return core.Copy("授权地址无效", "The sign-in URL is invalid.")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", raw)
	case "linux":
		cmd = exec.CommandContext(ctx, "xdg-open", raw)
	default:
		return core.Copy("请手动打开上方授权链接", "Open the sign-in link above in your browser.")
	}
	cmd.Env = []string{}
	for _, name := range []string{"HOME", "PATH", "LANG", "DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd.Run()
}
