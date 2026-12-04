package market

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"kairotrade/internal/core"
)

const maxHTMLBytes = 16 * 1024 * 1024

const sourcePeriod = "yesterday"

func disclosurePeriod(period string, lang core.Language) string {
	// The old value can still be present in a stored disclosure.
	if period == sourcePeriod || period == legacyYesterdayPeriod || period == legacyNeutralYesterdayPeriod {
		return lang.Text("昨日", "Yesterday")
	}
	if at, ok := strings.CutSuffix(period, legacyESTSuffix); ok {
		period = at + " EST"
	}
	if at, ok := strings.CutSuffix(period, " EST"); ok {
		return at + lang.Text("（EST）", " EST")
	}
	return period
}

const legacyYesterdayPeriod = "来源标注昨日"
const legacyNeutralYesterdayPeriod = "昨日"
const legacyESTSuffix = "（来源标注 EST）"

func descendants(n *html.Node, tag string) []*html.Node {
	out := []*html.Node{}
	var visit func(*html.Node)
	visit = func(v *html.Node) {
		if v.Type == html.ElementNode && v.Data == tag {
			out = append(out, v)
		}
		for c := v.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return out
}

func attribute(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(v *html.Node) {
		if v.Type == html.TextNode {
			b.WriteString(v.Data)
		}
		for c := v.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return b.String()
}

var monthDate = regexp.MustCompile(`^(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) ([0-9]{1,2}), ([0-9]{4})(?: \([0-9]{2}:[0-9]{2} [AP]M\))?$`)

var ymdSource = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}(?: |$)`)
var yesterdayRE = regexp.MustCompile(`\bYesterday\b`)
var congressDataRE = regexp.MustCompile(`\b(?:let|const|var)\s+recentTradesData\s*=\s*`)
var insiderDataRE = regexp.MustCompile(`\b(?:let|const|var)\s+recentInsiderTransactionsData\s*=\s*`)
var disclosureTimeRE = regexp.MustCompile(`\(([0-9]{2}:[0-9]{2} [AP]M)\)$`)

func sourceDate(v any) any {
	s := str(v)
	if ymdSource.MatchString(s) {
		return s[:10]
	}
	m := monthDate.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	months := []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	month := 0
	for i, v := range months {
		if v == m[1] {
			month = i + 1
		}
	}
	day, _ := strconv.Atoi(m[2])
	return fmt.Sprintf("%s-%02d-%02d", m[3], month, day)
}

var intText = regexp.MustCompile(`^(?:[0-9]{1,3}(?:,[0-9]{3})*|[0-9]+)$`)

func sourceInteger(v string) any {
	if !intText.MatchString(v) {
		return nil
	}
	f, e := strconv.ParseFloat(strings.ReplaceAll(v, ",", ""), 64)
	if e != nil || math.IsInf(f, 0) {
		return nil
	}
	return f
}

type parsedPage struct {
	Records     []any
	SourceRows  int
	PeriodLabel string
}

func parsePublicHTML(raw string) (*html.Node, error) {
	bad := errors.New("SOURCE_SCHEMA_CHANGED")
	if len(raw) > maxHTMLBytes {
		return nil, errors.New("SOURCE_TOO_LARGE")
	}
	if !utf8.ValidString(raw) {
		return nil, bad
	}
	doc, e := html.Parse(strings.NewReader(raw))
	if e != nil {
		return nil, bad
	}
	return doc, nil
}

func parsePublicPage(raw, dataset string) (parsedPage, error) {
	bad := errors.New("SOURCE_SCHEMA_CHANGED")
	doc, e := parsePublicHTML(raw)
	if e != nil {
		return parsedPage{}, e
	}
	if dataset == "offexchange" {
		var table *html.Node
		for _, n := range descendants(doc, "table") {
			if attribute(n, "id") == "myTable" {
				table = n
				break
			}
		}
		yesterday := false
		var visible func(*html.Node)
		visible = func(n *html.Node) {
			if yesterday || n.Type == html.ElementNode && n.Data == "script" {
				return
			}
			if n.Type == html.TextNode && yesterdayRE.MatchString(n.Data) {
				yesterday = true
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				visible(c)
			}
		}
		visible(doc)
		if table == nil || !yesterday {
			return parsedPage{}, bad
		}
		headers := descendants(table, "th")
		if len(headers) != 4 {
			return parsedPage{}, bad
		}
		names := []string{}
		for _, h := range headers {
			names = append(names, strings.Join(strings.Fields(nodeText(h)), " "))
		}
		if !strings.HasPrefix(names[0], "Stock") || strings.Join(names[1:], "|") != "Short|Total|DPI" {
			return parsedPage{}, bad
		}
		rows := []*html.Node{}
		for _, body := range descendants(table, "tbody") {
			rows = append(rows, descendants(body, "tr")...)
		}
		if len(rows) > 10000 {
			return parsedPage{}, bad
		}
		records := []any{}
		for _, row := range rows {
			cells := descendants(row, "td")
			if len(cells) != 4 {
				return parsedPage{}, bad
			}
			records = append(records, M{"Ticker": strings.TrimSpace(nodeText(cells[0])), "OTC_Short": sourceInteger(strings.TrimSpace(nodeText(cells[1]))), "OTC_Total": sourceInteger(strings.TrimSpace(nodeText(cells[2]))), "sourcePeriod": sourcePeriod})
		}
		return parsedPage{records, len(rows), sourcePeriod}, nil
	}
	pattern := insiderDataRE
	if dataset == "congress" {
		pattern = congressDataRE
	}
	var records []any
	found := false
	for _, script := range descendants(doc, "script") {
		if attribute(script, "src") != "" {
			continue
		}
		s := nodeText(script)
		loc := pattern.FindStringIndex(s)
		if loc == nil {
			continue
		}
		if found {
			return parsedPage{}, bad
		}
		found = true
		p := literalParser{s: s, i: loc[1]}
		value, e := p.value(0)
		if e != nil {
			return parsedPage{}, e
		}
		p.space()
		if p.i < len(s) && s[p.i] != ';' && s[p.i] != '\n' {
			return parsedPage{}, bad
		}
		var ok bool
		records, ok = value.([]any)
		if !ok || len(records) > 10000 {
			return parsedPage{}, bad
		}
	}
	if !found {
		return parsedPage{}, bad
	}
	out := []any{}
	for i, row := range records {
		if dataset == "congress" {
			a := arr(row)
			if len(a) < 12 {
				return parsedPage{}, bad
			}
			id := a[11]
			if id == nil || id == "" {
				id = i
			}
			out = append(out, M{"Ticker": a[0], "Transaction": a[3], "Range": a[4], "Representative": a[5], "House": a[6], "ReportDate": sourceDate(a[8]), "TransactionDate": sourceDate(a[9]), "sourceRecordId": id})
		} else {
			m := obj(row)
			if m == nil {
				return parsedPage{}, bad
			}
			if _, ok := m["issuerTradingSymbol"]; !ok {
				return parsedPage{}, bad
			}
			if _, ok := m["transactionCode"]; !ok {
				return parsedPage{}, bad
			}
			code := ""
			if m["transactionCode"] == "Purchase" {
				code = "P"
			} else if m["transactionCode"] == "Sale" {
				code = "S"
			}
			label := ""
			if match := disclosureTimeRE.FindStringSubmatch(str(m["fileDate"])); match != nil {
				label = match[1] + " EST"
			}
			out = append(out, M{"Ticker": m["issuerTradingSymbol"], "Name": m["rptOwnerName"], "officerTitle": m["officerTitle"], "TransactionCode": code, "Shares": m["transactionShares"], "PricePerShare": m["transactionPricePerShare"], "Date": sourceDate(m["transactionDate"]), "fileDate": sourceDate(m["fileDate"]), "disclosureTimeLabel": label, "sourceRecordId": i})
		}
	}
	return parsedPage{out, len(records), ""}, nil
}
