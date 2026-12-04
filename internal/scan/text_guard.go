package scan

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

func asciiLetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' }

// ruleSpans matches compacted words while retaining their original boundaries.
func ruleSpans(value string, rule *regexp.Regexp) [][2]int {
	var compact strings.Builder
	offsets := []int{}
	for at, r := range value {
		if unicode.IsSpace(r) {
			continue
		}
		compact.WriteRune(r)
		for i := 0; i < utf8.RuneLen(r); i++ {
			offsets = append(offsets, at+i)
		}
	}
	out := [][2]int{}
	for _, span := range rule.FindAllStringIndex(compact.String(), -1) {
		start, end := offsets[span[0]], offsets[span[1]-1]+1
		first, _ := utf8.DecodeRuneInString(value[start:end])
		last, _ := utf8.DecodeLastRuneInString(value[start:end])
		if asciiLetter(first) && start > 0 {
			before, _ := utf8.DecodeLastRuneInString(value[:start])
			if asciiLetter(before) {
				continue
			}
		}
		if asciiLetter(last) && end < len(value) {
			after, _ := utf8.DecodeRuneInString(value[end:])
			if asciiLetter(after) {
				continue
			}
		}
		out = append(out, [2]int{start, end})
	}
	return out
}
func maskSpans(value string, spans [][2]int) string {
	out := []byte(value)
	for _, span := range spans {
		for i := span[0]; i < span[1]; i++ {
			out[i] = ' '
		}
	}
	return string(out)
}

type textClause struct {
	value        string
	continuation bool
	start        int
}

// Punctuation ends clauses; thousands separators remain within atomic numbers.
func textClauses(value string) []textClause {
	out := []textClause{}
	start, numberIndex := 0, 0
	continuation := false
	numberSpans := numberRule.FindAllStringIndex(value, -1)
	for at, r := range value {
		for numberIndex < len(numberSpans) && numberSpans[numberIndex][1] <= at {
			numberIndex++
		}
		numericComma := r == ',' && numberIndex < len(numberSpans) && numberSpans[numberIndex][0] < at && at < numberSpans[numberIndex][1]
		end := strings.ContainsRune("，,、。；;!?！？\n", r) && !numericComma
		if r == '.' && !(at >= 2 && strings.EqualFold(value[at-2:at], "vs") && (at == 2 || !asciiLetter(rune(value[at-3])))) {
			end = at+1 == len(value) || value[at+1] < '0' || value[at+1] > '9'
		}
		if end {
			out = append(out, textClause{value[start:at], continuation, start})
			start = at + utf8.RuneLen(r)
			continuation = strings.ContainsRune("，,、", r)
		}
	}
	return append(out, textClause{value[start:], continuation, start})
}

// Rating exemptions belong to a rating-name fragment, not another directive in the clause.
func ratingNameSpans(value string) [][2]int {
	out := [][2]int{}
	start := 0
	ends := []int{}
	for at, r := range value {
		if r == ',' || r == '，' {
			ends = append(ends, at)
		}
	}
	ends = append(ends, len(value))
	for _, end := range ends {
		fragment := value[start:end]
		context := false
		compact := strings.ToLower(compactComment(strings.Trim(fragment, " \t\r\n\"'“”‘’()[]")))
		if compact == "tobuy" || compact == "tosell" || compact == "tohold" {
			context = true
		}
		for _, span := range ruleSpans(fragment, ratingRule) {
			marker := strings.ToLower(compactComment(fragment[span[0]:span[1]]))
			if marker != "tobuy" && marker != "tosell" && marker != "tohold" {
				context = true
			}
		}
		if context {
			for _, span := range ruleSpans(fragment, ratingLabelRule) {
				suffix := strings.Trim(fragment[span[1]:], " \t\r\n\"'“”‘’()[]")
				if suffix == "" || ratingSuffixRule.MatchString(suffix) {
					out = append(out, [2]int{start + span[0], start + span[1]})
				}
			}
		}
		if end < len(value) {
			_, size := utf8.DecodeRuneInString(value[end:])
			start = end + size
		}
	}
	return out
}

// Chinese advice and bare trade verbs are blocked while factual subjects and known compounds remain.
func hasChineseInstruction(clause string) bool {
	value := maskSpans(clause, ruleSpans(clause, chineseCompoundRule))
	value = maskSpans(value, ratingNameSpans(value))
	compact := compactComment(value)
	if chineseAdviceRule.MatchString(compact) || directAdviceRule.MatchString(compact) {
		return true
	}
	if chinesePositionRule.MatchString(compact) && len(ruleSpans(value, thirdPartyClauseRule)) == 0 {
		return true
	}
	for _, word := range singletonInstructions {
		if strings.EqualFold(compact, word) {
			return true
		}
	}
	for _, span := range chineseTradeRule.FindAllStringIndex(compact, -1) {
		if !thirdPartyRule.MatchString(compact[:span[0]]) {
			return true
		}
	}
	return false
}

// English trade phrases are blocked; disclosed news compounds and rating names retain their meaning.
func hasEnglishInstruction(clause string) bool {
	value := maskSpans(clause, ruleSpans(clause, englishNewsRule))
	ratings := ratingNameSpans(value)
	for _, span := range ruleSpans(value, englishTradeRule) {
		word := strings.ToLower(compactComment(value[span[0]:span[1]]))
		allowed := false
		if word == "buy" || word == "sell" || word == "hold" {
			for _, rating := range ratings {
				if span == rating {
					allowed = true
					break
				}
			}
		}
		if allowed {
			continue
		}
		return true
	}
	return false
}
func unsafeCommentText(value string, band commentPriceBand) bool {
	if !band.valid() || utf8.RuneCountInString(value) > maxGuardTextRunes {
		return true
	}
	value = normalizeCommentText(value)
	value = currencyPrefixAmount.ReplaceAllString(value, "$1 $2")
	value = currencyAmountSuffix.ReplaceAllString(value, "$1 $2")
	if privateModelName.MatchString(value) {
		return true
	}
	exemptions := calendarAndClockSpans(value)
	previousEarnings := false
	for _, part := range textClauses(value) {
		bound, carry := boundEarningsValues(part.value, part.continuation && previousEarnings)
		previousEarnings = carry
		if hasUnqualifiedNumber(part.value, part.start, bound, exemptions, band) || hasChineseInstruction(part.value) || hasEnglishInstruction(part.value) || hasCurrencyPrice(part.value, bound) {
			return true
		}
	}
	return false
}
