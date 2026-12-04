package market

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"kairotrade/internal/core"
	"math"
	"net/http"
	"strconv"
	"time"
)

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func str(v any) string { s, _ := v.(string); return s }

func obj(v any) M { m, _ := v.(map[string]any); return m }

func arr(v any) []any { a, _ := v.([]any); return a }

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		n, e := x.Float64()
		return n, e == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
	}
	return 0, false
}

func n(v any) float64 { x, _ := number(v); return x }

// Match JSON.stringify for content-array keys shared with the existing cache.
func stringify(v any) []byte {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(v) != nil {
		return nil
	}
	encoded := bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'})
	output := make([]byte, 0, len(encoded))
	for i := 0; i < len(encoded); {
		if encoded[i] == '\\' && i+1 < len(encoded) {
			if encoded[i+1] == '\\' {
				output = append(output, encoded[i:i+2]...)
				i += 2
				continue
			}
			if i+6 <= len(encoded) && (string(encoded[i:i+6]) == `\u2028` || string(encoded[i:i+6]) == `\u2029`) {
				if encoded[i+5] == '8' {
					output = append(output, []byte("\u2028")...)
				} else {
					output = append(output, []byte("\u2029")...)
				}
				i += 6
				continue
			}
			output = append(output, encoded[i:i+2]...)
			i += 2
			continue
		}
		output = append(output, encoded[i])
		i++
	}
	return output
}

func hash(v any) string {
	h := sha256.Sum256(stringify(v))
	return hex.EncodeToString(h[:])
}

func validISO(v any) bool { _, e := time.Parse(time.RFC3339Nano, str(v)); return e == nil }

func parseISO(v any) time.Time { t, _ := time.Parse(time.RFC3339Nano, str(v)); return t }

func (s *Service) getJSON(ctx context.Context, target string, timeout time.Duration, out any, policy ...core.UpstreamCall) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := s.app.Client
	if len(policy) > 0 {
		client = s.app.Upstream().Client(client, policy[0])
	}
	status, e := core.FetchJSON(ctx, client, http.MethodGet, target, map[string]string{"User-Agent": "Mozilla/5.0", "Accept": "application/json"}, nil, out)
	if len(policy) > 0 && status == http.StatusTooManyRequests {
		return errOHLCVRateLimited
	}
	if len(policy) > 0 && status == http.StatusNotFound {
		return errDailyUnknown
	}
	if e != nil && (status < 200 || status >= 300) && status != 0 {
		return upstreamStatus{status, e}
	}
	return e
}

// upstreamStatus carries a non-2xx answer's status. Its message and unwrap chain are FetchJSON's own error, so a
// caller that logs, compares or unwraps the error sees exactly what it did before.
type upstreamStatus struct {
	code int
	err  error
}

func (e upstreamStatus) Error() string { return e.err.Error() }
func (e upstreamStatus) Unwrap() error { return e.err }

func errJSON(w http.ResponseWriter, status int, message string) {
	core.JSON(w, status, M{"error": message})
}

func query(r *http.Request, key, def string) (string, bool) {
	values, present := r.URL.Query()[key]
	if !present {
		return def, true
	}
	if len(values) != 1 {
		return "", false
	}
	return values[0], true
}

// Read limits apply before decoding source-controlled responses.
func readLimited(body io.Reader, limit int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(body, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, errors.New("SOURCE_TOO_LARGE")
	}
	return b, nil
}

func decimal(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
