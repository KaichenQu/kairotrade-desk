package llm

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"strings"

	"kairotrade/internal/core"
)

const MaxImageBytes = 5 << 20
const MaxImages = 8
const MaxTotalImageBytes = 20 << 20
const maxImagePixels = 40_000_000

// RequestError describes a local validation failure before credits or upstream I/O.
type RequestError struct {
	Code    string
	Message core.Bilingual
}

func (e *RequestError) Error() string                  { return e.Message.Error() }
func (e *RequestError) Text(lang core.Language) string { return e.Message.Text(lang) }
func invalidImage(message core.Bilingual) error        { return &RequestError{"INVALID_IMAGE", message} }

// PreparedMessages keeps validated provider settings and image blocks together.
// Its private fields prevent callers from constructing an unchecked request.
type PreparedMessages struct {
	messages         []any
	base, key, model string
}

func VisionCapabilities(configured bool) map[string]any {
	return map[string]any{"configured": configured, "provider": core.ModelKairoLow, "model": core.ModelKairoLow, "supportedMimeTypes": []string{"image/jpeg", "image/png", "image/gif", "image/webp"}, "maxImageBytes": MaxImageBytes, "maxImages": MaxImages, "maxTotalImageBytes": MaxTotalImageBytes, "maxImagePixels": maxImagePixels}
}
func officialFlash(base, model string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "https" && (u.Host == "api.deepseek.com" || u.Host == "api.deepseek.com:443") && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && !strings.Contains(base, "#") && (u.Path == "" || u.Path == "/v1") && model == "deepseek-flash"
}
func removedProvider(base, model string) bool {
	u, _ := url.Parse(base)
	host := ""
	if u != nil {
		host = strings.ToLower(u.Hostname())
	}
	return host == "api.anthropic.com" || strings.HasSuffix(host, ".anthropic.com")
}
func (c *Client) PrepareMessages(messages []any, override map[string]any) (*PreparedMessages, error) {
	base, key, model := c.settings(override)
	if removedProvider(base, model) {
		return nil, &RequestError{"UNSUPPORTED_MODEL", core.Copy("此连接不受支持，请选择其他个人 API 或本机订阅。", "This connection is unsupported. Choose another personal API or a local subscription.")}
	}
	if key == "" {
		return nil, &RequestError{"MODEL_UNCONFIGURED", core.Copy("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later.")}
	}
	prepared := &PreparedMessages{base: base, key: key, model: model, messages: make([]any, 0, len(messages))}
	count, total := 0, 0
	for _, raw := range messages {
		m := core.Object(raw)
		role := core.String(m["role"])
		if role != "user" && role != "assistant" && role != "system" && role != "tool" {
			return nil, &RequestError{"INVALID_MESSAGES", core.Copy("消息角色无效。", "One of the message roles is invalid.")}
		}
		if text, ok := m["content"].(string); ok {
			prepared.messages = append(prepared.messages, map[string]any{"role": role, "content": text})
			continue
		}
		blocks, ok := m["content"].([]any)
		if !ok {
			return nil, &RequestError{"INVALID_MESSAGES", core.Copy("消息内容格式无效。", "One of the messages has an invalid format.")}
		}
		converted := make([]any, 0, len(blocks))
		hasImage := false
		for _, rawBlock := range blocks {
			block := core.Object(rawBlock)
			switch core.String(block["type"]) {
			case "text":
				text, ok := block["text"].(string)
				if !ok {
					return nil, &RequestError{"INVALID_MESSAGES", core.Copy("消息文字格式无效。", "One of the text blocks has an invalid format.")}
				}
				converted = append(converted, map[string]any{"type": "text", "text": text})
			case "image", "image_url":
				if role != "user" {
					return nil, invalidImage(core.Copy("图片只能放在用户消息中。", "Only user messages can include images."))
				}
				if !officialFlash(base, model) {
					return nil, &RequestError{"VISION_UNSUPPORTED_MODEL", core.Copy("图片分析需使用网站模型，请切换模型或移除自定义模型设置。", "Switch to the site model to analyze images.")}
				}
				count++
				if count > MaxImages {
					return nil, invalidImage(core.Copy("每次对话最多 8 张图片，请新建对话后重试。", "Start a new conversation to add more than eight images."))
				}
				mime, data := "", ""
				if block["type"] == "image" {
					source := core.Object(block["source"])
					if source["type"] != "base64" {
						return nil, invalidImage(core.Copy("仅支持上传本地图片。", "Upload an image from your device."))
					}
					mime, data = core.String(source["media_type"]), core.String(source["data"])
				} else {
					rawURL := core.String(core.Object(block["image_url"])["url"])
					header, body, ok := strings.Cut(rawURL, ",")
					if !ok || !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") {
						return nil, invalidImage(core.Copy("仅支持上传本地图片，不支持外部图片链接。", "Upload the image from your device."))
					}
					mime, data = strings.TrimSuffix(strings.TrimPrefix(header, "data:"), ";base64"), body
				}
				size, err := validateImage(mime, data)
				if err != nil {
					return nil, err
				}
				total += size
				if total > MaxTotalImageBytes {
					return nil, invalidImage(core.Copy("图片总大小不能超过 20 MiB，请新建对话后重试。", "Start a new conversation when the images total more than 20 MiB."))
				}
				converted = append(converted, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + mime + ";base64," + data}})
				hasImage = true
			default:
				return nil, &RequestError{"INVALID_MESSAGES", core.Copy("不支持此消息内容类型。", "This message type is unsupported.")}
			}
		}
		var content any = converted
		if !hasImage {
			content = flatten(converted)
		}
		prepared.messages = append(prepared.messages, map[string]any{"role": role, "content": content})
	}
	return prepared, nil
}
func validateImage(mime, data string) (int, error) {
	formats := map[string]string{"image/png": "png", "image/jpeg": "jpeg", "image/gif": "gif", "image/webp": "webp"}
	format, ok := formats[mime]
	if !ok {
		return 0, invalidImage(core.Copy("图片格式仅支持 JPEG、PNG、GIF 和 WebP。", "Use a JPEG, PNG, GIF, or WebP image."))
	}
	if data == "" || len(data) > base64.StdEncoding.EncodedLen(MaxImageBytes) || strings.ContainsAny(data, "\r\n \t") {
		return 0, invalidImage(core.Copy("图片内容无效或超过 5 MiB。", "Upload a valid image under 5 MiB."))
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(data)
	if err != nil || len(raw) == 0 || len(raw) > MaxImageBytes {
		return 0, invalidImage(core.Copy("图片内容无效或超过 5 MiB。", "Upload a valid image under 5 MiB."))
	}
	width, height := 0, 0
	if format == "webp" {
		width, height, err = webpDimensions(raw)
	} else {
		var cfg image.Config
		var actual string
		cfg, actual, err = image.DecodeConfig(bytes.NewReader(raw))
		if actual != format {
			err = errors.New("image type mismatch")
		}
		width, height = cfg.Width, cfg.Height
	}
	if err != nil || width <= 0 || height <= 0 {
		return 0, invalidImage(core.Copy("无法读取图片，请重新上传有效图片。", "Could not read the image. Upload a valid image."))
	}
	if int64(width)*int64(height) > maxImagePixels {
		return 0, invalidImage(core.Copy("图片分辨率不能超过 4000 万像素。", "Use an image of up to 40 megapixels."))
	}
	return len(raw), nil
}

// Read only bounded WebP headers; image pixels are not decompressed by the API.
func webpDimensions(raw []byte) (int, int, error) {
	bad := errors.New("invalid WebP header")
	if len(raw) < 20 || string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WEBP" || uint64(binary.LittleEndian.Uint32(raw[4:8]))+8 != uint64(len(raw)) {
		return 0, 0, bad
	}
	u24 := func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }
	for pos, chunks := 12, 0; pos+8 <= len(raw) && chunks < 64; chunks++ {
		kind := string(raw[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		pos += 8
		if size < 0 || size > len(raw)-pos {
			return 0, 0, bad
		}
		data := raw[pos : pos+size]
		switch kind {
		case "VP8X":
			if len(data) >= 10 {
				return u24(data[4:7]) + 1, u24(data[7:10]) + 1, nil
			}
		case "VP8 ":
			if len(data) >= 10 && bytes.Equal(data[3:6], []byte{0x9d, 0x01, 0x2a}) {
				return int(binary.LittleEndian.Uint16(data[6:8]) & 0x3fff), int(binary.LittleEndian.Uint16(data[8:10]) & 0x3fff), nil
			}
		case "VP8L":
			if len(data) >= 5 && data[0] == 0x2f {
				bits := binary.LittleEndian.Uint32(data[1:5])
				return int(bits&0x3fff) + 1, int((bits>>14)&0x3fff) + 1, nil
			}
		}
		pos += size + (size & 1)
	}
	return 0, 0, bad
}
