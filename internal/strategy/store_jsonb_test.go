package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"kairotrade/internal/core"
)

// jsonbJSON expands exponents exactly and uses jsonb object/array spacing.
func jsonbJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	var render func(any) string
	render = func(value any) string {
		switch v := value.(type) {
		case json.Number:
			mantissa, exponent, found := strings.Cut(v.String(), "e")
			if !found {
				return v.String()
			}
			power, err := strconv.Atoi(exponent)
			if err != nil {
				t.Fatal(err)
			}
			sign := ""
			if strings.HasPrefix(mantissa, "-") {
				sign, mantissa = "-", mantissa[1:]
			}
			whole, fractional, _ := strings.Cut(mantissa, ".")
			digits, point := whole+fractional, len(whole)+power
			if point <= 0 {
				return sign + "0." + strings.Repeat("0", -point) + digits
			}
			if point >= len(digits) {
				return sign + digits + strings.Repeat("0", point-len(digits))
			}
			return sign + digits[:point] + "." + digits[point:]
		case []any:
			parts := make([]string, len(v))
			for i, item := range v {
				parts[i] = render(item)
			}
			return "[" + strings.Join(parts, ", ") + "]"
		case map[string]any:
			keys := make([]string, 0, len(v))
			for key := range v {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, key := range keys {
				encoded, _ := json.Marshal(key)
				parts = append(parts, string(encoded)+": "+render(v[key]))
			}
			return "{" + strings.Join(parts, ", ") + "}"
		default:
			encoded, _ := json.Marshal(v)
			return string(encoded)
		}
	}
	return []byte(render(decoded))
}

func TestDraftJSONBRoundTrip(t *testing.T) {
	d := simple()
	abs := expr("if", expr("or", expr(">", "close", float64(0)), expr("or", expr(">", expr("*", "close", 1e300), float64(0)), expr(">", expr("/", 1e-300, "close"), float64(0)))), "close", expr("-", float64(0), "close"))
	for i := 0; i < 64; i++ {
		d.Series = append(d.Series, Series{Name: fmt.Sprintf("abs_%d", i), Type: "number", Expr: expr("+", abs, abs)})
	}
	compact, _ := json.Marshal(d)
	d.Source.Copyright = strings.Repeat("x", MaxDocumentBytes-len(compact)-100)
	compact, _ = json.Marshal(d)
	expanded := jsonbJSON(t, d)
	if !Validate(d).OK() || len(compact) < MaxDocumentBytes-100 || len(expanded) <= MaxDocumentBytes {
		t.Fatal(len(compact), len(expanded), Validate(d))
	}
	t.Logf("canonical=%d jsonb=%d", len(compact), len(expanded))
	var saved map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/v1/strategy_signals" {
			_, _ = w.Write([]byte("[]"))
			return
		}
		if r.Method == "POST" {
			decoder := json.NewDecoder(r.Body)
			decoder.UseNumber()
			if err := decoder.Decode(&saved); err != nil {
				t.Error(err)
			}
			saved["id"] = "draft"
			metadata := map[string]any{}
			selection := r.URL.Query().Get("select")
			if strings.Contains(selection, "definition") || strings.Contains(selection, "*") {
				t.Error("insert must return only metadata", selection)
			}
			for _, key := range strings.Split(selection, ",") {
				metadata[key] = saved[key]
			}
			_, _ = w.Write(jsonbJSON(t, []any{metadata}))
			return
		}
		_, _ = w.Write(jsonbJSON(t, []any{saved}))
	}))
	defer server.Close()
	store := NewStore(&core.App{Client: server.Client(), Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture"}})
	row, err := store.CreateDraft(context.Background(), "test", d, "owner")
	if err != nil || row.ID != "draft" || row.Definition.Source.Copyright != d.Source.Copyright {
		t.Fatal(row.ID, err)
	}
	rows, err := store.List(context.Background())
	if err != nil || len(rows) != 1 || !Validate(rows[0].Definition).OK() {
		t.Fatal(len(rows), err)
	}
	service, _, _ := serviceFixture(t)
	service.store = store
	status, detail := callAPI(t, service, "GET", "/api/strategies/test", "", core.User{ID: "owner"})
	if status != 200 || detail["slug"] != "test" {
		t.Fatal(status, detail)
	}
	oversized := d
	oversized.Source.Copyright += strings.Repeat("x", 101)
	if _, err := Decode(jsonbJSON(t, oversized)); err == nil {
		t.Fatal("canonical size limit bypassed")
	}
}

func TestDefinitionExpandedSubnormalNumbers(t *testing.T) {
	d := simple()
	for i := 0; i < 3200; i++ {
		d.Params[fmt.Sprintf("p%d", i)] = float64(5e-324)
	}
	canonical, _ := json.Marshal(d)
	expanded := jsonbJSON(t, d)
	if !Validate(d).OK() || len(canonical) > MaxDocumentBytes || len(expanded) < 1<<20 {
		t.Fatal(len(canonical), len(expanded), Validate(d))
	}
	decoded, err := Decode(expanded)
	if err == nil {
		t.Fatal("oversized database rendering decoded", Validate(decoded))
	}
	s, store, _ := importFixture(t)
	conflicts := &conflictingDraftStore{repository: store, always: true}
	s.store = conflicts
	s.SetImporter(func(context.Context, string) (ImportResult, error) { return ImportResult{Definition: d}, nil })
	status, out := callAPI(t, s, "POST", "/api/strategies/import", importBody(`strategy("Test")`, nil), core.User{ID: "owner"})
	if status != 422 || out["code"] != "invalid_definition" || conflicts.attempts != 0 || len(store.rows) != 1 {
		t.Fatal(status, out, conflicts.attempts)
	}
	t.Logf("canonical=%d jsonb=%d", len(canonical), len(expanded))
}

func largestRenderedDefinition(t *testing.T) Definition {
	t.Helper()
	const limit = 256 * 1024
	d := simple()
	d.Source = Source{}
	for i := 0; i < 700; i++ {
		d.Params[fmt.Sprintf("p%d", i)] = float64(1e-300)
	}
	d.Params["padding"] = float64(1)
	padding := limit - len(jsonbJSON(t, d))
	delete(d.Params, "padding")
	d.Params["padding"+strings.Repeat("x", padding)] = float64(1)
	size, err := renderedDefinitionSize(d)
	if err != nil || size != limit || len(jsonbJSON(t, d)) != size || !Validate(d).OK() {
		t.Fatal(size, err, Validate(d))
	}
	return d
}

func TestStoreLists300LargestRenderedDefinitions(t *testing.T) {
	d := largestRenderedDefinition(t)
	template := jsonbJSON(t, Strategy{ID: "row-000", Slug: "row-000", Name: d.Name, Definition: d, Status: "draft", Visibility: "private"})
	var mu sync.Mutex
	offsets := []int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		offset, _ := strconv.Atoi(q.Get("offset"))
		if q.Get("limit") != "100" || q.Get("order") != "slug.asc" {
			t.Error("unsafe definition page", q)
		}
		mu.Lock()
		offsets = append(offsets, offset)
		mu.Unlock()
		_, _ = w.Write([]byte("["))
		for i := offset; i < min(offset+100, 300); i++ {
			if i > offset {
				_, _ = w.Write([]byte(", "))
			}
			_, _ = w.Write(bytes.ReplaceAll(template, []byte("row-000"), []byte(fmt.Sprintf("row-%03d", i))))
		}
		_, _ = w.Write([]byte("]"))
	}))
	defer server.Close()
	store := NewStore(&core.App{Client: server.Client(), Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture"}})
	rows, err := store.List(context.Background())
	if err != nil || len(rows) != 300 {
		t.Fatal(len(rows), err)
	}
	for i, row := range rows {
		if row.Slug != fmt.Sprintf("row-%03d", i) {
			t.Fatal("missing or duplicate row", i, row.Slug)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(offsets, []int{0, 100, 200, 300}) {
		t.Fatal(offsets)
	}
	t.Logf("definition=%d row=%d page=%d", len(jsonbJSON(t, d)), len(template), 100*len(template)+2*99+2)
}

func TestImportRenderedDefinitionLimit(t *testing.T) {
	for _, extra := range []int{0, 1} {
		d := largestRenderedDefinition(t)
		d.Name += strings.Repeat("x", extra)
		s, store, _ := importFixture(t)
		conflicts := &conflictingDraftStore{repository: store, always: true}
		if extra > 0 {
			s.store = conflicts
		}
		s.SetImporter(func(context.Context, string) (ImportResult, error) { return ImportResult{Definition: d}, nil })
		status, out := callAPI(t, s, "POST", "/api/strategies/import", importBody(`strategy("Test")`, nil), core.User{ID: "owner"})
		if extra == 0 {
			if status != 200 || len(store.rows) != 2 {
				t.Fatal(status, out)
			}
		} else {
			raw, _ := json.Marshal(out)
			if status != 422 || string(raw) != `{"code":"invalid_definition","errors":[{"en":"The strategy definition is invalid.","zh":"策略定义无效。"}]}` || conflicts.attempts != 0 || len(store.rows) != 1 {
				t.Fatal(status, out, conflicts.attempts)
			}
		}
	}
}
