package ai

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"kairotrade/internal/market"
)

// symbolNames maps the Chinese names people type for the home universe and the largest logo tickers. Index names
// resolve to the ETF, which both the daily store and the Yahoo quote serve.
var symbolNames = [][2]string{
	{"英伟达", "NVDA"}, {"苹果", "AAPL"}, {"特斯拉", "TSLA"}, {"微软", "MSFT"}, {"谷歌", "GOOG"}, {"亚马逊", "AMZN"},
	{"台积电", "TSM"}, {"博通", "AVGO"}, {"纳指", "QQQ"}, {"纳斯达克", "QQQ"}, {"标普", "SPY"}, {"道指", "DIA"},
	{"道琼斯", "DIA"}, {"罗素", "IWM"}, {"黄金", "MGC=F"}, {"原油", "MCL=F"},
}

// commodityContext is what may follow 黄金 or 原油 when the word names the instrument; any other Han character
// makes it an everyday compound (黄金时段, 黄金周, 黄金交叉). A conjunction counts: 黄金和原油 names both.
var commodityContext = []string{"期货", "价", "走势", "行情", "怎么", "如何", "今", "现在", "最近", "和", "与", "跟"}

const goldAlias, crudeAlias = "黄金", "原油"

// futuresRoots are the CME roots a question may name bare or as a TradingView continuous contract (MNQ1!).
var futuresRoots = map[string]bool{"MES": true, "MNQ": true, "MGC": true, "MCL": true, "ES": true, "NQ": true, "GC": true, "CL": true}

// ambiguousWords copies AMBIGUOUS_WORDS in web/src/lib/questionSymbols.ts (TestAmbiguousWordsMatchWeb keeps them
// equal): covered tickers that are everyday English words, so a bare one is prose and only $NOW or NYSE:NOW counts.
var ambiguousWords = map[string]bool{"APP": true, "ARM": true, "BULL": true, "CAT": true, "COIN": true, "COST": true, "DASH": true, "FIG": true, "GRAB": true, "HOOD": true, "HUT": true, "LITE": true, "LOW": true, "NET": true, "NOW": true, "ONTO": true, "OPEN": true, "OWL": true, "PATH": true, "PINS": true, "PLUG": true, "POET": true, "PURR": true, "RIG": true, "RIOT": true, "SHOP": true, "SNAP": true, "SNOW": true, "WELL": true}

// questionToken takes a whole run of ticker characters, so APPle or NVDAfoo is one candidate, never its prefix.
var questionToken = regexp.MustCompile(`\$?(?:[A-Za-z][A-Za-z0-9_]{0,15}:)?[A-Za-z0-9^][A-Za-z0-9.!^=-]*`)

// inferSymbol resolves the one symbol a question names: a cashtag, an exchange-qualified symbol, a futures root, a
// capitalised stored ticker of three or more letters that is not an everyday word, or a Chinese name. It returns
// the symbol and the text it came from; zero or several distinct symbols return "".
func inferSymbol(question string) (string, string) {
	found, word := "", ""
	add := func(symbol, text string) bool {
		if found != "" && found != symbol {
			return false
		}
		found, word = symbol, text
		return true
	}
	for _, at := range questionToken.FindAllStringIndex(question, -1) {
		if at[0] > 0 && isASCIIWord(question[at[0]-1]) || at[1] < len(question) && isASCIIWord(question[at[1]]) {
			continue
		}
		text := question[at[0]:at[1]]
		cashtag, raw := text[0] == '$', strings.TrimPrefix(text, "$")
		// Trailing . ! - are sentence punctuation (NVDA. / NVDA!), except the 1! of a continuous contract.
		token := strings.TrimRight(strings.ToUpper(raw), ".!-")
		if strings.HasSuffix(strings.TrimRight(raw, ".-"), "1!") {
			token += "!"
		}
		root := strings.TrimSuffix(strings.TrimSuffix(token, "1!"), "=F")
		symbol := ""
		switch {
		case !researchSymbol.MatchString(token), cashtag && !unicode.IsLetter(rune(raw[0])):
			// Too long for the validator, or an amount such as $100.
		case !cashtag && raw[:len(token)] != token:
			// Without a cashtag only capitals count: APPle and nvda are prose.
		case strings.Contains(token, ":"):
			symbol = token
		case futuresRoots[root]:
			symbol = root + "=F"
		case cashtag:
			symbol = token
		case len(token) >= 3 && !ambiguousWords[token] && market.StoredTicker(token):
			symbol = token
		}
		if symbol != "" && !add(symbol, text) {
			return "", ""
		}
	}
	for _, name := range symbolNames {
		if namedIn(question, name[0]) && !add(name[1], name[0]) {
			return "", ""
		}
	}
	return found, word
}

// namedIn reports whether question names name; 黄金 and 原油 also need commodityContext or a non-Han character after.
func namedIn(question, name string) bool {
	if name != goldAlias && name != crudeAlias {
		return strings.Contains(question, name)
	}
	for rest := question; ; {
		i := strings.Index(rest, name)
		if i < 0 {
			return false
		}
		rest = rest[i+len(name):]
		if next, _ := utf8.DecodeRuneInString(rest); !unicode.Is(unicode.Han, next) {
			return true
		}
		for _, context := range commodityContext {
			if strings.HasPrefix(rest, context) {
				return true
			}
		}
	}
}

func isASCIIWord(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}
