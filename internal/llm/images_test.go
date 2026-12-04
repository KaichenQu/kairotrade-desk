package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

const testPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aU3sAAAAASUVORK5CYII="

func imageMessages(mime, data string) []any {
	return []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "图表"}, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": mime, "data": data}}}}}
}
func TestDeepSeekFlashImageProtocolPreservesEveryImageAndText(t *testing.T) {
	calls := 0
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://api.deepseek.com/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("x-api-key") != "" {
			t.Fatal("wrong provider request")
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "deepseek-flash" {
			t.Fatal(body["model"])
		}
		msgs := core.Array(body["messages"])
		if core.Object(msgs[0])["content"] != "prefix" {
			t.Fatal("system prefix lost")
		}
		blocks := core.Array(core.Object(msgs[1])["content"])
		if len(blocks) != 3 || core.Object(blocks[0])["text"] != "图表" || core.Object(blocks[2])["text"] != "保留文字" {
			t.Fatal("text or image dropped")
		}
		if core.String(core.Object(core.Object(blocks[1])["image_url"])["url"]) != "data:image/png;base64,"+testPNG {
			t.Fatal("image bytes changed")
		}
		return response("data: {\"choices\":[{\"delta\":{\"content\":\"图像分析\"}}]}\n\ndata: [DONE]\n\n"), nil
	})
	messages := imageMessages("image/png", testPNG)
	core.Object(messages[0])["content"] = append(core.Array(core.Object(messages[0])["content"]), map[string]any{"type": "text", "text": "保留文字"})
	w := httptest.NewRecorder()
	if err := c.Stream(context.Background(), w, "prefix", messages, nil, nil); err != nil || !strings.Contains(w.Body.String(), "图像分析") || calls != 1 {
		t.Fatal(err, calls, w.Body.String())
	}
}
func TestSupportedImageHeadersAndOpenAIDataURL(t *testing.T) {
	input := image.NewRGBA(image.Rect(0, 0, 2, 3))
	input.Set(0, 0, color.White)
	fixtures := map[string]func(*bytes.Buffer) error{
		"image/png":  func(b *bytes.Buffer) error { return png.Encode(b, input) },
		"image/jpeg": func(b *bytes.Buffer) error { return jpeg.Encode(b, input, nil) },
		"image/gif":  func(b *bytes.Buffer) error { return gif.Encode(b, input, nil) },
	}
	c := fakeClient(nil)
	for mime, encode := range fixtures {
		var b bytes.Buffer
		if err := encode(&b); err != nil {
			t.Fatal(err)
		}
		data := base64.StdEncoding.EncodeToString(b.Bytes())
		if _, err := c.PrepareMessages(imageMessages(mime, data), nil); err != nil {
			t.Fatal(mime, err)
		}
		raw := []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + mime + ";base64," + data}}}}}
		if _, err := c.PrepareMessages(raw, nil); err != nil {
			t.Fatal(mime, err)
		}
	}
	webp := "UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA"
	if _, err := c.PrepareMessages(imageMessages("image/webp", webp), nil); err != nil {
		t.Fatal("valid WebP header", err)
	}
}
func TestImageValidationRejectsInvalidBeforeTransport(t *testing.T) {
	c := fakeClient(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid image reached model transport")
		return nil, nil
	})
	cases := []struct{ mime, data string }{
		{"image/svg+xml", base64.StdEncoding.EncodeToString([]byte("<svg/>"))},
		{"image/png", "fixture"}, {"image/png", ""}, {"image/png", testPNG + "\n"}, {"image/jpeg", testPNG},
		{"image/png", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), MaxImageBytes+1))},
	}
	for _, item := range cases {
		if err := c.Stream(context.Background(), httptest.NewRecorder(), "", imageMessages(item.mime, item.data), nil, nil); err == nil {
			t.Fatal("invalid image accepted", item.mime)
		}
	}
	remote := []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://private.example/image.png"}}}}}
	if _, err := c.PrepareMessages(remote, nil); err == nil {
		t.Fatal("remote image accepted")
	}
	assistant := imageMessages("image/png", testPNG)
	core.Object(assistant[0])["role"] = "assistant"
	if _, err := c.PrepareMessages(assistant, nil); err == nil {
		t.Fatal("assistant image accepted")
	}
	many := imageMessages("image/png", testPNG)
	blocks := []any{}
	for i := 0; i < MaxImages+1; i++ {
		blocks = append(blocks, core.Array(core.Object(many[0])["content"])[1])
	}
	core.Object(many[0])["content"] = blocks
	if _, err := c.PrepareMessages(many, nil); err == nil {
		t.Fatal("too many images accepted")
	}
}
func TestImageLimitsBoundTotalAndDimensions(t *testing.T) {
	c := fakeClient(nil)
	raw, _ := base64.StdEncoding.DecodeString(testPNG)
	padded := append(raw, make([]byte, MaxImageBytes-len(raw))...)
	messages := imageMessages("image/png", base64.StdEncoding.EncodeToString(padded))
	block := core.Array(core.Object(messages[0])["content"])[1]
	core.Object(messages[0])["content"] = []any{block, block, block, block, block}
	if _, err := c.PrepareMessages(messages, nil); err == nil || !strings.Contains(err.Error(), "20 MiB") {
		t.Fatal("total limit missing", err)
	}
	var b bytes.Buffer
	// Alter only a valid IHDR and its checksum; reject before allocating its pixels.
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 40001))); err != nil {
		t.Fatal(err)
	}
	raw = b.Bytes()
	binary.BigEndian.PutUint32(raw[16:20], 1001)
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	if _, err := c.PrepareMessages(imageMessages("image/png", base64.StdEncoding.EncodeToString(raw)), nil); err == nil || !strings.Contains(core.ErrorText(core.Chinese, err), "4000 万") {
		t.Fatal("oversized image dimensions accepted", err)
	}
}
func TestVisionRequiresOfficialFlashButCustomTextRemainsAvailable(t *testing.T) {
	c := fakeClient(nil)
	for _, override := range []map[string]any{
		{"baseUrl": "https://api.deepseek.com", "apiKey": "test", "model": "deepseek-v4-pro"},
		{"baseUrl": "http://localhost:11434/v1", "apiKey": "test", "model": "deepseek-flash"},
		{"baseUrl": "https://api.openai.com/v1", "apiKey": "test", "model": "custom-text"},
	} {
		if _, err := c.PrepareMessages(imageMessages("image/png", testPNG), override); err == nil {
			t.Fatal("unverified vision override accepted")
		}
		if _, err := c.PrepareMessages([]any{map[string]any{"role": "user", "content": "text"}}, override); err != nil {
			t.Fatal("custom text changed", err)
		}
	}
	override := map[string]any{"baseUrl": "https://api.deepseek.com/v1", "apiKey": "test", "model": "deepseek-flash"}
	if _, err := c.PrepareMessages(imageMessages("image/png", testPNG), override); err != nil {
		t.Fatal(err)
	}
}
