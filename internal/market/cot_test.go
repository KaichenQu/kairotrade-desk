package market

import (
	"context"
	"errors"
	"fmt"
	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
	"net/http"
	"testing"
	"time"
)

func cotFixture() []cotRow {
	rows := []cotRow{}
	for i := 0; i < 12; i++ {
		for _, code := range []string{"13874A", "209742"} {
			rows = append(rows, cotRow{Market: "Fixture " + code, Date: time.Date(2026, 10, 13, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -i*7).Format("2006-01-02T15:04:05.000"), Code: code, Long: "120", Short: "80", LongChange: "10", ShortChange: "-5", OpenInterest: "500"})
		}
	}
	return rows
}

func TestCOTSnapshotsShareBothSymbolsAndKeepEightReports(t *testing.T) {
	redis := miniredis.RunT(t)
	calls := 0
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "publicreporting.cftc.gov" || r.URL.Query().Get("$limit") != "24" || r.URL.Query().Get("$where") != "cftc_contract_market_code in('13874A','209742')" {
			t.Error(r.URL)
		}
		return jsonResponse(cotFixture()), nil
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	status, v := callOfficial(t, a.COT, "/api/cot?symbol=ES")
	if status != 503 || v["code"] != "SNAPSHOT_PENDING" || calls != 0 {
		t.Fatal(status, v, calls)
	}
	for _, s := range []*Service{a, b} {
		s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindCOT), "us")
	}
	for _, symbol := range []string{"ES", "NQ", "MES", "MNQ"} {
		status, v = callOfficial(t, b.COT, "/api/cot?symbol="+symbol)
		rows := arr(v["reports"])
		if status != 200 || len(rows) != 8 || calls != 1 || v["stale"] != false || v["symbol"] != cotSymbol(symbol) || obj(v["source"])["id"] != "cot" {
			t.Fatal(status, v, calls)
		}
		first := obj(rows[0])
		if first["date"] != "2026-10-13" || n(first["net"]) != 40 || n(first["netChange"]) != 15 || n(first["openInterest"]) != 500 {
			t.Fatal(rows)
		}
	}
	evidence, err := b.ResearchEvidence(context.Background(), "cot", "MES")
	if err != nil || len(arr(evidence["items"])) != 1 {
		t.Fatal(evidence, err)
	}
	b.now = func() time.Time { return a.now().Add(12 * time.Hour) }
	_, v = callOfficial(t, b.COT, "/api/cot?symbol=ES")
	if v["stale"] != true {
		t.Fatal(v)
	}
	b.syncPublicItem(context.Background(), publicSlot(b.now()), providerFor(t, b, kindCOT), "us")
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestCOTRejectsBadSymbolsAndUnavailableCache(t *testing.T) {
	s := New(&core.App{Cache: core.NewCache("")})
	defer s.app.Cache.Close()
	for _, path := range []string{"/api/cot", "/api/cot?symbol=SPY", "/api/cot?symbol=ES&symbol=NQ"} {
		status, _ := callOfficial(t, s.COT, path)
		if status != 400 {
			t.Fatal(path, status)
		}
	}
	status, v := callOfficial(t, s.COT, "/api/cot?symbol=ES")
	if status != 503 || v["code"] != "SHARED_CACHE_REQUIRED" {
		t.Fatal(status, v)
	}
	if _, err := s.ResearchEvidence(context.Background(), "cot", "SPY"); err == nil {
		t.Fatal("unsupported evidence symbol")
	}
	s.app.Cache = nil
	status, _ = callOfficial(t, s.COT, "/api/cot?symbol=NQ")
	if status != 503 {
		t.Fatal(status)
	}
}

func TestCOTInvalidRowsAndFailuresKeepBudget(t *testing.T) {
	rows := cotFixture()
	rows[0].Long = "bad"
	rows[2].Date = "bad"
	rows[4].Short = "-1"
	rows[6].Date = "2099-01-01"
	rows[8].Code = "unknown"
	rows = append(rows, rows[10])
	value, err := normalizeCOT(rows, time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC))
	if err != nil || len(arr(obj(obj(value["items"])["ES"])["reports"])) != 7 {
		t.Fatal(value, err)
	}
	if _, err := normalizeCOT(nil, time.Now()); err == nil {
		t.Fatal("empty accepted")
	}
	calls := 0
	s := officialFixture(t, miniredis.RunT(t), func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("offline") })
	for i := 0; i < 2; i++ {
		s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindCOT), "us")
	}
	if s.publicSnapshot(context.Background(), kindCOT, "us") != nil || calls != 1 {
		t.Fatal(fmt.Sprint(calls))
	}
}

func TestCOTContractSymbolFormsShareEvidenceNormalizer(t *testing.T) {
	s := officialFixture(t, miniredis.RunT(t), func(*http.Request) (*http.Response, error) {
		t.Fatal("symbol lookup contacted upstream")
		return nil, nil
	})
	snapshot, err := normalizeCOT(cotFixture(), s.now())
	if err != nil {
		t.Fatal(err)
	}
	snapshot["slot"] = publicSlot(s.now())
	if err = s.app.Cache.SetShared(context.Background(), publicKey("official-cot", "us"), snapshot, officialStale); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ input, want string }{
		{"ES", "ES"}, {"NQ", "NQ"}, {"MES", "ES"}, {"MNQ", "NQ"},
		{"CME_MINI:MES1!", "ES"}, {"MES1!", "ES"}, {"ES1!", "ES"}, {"ES=F", "ES"}, {"NQ=F", "NQ"}, {"MNQ1!", "NQ"},
		{" cme_mini:mes1! ", "ES"}, {"cme_mini:mnq2!", "NQ"}, {"mes=f", "ES"}, {"MNQ12!", "NQ"},
		{"SPY", ""}, {"ES!", ""}, {"ESZ26", ""}, {"ES1!=F", ""}, {"CME:OTHER:ES1!", ""},
	} {
		t.Run(test.input, func(t *testing.T) {
			if got := cotSymbol(test.input); got != test.want {
				t.Fatalf("cotSymbol(%q)=%q, want %q", test.input, got, test.want)
			}
			evidence, err := s.ResearchEvidence(context.Background(), "cot", test.input)
			if test.want == "" {
				if err == nil {
					t.Fatal("unsupported evidence symbol accepted")
				}
				return
			}
			if err != nil || len(arr(evidence["items"])) != 1 || obj(arr(evidence["items"])[0])["summary"] == nil {
				t.Fatal(evidence, err)
			}
			if reports := arr(obj(obj(snapshot["items"])[test.want])["reports"]); obj(obj(arr(evidence["items"])[0])["report"])["date"] != obj(reports[0])["date"] {
				t.Fatal("wrong contract evidence", evidence)
			}
		})
	}
}
