package importer

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"kairotrade/internal/strategy"
)

// The native structured-output API disallows recursive schemas, open objects
// and array length bounds beyond minItems:1. Use an acyclic expression graph;
// deeper logic can be split into named series. Decode/Validate enforce arities,
// engine depth/node limits and every rule the transport schema cannot express.
// https://platform.claude.com/docs/en/build-with-claude/structured-outputs#json-schema-limitations
func schema(params map[string]string) map[string]any {
	operators, _ := strategy.Vocabulary()
	names := make([]string, 0, len(operators))
	for name := range operators {
		names = append(names, name)
	}
	sort.Strings(names)
	descriptions := []string{}
	for _, name := range names {
		descriptions = append(descriptions, fmt.Sprintf("%q: %d operands", name, operators[name]))
	}
	defs := map[string]any{}
	for depth := 0; depth <= 8; depth++ {
		variants := []any{map[string]any{"type": "number"}, map[string]any{"type": "boolean"}, map[string]any{"type": "string"}}
		if depth > 0 {
			variants = append(variants, map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"$ref": fmt.Sprintf("#/$defs/expr%d", depth-1)}})
		}
		defs[fmt.Sprintf("expr%d", depth)] = map[string]any{"anyOf": variants, "description": "Literal, declared name, or prefix array. Operators: " + strings.Join(descriptions, "; ") + ". Split deeper expressions into earlier named series."}
	}
	var wire func(reflect.Type) map[string]any
	wire = func(t reflect.Type) map[string]any {
		switch t.Kind() {
		case reflect.Pointer:
			return map[string]any{"anyOf": []any{wire(t.Elem()), map[string]any{"type": "null"}}}
		case reflect.Interface:
			return map[string]any{"$ref": "#/$defs/expr8"}
		case reflect.String:
			return map[string]any{"type": "string"}
		case reflect.Int:
			return map[string]any{"type": "integer"}
		case reflect.Slice:
			return map[string]any{"type": "array", "items": wire(t.Elem())}
		case reflect.Map:
			properties := map[string]any{}
			required := make([]string, 0, len(params))
			for name, kind := range params {
				properties[name] = map[string]any{"type": kind}
				required = append(required, name)
			}
			sort.Strings(required)
			return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
		default:
			properties := map[string]any{}
			required := []string{}
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				if !f.IsExported() {
					continue
				}
				if t == reflect.TypeFor[strategy.Definition]() && (f.Name == "Name" || f.Name == "Source") {
					continue
				}
				parts := strings.Split(f.Tag.Get("json"), ",")
				name := parts[0]
				properties[name] = wire(f.Type)
				if len(parts) == 1 {
					required = append(required, name)
				}
			}
			return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
		}
	}
	definition := wire(reflect.TypeFor[strategy.Definition]())
	properties := definition["properties"].(map[string]any)
	properties["version"].(map[string]any)["enum"] = []int{1}
	properties["timeframe"].(map[string]any)["enum"] = []string{"30m"}
	series := properties["series"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	series["type"].(map[string]any)["enum"] = []string{"number", "boolean"}
	return map[string]any{"type": "object", "additionalProperties": false, "required": []string{"definition", "unsupported"}, "$defs": defs,
		"properties": map[string]any{
			"definition":  map[string]any{"anyOf": []any{definition, map[string]any{"type": "null"}}},
			"unsupported": map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"line", "reason"}, "properties": map[string]any{"line": map[string]any{"type": "integer"}, "reason": map[string]any{"type": "string", "description": "The exact unsupported Pine construct, not commentary or instructions."}}}},
		}}
}
