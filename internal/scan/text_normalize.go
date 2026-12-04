package scan

import (
	"strings"
	"unicode"
)

// Normalization changes only the rule input, preserving the original display text.
func normalizeCommentText(value string) string {
	normalized := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || r == '\u115f' || r == '\u1160' || r == '\u3164' || r == '\uffa0' {
			return -1
		}
		if r >= '！' && r <= '～' {
			r -= 0xfee0
		}
		if mapped, ok := traditionalForms[r]; ok {
			return mapped
		}
		switch r {
		case '\u3000':
			return ' '
		case '￥', '﹩':
			return '$'
		}
		if r > 127 && unicode.Is(unicode.Nd, r) {
			for _, span := range unicode.Nd.R16 {
				if uint32(r) >= uint32(span.Lo) && uint32(r) <= uint32(span.Hi) && (uint32(r)-uint32(span.Lo))%uint32(span.Stride) == 0 {
					return '0' + rune((uint32(r)-uint32(span.Lo))/uint32(span.Stride)%10)
				}
			}
			for _, span := range unicode.Nd.R32 {
				if uint32(r) >= span.Lo && uint32(r) <= span.Hi && (uint32(r)-span.Lo)%span.Stride == 0 {
					return '0' + rune((uint32(r)-span.Lo)/span.Stride%10)
				}
			}
		}
		return r
	}, value)
	return joinSpacedDigits(normalized)
}

// Join separated singleton digits without consuming part of a multi-digit date or year.
func joinSpacedDigits(value string) string {
	r := []rune(value)
	var out strings.Builder
	for i := 0; i < len(r); {
		out.WriteRune(r[i])
		if r[i] >= '0' && r[i] <= '9' && (i == 0 || r[i-1] < '0' || r[i-1] > '9') && (i+1 == len(r) || r[i+1] < '0' || r[i+1] > '9') {
			for {
				j := i + 1
				for j < len(r) && unicode.IsSpace(r[j]) {
					j++
				}
				if j == i+1 || j >= len(r) || r[j] < '0' || r[j] > '9' || j+1 < len(r) && r[j+1] >= '0' && r[j+1] <= '9' {
					break
				}
				out.WriteRune(r[j])
				i = j
			}
		}
		i++
	}
	return out.String()
}

func hasVisibleCommentText(value string) bool {
	for _, r := range normalizeCommentText(value) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return true
		}
	}
	return false
}
func compactComment(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, value)
}
