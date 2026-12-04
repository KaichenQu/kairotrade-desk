package strategy

import (
	"encoding/json"
	"strconv"
)

const maxRenderedDefinitionBytes = 256 * 1024

// renderedDefinitionSize budgets jsonb's expanded numbers and separator spaces.
// Marshal's string escaping is conservative: jsonb may print some escapes raw.
func renderedDefinitionSize(def Definition) (int, error) {
	raw, err := json.Marshal(def)
	if err != nil {
		return 0, err
	}
	size := len(raw)
	inString, escaped := false, false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inString {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
		case c == ',' || c == ':':
			size++
		case c == '-' || (c >= '0' && c <= '9'):
			end := i + 1
			for end < len(raw) && ((raw[end] >= '0' && raw[end] <= '9') || raw[end] == '.' || raw[end] == 'e' || raw[end] == 'E' || raw[end] == '+' || raw[end] == '-') {
				end++
			}
			value, err := strconv.ParseFloat(string(raw[i:end]), 64)
			if err != nil {
				return 0, err
			}
			size += len(strconv.FormatFloat(value, 'f', -1, 64)) - (end - i)
			i = end - 1
		}
	}
	return size, nil
}
