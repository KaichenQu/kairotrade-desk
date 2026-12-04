package market

import (
	"errors"
	"math/big"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var tagsRE = regexp.MustCompile(`<[^>]*>`)

var unsafeTranslation = regexp.MustCompile(`(?i)[<>]|https?:|www\.|javascript:|&(?:lt|gt|#[0-9]+);`)

func plain(v any, max int) string {
	s := tagsRE.ReplaceAllString(str(v), "")
	s = strings.Map(func(r rune) rune {
		if r < 32 {
			return ' '
		}
		return r
	}, s)
	return text(s, max)
}

func safeURL(v any) any {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	u, e := url.Parse(s)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil
	}
	return u.String()
}

func chineseText(v any, max int) bool {
	s, ok := v.(string)
	if !ok || utf8.RuneCountInString(s) > max || unsafeTranslation.MatchString(s) {
		return false
	}
	han, latin := 0, 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			han++
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			latin++
		}
	}
	return han >= 2 && float64(han)/float64(han+latin) >= 0.25
}

func normalizeArticles(input []any) []M {
	if len(input) > 12 {
		input = input[:12]
	}
	out := []M{}
	seen := map[string]bool{}
	for _, raw := range input {
		v := obj(raw)
		target := safeURL(v["url"])
		title := plain(v["title"], 240)
		if target == nil || title == "" {
			continue
		}
		description := plain(v["description"], 800)
		var date any
		if validISO(v["published_at"]) {
			date = v["published_at"]
		}
		id := hash([]any{"zh", target, title, description})[:24]
		if seen[id] {
			continue
		}
		seen[id] = true
		sources := []string{}
		switch a := v["sources"].(type) {
		case []any:
			for _, value := range a {
				if _, ok := value.(string); ok {
					sources = append(sources, plain(value, 100))
					if len(sources) == 3 {
						break
					}
				}
			}
		case []string:
			for _, value := range a {
				sources = append(sources, plain(value, 100))
				if len(sources) == 3 {
					break
				}
			}
		}
		var ticker any
		if _, ok := v["ticker"].(string); ok {
			ticker = plain(v["ticker"], 80)
		}
		out = append(out, M{"id": id, "title": title, "description": description, "url": target, "published_at": date, "sources": sources, "image_url": safeURL(v["image_url"]), "ticker": ticker})
	}
	return out
}

var newsTickerRE = regexp.MustCompile(`^[A-Z]{1,5}(?:-[A-Z]{1,2})?$`)

// newsIndexETFs are the index funds the app already quotes; the SEC company directory does not list them.
var newsIndexETFs = []string{"SPY", "QQQ", "DIA", "IWM", "VTI", "RSP"}

// tickerCandidates keeps up to 4 well-formed symbols in SEC form (BRK.B -> BRK-B). Anything that is not a list of
// strings yields none; the directory check happens later in Service.tagNewsTickers.
func tickerCandidates(v any) []any {
	out := []any{}
	for _, raw := range arr(v) {
		symbol, ok := raw.(string)
		symbol = strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(symbol)), ".", "-")
		if ok && newsTickerRE.MatchString(symbol) && !slices.Contains(out, any(symbol)) && len(out) < 4 {
			out = append(out, symbol)
		}
	}
	return out
}

// relatedTickers reads Finnhub's comma-separated related symbols as ticker candidates.
func relatedTickers(a M) []any {
	related := []any{}
	for _, symbol := range strings.Split(str(a["ticker"]), ",") {
		related = append(related, symbol)
	}
	return tickerCandidates(related)
}

var translationFields = map[string]bool{"id": true, "title": true, "description": true, "tickers": true, "tone": true, "subject": true}

// newsJudgement keeps the model's tone only with a subject it may name: "market", or one of the article's
// candidate tickers (its own suggestions or the source's related symbols). Anything else yields no judgement.
func newsJudgement(item, original M) (string, string) {
	tone, subject := str(item["tone"]), str(item["subject"])
	if tone != "bullish" && tone != "bearish" && tone != "neutral" {
		return "", ""
	}
	if subject == "market" {
		return tone, subject
	}
	symbol := tickerCandidates([]any{subject})
	if len(symbol) == 1 && (slices.Contains(tickerCandidates(item["tickers"]), symbol[0]) || slices.Contains(relatedTickers(original), symbol[0])) {
		return tone, symbol[0].(string)
	}
	return "", ""
}

var quantityRE = regexp.MustCompile(`[0-9]{1,3}(?:,[0-9]{3})+(?:\.[0-9]+)?|[0-9]+(?:\.[0-9]+)?`)

var magnitudeRE = regexp.MustCompile(`(?i)^\s*(thousand|million|billion|trillion|mn|bn|tn|k|m|b|t)`)

var chineseMagnitudeRE = regexp.MustCompile(`^\s*(万亿|千亿|十亿|千万|百万|亿|万|千)`)

var currencyPrefixRE = regexp.MustCompile(`(?i)(US\$|USD|EUR|GBP|CNY|RMB|JPY|\$|€|£|¥)\s*$`)

var currencySuffixRE = regexp.MustCompile(`(?i)^\s*(美元|美金|欧元|英镑|人民币|日元|USD|EUR|GBP|CNY|RMB|JPY)`)

var percentRE = regexp.MustCompile(`(?i)^\s*(?:%|％|percent\b|个百分点)`)

const percentPrefix = "百分之"

var negativeRE = regexp.MustCompile(`(?:^|[^0-9])[-−]\s*$`)

var quantityPowers = map[string]int{"thousand": 3, "million": 6, "billion": 9, "trillion": 12, "k": 3, "m": 6, "mn": 6, "b": 9, "bn": 9, "t": 12, "tn": 12, "千": 3, "万": 4, "百万": 6, "千万": 7, "亿": 8, "十亿": 9, "千亿": 11, "万亿": 12}
var quantityCurrencies = map[string]string{"US$": "USD", "$": "USD", "USD": "USD", "美元": "USD", "美金": "USD", "€": "EUR", "EUR": "EUR", "欧元": "EUR", "£": "GBP", "GBP": "GBP", "英镑": "GBP", "CNY": "CNY", "RMB": "CNY", "人民币": "CNY", "JPY": "JPY", "日元": "JPY", "¥": "YEN_OR_YUAN"}

func quantities(s string) []string {

	out := []string{}
	for _, loc := range quantityRE.FindAllStringIndex(s, -1) {
		before, after := s[:loc[0]], s[loc[1]:]
		m := magnitudeRE.FindStringSubmatchIndex(after)
		if m != nil && m[1] < len(after) && ((after[m[1]] >= 'a' && after[m[1]] <= 'z') || (after[m[1]] >= 'A' && after[m[1]] <= 'Z')) {
			m = nil
		}
		power := 0
		suffix := after
		if m != nil {
			power = quantityPowers[strings.ToLower(after[m[2]:m[3]])]
			suffix = after[m[1]:]
		} else if m = chineseMagnitudeRE.FindStringSubmatchIndex(after); m != nil {
			power = quantityPowers[after[m[2]:m[3]]]
			suffix = after[m[1]:]
		}
		currency := ""
		if m := currencyPrefixRE.FindStringSubmatch(before); m != nil {
			currency = m[1]
		}
		if m := currencySuffixRE.FindStringSubmatch(suffix); m != nil {
			end := strings.Index(suffix, m[1]) + len(m[1])
			if end == len(suffix) || !((suffix[end] >= 'a' && suffix[end] <= 'z') || (suffix[end] >= 'A' && suffix[end] <= 'Z')) {
				currency = m[1]
			}
		}
		kind := "number"
		if currency != "" {
			kind = quantityCurrencies[strings.ToUpper(currency)]
			if kind == "" {
				kind = quantityCurrencies[currency]
			}
		}
		if percentRE.MatchString(suffix) || strings.HasSuffix(strings.TrimSpace(before), percentPrefix) {
			kind = "percent"
		}
		raw := strings.ReplaceAll(s[loc[0]:loc[1]], ",", "")
		parts := strings.Split(raw, ".")
		scale := -power
		if len(parts) > 1 {
			scale += len(parts[1])
		}
		coefficient := new(big.Int)
		coefficient.SetString(strings.Join(parts, ""), 10)
		if negativeRE.MatchString(before) {
			coefficient.Neg(coefficient)
		}
		if scale < 0 {
			coefficient.Mul(coefficient, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(-scale)), nil))
			scale = 0
		}
		for scale > 0 {
			q, r := new(big.Int), new(big.Int)
			q.QuoRem(coefficient, big.NewInt(10), r)
			if r.Sign() != 0 {
				break
			}
			coefficient = q
			scale--
		}
		out = append(out, kind+":"+coefficient.String()+":"+strconv.Itoa(scale))
	}
	return out
}

type translationResult struct {
	translations map[string]M
	rejected     map[string]string
}

func collectTranslations(value M, articles []M) (translationResult, error) {
	out := translationResult{map[string]M{}, map[string]string{}}
	values, ok := value["articles"].([]any)
	if len(value) != 1 || !ok {
		return out, errors.New("RESPONSE_FORMAT")
	}
	expected := map[string]M{}
	for _, a := range articles {
		expected[str(a["id"])] = a
	}
	seen := map[string]bool{}
	for _, raw := range values {
		item := obj(raw)
		id := str(item["id"])
		original := expected[id]
		if original == nil {
			continue
		}
		if seen[id] {
			delete(out.translations, id)
			out.rejected[id] = "ID_MISMATCH"
			continue
		}
		seen[id] = true
		reason := ""
		// tickers, tone and subject are optional so a reply in an older shape still validates; nothing else may appear.
		extra := false
		for k := range item {
			extra = extra || !translationFields[k]
		}
		if extra || item["title"] == nil || item["description"] == nil {
			reason = "RESPONSE_FORMAT"
		} else if unsafeTranslation.MatchString(str(item["title"]) + " " + str(item["description"])) {
			reason = "UNSAFE_CONTENT"
		} else if !chineseText(item["title"], 140) || (str(original["description"]) != "" && !chineseText(item["description"], 400)) || (str(original["description"]) == "" && item["description"] != "") {
			reason = "NOT_CHINESE"
		} else {
			numbers := map[string]bool{}
			for _, q := range quantities(str(original["title"]) + " " + str(original["description"])) {
				numbers[q] = true
			}
			for _, q := range quantities(str(item["title"]) + " " + str(item["description"])) {
				if !numbers[q] {
					reason = "UNSUPPORTED_NUMBER"
					break
				}
			}
		}
		if reason != "" {
			out.rejected[id] = reason
		} else {
			translation := M{"title": strings.TrimSpace(str(item["title"])), "description": strings.TrimSpace(str(item["description"])), "tickers": tickerCandidates(item["tickers"])}
			if tone, subject := newsJudgement(item, original); tone != "" {
				translation["tone"], translation["subject"] = tone, subject
			}
			out.translations[id] = translation
		}
	}
	for id := range expected {
		if out.translations[id] == nil && out.rejected[id] == "" {
			out.rejected[id] = "ID_MISMATCH"
		}
	}
	return out, nil
}

func validateTranslations(v M, articles []M) error {
	out, e := collectTranslations(v, articles)
	if e != nil {
		return e
	}
	if len(out.rejected) > 0 {
		for _, reason := range out.rejected {
			return errors.New(reason)
		}
	}
	if len(arr(v["articles"])) != len(articles) {
		return errors.New("ID_MISMATCH")
	}
	return nil
}
