package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONHelpersPreserveNumbersAndRejectTrailingInput(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"shares":9007199254740993,"missing":null}`))
	value, err := ReadJSON(request)
	if err != nil || value["shares"] != json.Number("9007199254740993") || value["missing"] != nil {
		t.Fatal(value, err)
	}
	for _, input := range []string{`{} {}`, `{} trailing`, `{`} {
		request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(input))
		if _, err := ReadJSON(request); err == nil {
			t.Fatal("accepted invalid request", input)
		}
	}
}

func TestFetchJSONPreservesRequestAndResponseContract(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("X-Test") != "value" || r.Header.Get("Content-Type") != "application/json" {
			t.Error(r.Method, r.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["headline"] != "AT&T 中文" {
			t.Error("request data changed", body, err)
		}
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"shares":9007199254740993,"price":1.25}`)
	}))
	defer provider.Close()
	var response map[string]any
	status, err := FetchJSON(context.Background(), provider.Client(), http.MethodPost, provider.URL, map[string]string{"X-Test": "value"}, map[string]any{"headline": "AT&T 中文"}, &response)
	if err != nil || status != 201 || response["shares"] != json.Number("9007199254740993") || response["price"] != json.Number("1.25") {
		t.Fatal(status, response, err)
	}
}

type brokenResponseWriter struct {
	header http.Header
	err    error
}

func (w brokenResponseWriter) Header() http.Header       { return w.header }
func (w brokenResponseWriter) WriteHeader(int)           {}
func (w brokenResponseWriter) Write([]byte) (int, error) { return 0, w.err }

func TestSSEFramesFlushAndPropagateDisconnectedWrites(t *testing.T) {
	recorder := httptest.NewRecorder()
	if err := SSE(recorder, map[string]any{"text": "中文"}); err != nil {
		t.Fatal(err)
	}
	if err := Done(recorder); err != nil {
		t.Fatal(err)
	}
	if !recorder.Flushed || recorder.Body.String() != "data: {\"text\":\"中文\"}\n\ndata: [DONE]\n\n" {
		t.Fatal(recorder.Body.String())
	}
	disconnected := errors.New("client disconnected")
	writer := brokenResponseWriter{make(http.Header), disconnected}
	if err := SSE(writer, map[string]any{"text": "x"}); !errors.Is(err, disconnected) {
		t.Fatal(err)
	}
	if err := Done(writer); !errors.Is(err, disconnected) {
		t.Fatal(err)
	}
}
