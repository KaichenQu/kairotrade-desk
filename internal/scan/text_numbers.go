package scan

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxGuardCatalystRunes = 400
	maxGuardTextRunes     = maxGuardCatalystRunes
	arabicNumber          = `(?:[0-9]+(?:,[0-9]{3})*(?:\.[0-9]+)?|\.[0-9]+)`
	chineseNumerals       = `零〇一二两三四五六七八九十百千壹贰叁肆伍陆柒捌玖拾佰仟参廿卅`
	numberAtom            = `(?:` + arabicNumber + `|[` + chineseNumerals + `]{2,}|[零〇一二两三四五六七八九十百千廿卅])`
	numberSeparator       = `\s*(?:[-~–≈]|到|至|to\b)\s*`
)

// Prices come only from the deterministic candidate, including on persisted reads.
type commentPriceBand struct{ low, high float64 }

func commentPrices(c Candidate) commentPriceBand {
	if !positive(c.Input.PreviousClose) {
		return commentPriceBand{}
	}
	stop, target := c.Stop, c.Target1
	if !positive(stop) {
		stop = c.Input.PreviousClose
	}
	if !positive(target) {
		target = c.Input.PreviousClose
	}
	return commentPriceBand{.75 * math.Min(c.Input.PreviousClose, stop), 1.25 * math.Max(c.Input.PreviousClose, target)}
}

func (b commentPriceBand) valid() bool {
	return positive(b.low) && positive(b.high) && b.low <= b.high
}

var numberRange = `(` + numberAtom + `)(?:(?:` + magnitudeToken + numberSeparator + `(?:` + currencyToken + `\s*)?|` + numberSeparator + `)(` + numberAtom + `))?`
var numberRule = regexp.MustCompile(`(?i)` + numberRange)
var yearNumber = regexp.MustCompile(`^(?:19|20)[0-9]{2}$`)
var clockTimeRule = regexp.MustCompile(`\b(?:[01]?[0-9]|2[0-3]):[0-5][0-9](?::[0-5][0-9])?\b`)
var ordinaryNumeralRule = compileWords(chineseNumeralExceptions)
var percentagePrefixRule = compileWords([]string{"百分之"})
var modelSuffixRule = regexp.MustCompile(`^\s+` + wordAlternatives(modelSuffixes) + `\b`)
var englishFactualUnit = regexp.MustCompile(`(?i)^(?:` + unitAlternatives(percentageUnits[3:]) + `|` + wordAlternatives(englishMagnitudes) + `|` + wordAlternatives(englishTimeUnits) + `|(?:` + wordAlternatives(englishCountAdjectives) + `\s+)?` + wordAlternatives(englishCountUnits) + `)\b`)
var hyphenatedUnit = regexp.MustCompile(`(?i)^-(?:` + wordAlternatives(englishTimeUnits) + `|` + wordAlternatives(englishCountUnits) + `)\b`)
var ordinalSuffix = regexp.MustCompile(`(?i)^(?:st|nd|rd|th)\b`)
var currencyEnglish = wordAlternatives(englishCurrencyWords)
var currencyChinese = wordAlternatives(append(append([]string{}, chineseCurrencyNames...), chineseCurrencyUnits...))
var currencyToken = `(?:[$¥€£]|\b` + currencyEnglish + `\b|` + currencyChinese + `)`
var magnitudeToken = `(?:\s*` + wordAlternatives(chineseMagnitudes) + `|\s*` + wordAlternatives(englishMagnitudes) + `\b)`
var magnitudeCurrency = regexp.MustCompile(`(?i)(?:` + currencyToken + `\s*)+` + numberRange + magnitudeToken + `(?:\s*` + currencyToken + `)?|` + numberRange + magnitudeToken + `\s*` + currencyToken)
var currencyPrefixAmount = regexp.MustCompile(`(?i)\b(` + strings.Join(englishCurrencyWords, "|") + `)([0-9])`)
var currencyAmountSuffix = regexp.MustCompile(`(?i)([0-9KMB])(` + strings.Join(englishCurrencyWords, "|") + `)\b`)
var currencyWord = regexp.MustCompile(`(?i)[$¥€£]|\b` + currencyEnglish + `\b|` + wordAlternatives(chineseCurrencyNames))
var currencyUnit = regexp.MustCompile(numberRange + `\s*` + wordAlternatives(chineseCurrencyUnits) + `|(?:^|[^\p{L}\p{N}])` + wordAlternatives(chineseCurrencyUnits) + `\s*` + numberRange + `|(?:^|[^\p{L}\p{N}])` + wordAlternatives(chineseCurrencyUnits) + `(?:$|[^\p{L}\p{N}])`)
var numberNameRule = compileWords(numberNamePrefixes)
var earningsComparisonRule = compileWords(earningsComparisonConnectors)
var earningsValueLink = regexp.MustCompile(`(?i)^(?:\s|` + unitAlternatives(earningsValueLinks) + `|` + currencyToken + `)*$`)
var currencyAmounts = regexp.MustCompile(`(?i)(?:` + currencyToken + `\s*)+` + numberRange + `(?:\s*` + currencyToken + `)?|` + numberRange + `\s*` + currencyToken)

type numberSpan struct {
	start, end int
	chinese    bool
}

// Ordinary numeral compounds are words; single numerals still participate in the price backstop.
func numbers(value string) []numberSpan {
	out := []numberSpan{}
	ordinary := ordinaryNumeralRule.FindAllStringIndex(value, -1)
	for _, span := range ruleSpans(value, percentagePrefixRule) {
		ordinary = append(ordinary, []int{span[0], span[1]})
	}
	for _, span := range numberRule.FindAllStringIndex(value, -1) {
		raw := value[span[0]:span[1]]
		first, _ := utf8.DecodeRuneInString(raw)
		chinese := strings.ContainsRune(chineseNumerals, first)
		skip := false
		if chinese {
			for _, word := range ordinary {
				if span[0] >= word[0] && span[1] <= word[1] {
					skip = true
					break
				}
			}
		}
		if !skip {
			out = append(out, numberSpan{span[0], span[1], chinese})
		}
	}
	return out
}

func hasLatinToken(value string, n numberSpan) bool {
	isToken := func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-'
	}
	start, end := n.start, n.end
	for start > 0 && isToken(value[start-1]) {
		start--
	}
	for end < len(value) && isToken(value[end]) {
		end++
	}
	for _, r := range value[start:end] {
		if r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return ordinalSuffix.MatchString(value[n.end:]) || hyphenatedUnit.MatchString(value[n.end:])
}

// Only adjacent EPS terms, connectors and already-bound values can extend a binding.
func boundEarningsValues(value string, inherited bool) (map[int]bool, bool) {
	type event struct{ start, end, kind int }
	events := []event{}
	for _, span := range ruleSpans(value, earningsRule) {
		events = append(events, event{span[0], span[1], 0})
	}
	comparisons := ruleSpans(value, earningsComparisonRule)
	for _, span := range comparisons {
		events = append(events, event{span[0], span[1], 1})
	}
	for _, n := range numbers(value) {
		insideTerm := false
		for _, span := range comparisons {
			if n.start >= span[0] && n.end <= span[1] {
				insideTerm = true
				break
			}
		}
		if !insideTerm {
			events = append(events, event{n.start, n.end, 2})
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].start < events[j].start })
	bound := map[int]bool{}
	active, needsValue, last, lastBound := inherited, false, 0, false
	for _, e := range events {
		adjacent := e.start >= last && earningsValueLink.MatchString(value[last:e.start])
		switch e.kind {
		case 0:
			active, needsValue, lastBound = true, true, false
		case 1:
			active = active && adjacent
			needsValue, lastBound = active, false
		case 2:
			ok := active && needsValue && adjacent
			if ok {
				bound[e.start] = true
			}
			active, needsValue, lastBound = ok, false, ok
		}
		last = e.end
	}
	return bound, lastBound && earningsValueLink.MatchString(value[last:])
}

func chineseUnit(value string) string {
	for _, units := range [][]string{percentageUnits[:3], chineseMagnitudes, chineseTimeUnits, chineseCountUnits} {
		for _, unit := range units {
			if !strings.HasPrefix(value, unit) {
				continue
			}
			if utf8.RuneCountInString(unit) == 1 {
				for _, word := range chineseUnitCollisions {
					if strings.HasPrefix(value, word) {
						return ""
					}
				}
			}
			return unit
		}
	}
	return ""
}

func inSpans(start, end int, spans [][2]int) bool {
	for _, span := range spans {
		if start >= span[0] && end <= span[1] {
			return true
		}
	}
	return false
}

// Name spans are computed once per clause rather than rebuilt for each number.
func factualNumber(value string, n numberSpan, names [][2]int) bool {
	suffix := strings.TrimLeftFunc(value[n.end:], unicode.IsSpace)
	if strings.HasSuffix(strings.TrimSpace(value[:n.start]), "百分之") {
		return true
	}
	if chineseUnit(suffix) != "" || englishFactualUnit.MatchString(suffix) {
		return true
	}
	if n.chinese {
		prefix := strings.TrimRightFunc(value[:n.start], unicode.IsSpace)
		if strings.HasSuffix(prefix, "第") || strings.HasSuffix(prefix, "百分之") {
			return true
		}
		return utf8.RuneCountInString(value[n.start:n.end]) == 1 && strings.ContainsRune("零〇一二两三四五六七八九十百千", []rune(value[n.start:n.end])[0])
	}
	if yearNumber.MatchString(value[n.start:n.end]) || hasLatinToken(value, n) {
		return true
	}
	for _, span := range names {
		if span[1] <= n.start && strings.TrimSpace(value[span[1]:n.start]) == "" {
			return true
		}
	}
	return len(value[n.start:n.end]) == 3 && modelSuffixRule.MatchString(value[n.end:])
}

var englishCalendar = regexp.MustCompile(`(?:` + strings.Join(calendarMonthNames, "|") + `)\s+[0-9]{1,2}(?:st|nd|rd|th)?(?:,\s*[0-9]{1,4})?`)
var chineseCalendar = regexp.MustCompile(`(?:[0-9]{1,4}\s*年\s*)?[0-9]{1,2}\s*月\s*[0-9]{1,2}\s*日`)
var calendarDigits = regexp.MustCompile(`[0-9]+`)

func calendarAndClockSpans(value string) [][2]int {
	out := [][2]int{}
	for _, span := range clockTimeRule.FindAllStringIndex(value, -1) {
		out = append(out, [2]int{span[0], span[1]})
	}
	for _, span := range englishCalendar.FindAllStringIndex(value, -1) {
		if span[0] > 0 && asciiLetter(rune(value[span[0]-1])) || span[1] < len(value) && (asciiLetter(rune(value[span[1]])) || value[span[1]] >= '0' && value[span[1]] <= '9' || value[span[1]] == '.') {
			continue
		}
		raw := value[span[0]:span[1]]
		digits := calendarDigits.FindAllString(raw, -1)
		name := strings.Fields(raw)[0]
		if name == "Sept" {
			name = "Sep"
		}
		date, err := time.Parse("January", name)
		if err != nil {
			date, err = time.Parse("Jan", name)
		}
		if err != nil {
			continue
		}
		day, _ := strconv.Atoi(digits[0])
		year := 2000
		if len(digits) > 1 {
			year, _ = strconv.Atoi(digits[1])
		}
		if validCalendarDate(year, int(date.Month()), day) {
			out = append(out, [2]int{span[0], span[1]})
		}
	}
	for _, span := range chineseCalendar.FindAllStringIndex(value, -1) {
		raw := value[span[0]:span[1]]
		digits := calendarDigits.FindAllString(raw, -1)
		year, offset := 2000, 0
		if len(digits) == 3 {
			year, _ = strconv.Atoi(digits[0])
			offset = 1
		}
		month, _ := strconv.Atoi(digits[offset])
		day, _ := strconv.Atoi(digits[offset+1])
		if validCalendarDate(year, month, day) {
			out = append(out, [2]int{span[0], span[1]})
		}
	}
	return out
}
func validCalendarDate(year, month, day int) bool {
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	return month >= 1 && month <= 12 && day >= 1 && date.Month() == time.Month(month) && date.Day() == day
}

func numberBandExempt(value string, n numberSpan) bool {
	suffix := strings.TrimLeftFunc(value[n.end:], unicode.IsSpace)
	for _, unit := range percentageUnits {
		if strings.HasPrefix(suffix, unit) && (unit == "%" || !asciiLetter(rune(unit[0])) || len(suffix) == len(unit) || !asciiLetter(rune(suffix[len(unit)]))) {
			return true
		}
	}
	if strings.HasSuffix(strings.TrimSpace(value[:n.start]), "百分之") {
		return true
	}
	unit := chineseUnit(suffix)
	if utf8.RuneCountInString(unit) >= 2 {
		for _, timeUnit := range chineseTimeUnits {
			if unit == timeUnit {
				return true
			}
		}
	}
	for _, timeUnit := range englishTimeUnits {
		if hasEnglishUnit(suffix, timeUnit) || hasEnglishUnit(strings.TrimPrefix(suffix, "-"), timeUnit) {
			return true
		}
	}
	return false
}
func hasEnglishUnit(value, unit string) bool {
	return len(value) >= len(unit) && strings.EqualFold(value[:len(unit)], unit) && (len(value) == len(unit) || !asciiLetter(rune(value[len(unit)])))
}

func numeralValue(raw string) float64 {
	if v, err := strconv.ParseFloat(strings.ReplaceAll(raw, ",", ""), 64); err == nil {
		return v
	}
	digits := map[rune]int{'零': 0, '〇': 0, '一': 1, '壹': 1, '二': 2, '两': 2, '贰': 2, '三': 3, '叁': 3, '参': 3, '四': 4, '肆': 4, '五': 5, '伍': 5, '六': 6, '陆': 6, '七': 7, '柒': 7, '八': 8, '捌': 8, '九': 9, '玖': 9}
	units := map[rune]int{'十': 10, '拾': 10, '百': 100, '佰': 100, '千': 1000, '仟': 1000}
	total, current := 0, 0
	positional := false
	for _, r := range raw {
		if _, ok := units[r]; ok || r == '廿' || r == '卅' {
			positional = true
		}
	}
	for _, r := range raw {
		if d, ok := digits[r]; ok {
			if positional {
				current = d
			} else {
				current = current*10 + d
			}
			continue
		}
		if r == '廿' {
			total += 20
			continue
		}
		if r == '卅' {
			total += 30
			continue
		}
		if u, ok := units[r]; ok {
			if current == 0 {
				current = 1
			}
			total += current * u
			current = 0
		}
	}
	return float64(total + current)
}
func magnitude(value string) float64 {
	suffix := strings.TrimLeftFunc(value, unicode.IsSpace)
	for i, u := range chineseMagnitudes {
		if strings.HasPrefix(suffix, u) {
			return []float64{1e6, 1e7, 1e8, 1e4}[i]
		}
	}
	for i, u := range englishMagnitudes {
		if hasEnglishUnit(suffix, u) {
			return []float64{1e6, 1e9, 1e9, 1e12, 1e3, 1e6, 1e9}[i]
		}
	}
	return 1
}
func insidePriceBand(value string, n numberSpan, band commentPriceBand) bool {
	parts := numberRule.FindStringSubmatchIndex(value[n.start:n.end])
	low, high := math.Inf(1), math.Inf(-1)
	scale := magnitude(value[n.end:])
	for i := 2; i < len(parts) && parts[i] >= 0; i += 2 {
		factor := magnitude(value[n.start+parts[i+1]:])
		if factor == 1 {
			factor = scale
		}
		v := numeralValue(value[n.start+parts[i]:n.start+parts[i+1]]) * factor
		low = math.Min(low, v)
		high = math.Max(high, v)
	}
	return low <= band.high && high >= band.low
}

func hasUnqualifiedNumber(value string, offset int, bound map[int]bool, dates [][2]int, band commentPriceBand) bool {
	names := ruleSpans(value, numberNameRule)
	connectors := ruleSpans(value, earningsComparisonRule)
	for _, n := range numbers(value) {
		if inSpans(n.start, n.end, connectors) {
			continue
		}
		date := inSpans(offset+n.start, offset+n.end, dates)
		if !date && !bound[n.start] && !factualNumber(value, n, names) {
			return true
		}
		if !date && !numberBandExempt(value, n) && insidePriceBand(value, n, band) {
			return true
		}
	}
	return false
}

// Currency needs a monetary magnitude or its own already-bound EPS value.
func hasCurrencyPrice(value string, bound map[int]bool) bool {
	permitted := [][2]int{}
	for _, span := range currencyAmounts.FindAllStringIndex(value, -1) {
		for _, n := range numbers(value[span[0]:span[1]]) {
			if bound[span[0]+n.start] {
				permitted = append(permitted, [2]int{span[0], span[1]})
				break
			}
		}
	}
	value = maskSpans(value, permitted)
	value = magnitudeCurrency.ReplaceAllStringFunc(value, func(s string) string { return strings.Repeat(" ", len(s)) })
	return currencyWord.MatchString(value) || currencyUnit.MatchString(value)
}
