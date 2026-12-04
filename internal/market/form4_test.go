package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kairotrade/internal/core"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func filingFixture(t *testing.T) ([]byte, secSubmissions) {
	t.Helper()
	data, err := os.ReadFile("testdata/form4-nvda.xml")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("testdata/form4-submissions.json")
	if err != nil {
		t.Fatal(err)
	}
	var submissions secSubmissions
	if err := json.Unmarshal(b, &submissions); err != nil {
		t.Fatal(err)
	}
	return data, submissions
}

func TestForm4RealXMLAndDirection(t *testing.T) {
	data, submissions := filingFixture(t)
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	filing := obj(form4Candidates(submissions, 1045810, now)[0])
	rows, err := parseForm4(data, filing, 1045810, now)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	first := obj(rows[0])
	owner := obj(arr(first["owners"])[0])
	if owner["name"] != "COXE TENCH" || owner["isDirector"] != true || first["code"] != "G" || first["action"] != "other" || first["shares"] != float64(500000) || first["pricePerShare"] != float64(0) || first["sharesOwnedAfter"] != float64(23671360) || first["acquiredDisposed"] != "D" || first["url"] != filing["url"] {
		t.Fatal(first)
	}

	joint := strings.Replace(string(data), "</reportingOwner>", `</reportingOwner><reportingOwner><reportingOwnerId><rptOwnerName>Joint Owner</rptOwnerName></reportingOwnerId><reportingOwnerRelationship><isOfficer>true</isOfficer><officerTitle>CFO</officerTitle></reportingOwnerRelationship></reportingOwner>`, 1)
	jointRows, err := parseForm4([]byte(joint), filing, 1045810, now)
	if err != nil || len(jointRows) != 1 || len(arr(obj(jointRows[0])["owners"])) != 2 || obj(arr(obj(jointRows[0])["owners"])[1])["officerTitle"] != "CFO" {
		t.Fatal(jointRows, err)
	}
	for _, code := range []string{"P", "S", "A", "M", "F", "G"} {
		edited := strings.ReplaceAll(string(data), "<transactionCode>G</transactionCode>", "<transactionCode>"+code+"</transactionCode>")
		parsed, err := parseForm4([]byte(edited), filing, 1045810, now)
		action := "other"
		if code == "P" {
			action = "buy"
		}
		if code == "S" {
			action = "sell"
		}
		if err != nil || obj(parsed[0])["action"] != action {
			t.Fatal(code, parsed, err)
		}
	}
	if _, err := parseForm4(data, filing, 320193, now); err == nil {
		t.Fatal("mismatched issuer accepted")
	}
	if _, err := parseForm4([]byte("<html>not XML"), filing, 1045810, now); err == nil {
		t.Fatal("invalid XML accepted")
	}
	for _, value := range []string{"", "NaN", "Inf", "-1", "footnote"} {
		if form4Number(value) != nil {
			t.Fatal(value)
		}
	}
	edited := strings.ReplaceAll(string(data), "<value>0</value>", "<footnoteId id=\"F1\"/>")
	parsed, err := parseForm4([]byte(edited), filing, 1045810, now)
	if err != nil || obj(parsed[0])["pricePerShare"] != nil {
		t.Fatal("missing price fabricated", parsed, err)
	}
}

func TestForm4CandidatesBoundedValidatedAndOrdered(t *testing.T) {
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	raw := secFixture()
	for i := 0; i < 40; i++ {
		r := &raw.Filings.Recent
		r.Form = append(r.Form, "4")
		r.Accession = append(r.Accession, fmt.Sprintf("0001045810-26-%06d", 100+i))
		r.Date = append(r.Date, "2026-10-10")
		r.Document = append(r.Document, "xslF345X05/valid.xml")
	}
	raw.Filings.Recent.Date[2] = "2026-07-18"
	raw.Filings.Recent.Date[5] = "2026-10-18"
	rows := form4Candidates(raw, 1045810, now)
	if len(rows) != 25 {
		t.Fatal(len(rows))
	}
	for _, row := range rows {
		if obj(row)["date"] != "2026-10-10" {
			t.Fatal(row)
		}
	}
	raw = secFixture()
	raw.Filings.Recent.Date[2] = "2026-07-19"
	raw.Filings.Recent.Document[5] = "../bad.xml"
	rows = form4Candidates(raw, 1045810, now)
	if len(rows) != 1 || obj(rows[0])["date"] != "2026-07-19" {
		t.Fatal(rows)
	}
}

func TestForm4ScheduledSharedCacheAndPartialFailures(t *testing.T) {
	redis := miniredis.RunT(t)
	data, raw := filingFixture(t)
	var calls atomic.Int32
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		redis.FastForward(300 * time.Millisecond)
		if r.Header.Get("User-Agent") == "" || strings.Contains(r.URL.Path, "xslF345") {
			t.Error("invalid EDGAR request", r.URL)
		}
		switch r.URL.Host {
		case "data.sec.gov":
			return jsonResponse(raw), nil
		case "www.sec.gov":
			if strings.Contains(r.URL.Path, "company_tickers") {
				return jsonResponse(M{"0": secTicker{CIK: 1045810, Ticker: "NVDA"}}), nil
			}
			if strings.Contains(r.URL.Path, "000119764726000011") {
				return htmlResponse(string(data), 200), nil
			}
			return nil, errors.New("unavailable filing")
		}
		return nil, errors.New("unexpected request")
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	code, pending := callOfficial(t, a.Form4, "/api/form4?symbol=NVDA")
	if code != 503 || pending["code"] != "SNAPSHOT_PENDING" || calls.Load() != 0 {
		t.Fatal(code, pending, calls.Load())
	}
	slot := publicSlot(a.now())
	for _, entry := range []struct{ kind, id string }{{kindSECTickers, "us"}, {kindSECFilings, "0001045810"}, {kindSECForm4, "0001045810"}} {
		a.syncPublicItem(context.Background(), slot, providerFor(t, a, entry.kind), entry.id)
	}
	code, value := callOfficial(t, b.Form4, "/api/form4?symbol=nvda")
	if code != 200 || value["status"] != "partial" || len(arr(value["items"])) != 1 || n(value["failedFilings"]) != 2 || calls.Load() != 5 {
		t.Fatal(code, value, calls.Load())
	}
	b.syncPublicItem(context.Background(), slot, providerFor(t, b, kindSECForm4), "0001045810")
	if calls.Load() != 5 {
		t.Fatal("same-slot duplicate fetch")
	}
	b.now = func() time.Time { return a.now().Add(13 * time.Hour) }
	code, value = callOfficial(t, b.Form4, "/api/form4?symbol=NVDA")
	if code != 200 || value["status"] != "stale" || calls.Load() != 5 {
		t.Fatal(code, value, calls.Load())
	}
	for _, path := range []string{"/api/form4", "/api/form4?symbol=../", "/api/form4?symbol=NVDA&symbol=AAPL"} {
		code, _ := callOfficial(t, a.Form4, path)
		if code != 400 {
			t.Fatal(path, code)
		}
	}
}

func TestForm4ReportingOwnerIsSkippedAndDocumentCacheIsShared(t *testing.T) {
	redis := miniredis.RunT(t)
	data, raw := filingFixture(t)
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	filing := obj(form4Candidates(raw, 1045810, now)[0])
	if _, err := parseForm4(data, filing, 1197647, now); !errors.Is(err, errNotIssuer) {
		t.Fatal(err)
	}
	calls := 0
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) {
		calls++
		redis.FastForward(300 * time.Millisecond)
		return htmlResponse(string(data), 200), nil
	})
	ownerID := "0001197647"
	filing["url"] = strings.Replace(str(filing["url"]), "/1045810/", "/1197647/", 1)
	_ = s.store().SetShared(context.Background(), publicKey(kindSECFilings, ownerID), M{"form4Filings": []any{filing}, "slot": publicSlot(now), "fetchedAt": iso(now)}, officialStale)
	value, err := s.fetchSECForm4(context.Background(), ownerID)
	if err != nil || value["status"] != "ready" || len(arr(value["items"])) != 0 || n(value["skippedFilings"]) != 1 || n(value["failedFilings"]) != 0 {
		t.Fatal(value, err)
	}
	for i := 0; i < 2; i++ {
		rows, err := s.form4DocumentRows(context.Background(), filing, 1045810)
		if err != nil || len(rows) != 1 || calls != 1 {
			t.Fatal(rows, err, calls)
		}
	}
	if ttl := redis.TTL(physicalCacheKey(publicKey("official-sec-form4-doc", str(filing["id"])))); ttl != 95*24*time.Hour {
		t.Fatal("document retention", ttl)
	}
	if !redis.Exists(physicalCacheKey(publicKey("official-sec-form4-doc", str(filing["id"])))) {
		t.Fatal("document cache missing")
	}
}

func TestForm4DeadlineRetainsProgressAndNextRefreshResumes(t *testing.T) {
	redis := miniredis.RunT(t)
	data, raw := filingFixture(t)
	calls := 0
	slow := true
	s := officialFixture(t, redis, func(r *http.Request) (*http.Response, error) {
		calls++
		redis.FastForward(300 * time.Millisecond)
		if calls == 2 && slow {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return htmlResponse(string(data), 200), nil
	})
	filings := form4Candidates(raw, 1045810, s.now())[:2]
	_ = s.store().SetShared(context.Background(), publicKey(kindSECFilings, "0001045810"), M{"form4Filings": filings, "slot": publicSlot(s.now()), "fetchedAt": iso(s.now())}, officialStale)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	value, err := s.fetchSECForm4(ctx, "0001045810")
	if err != nil || value["status"] != "partial" || value["partial"] != true || len(arr(value["items"])) != 1 || n(value["pendingFilings"]) != 1 || calls != 2 {
		t.Fatal(value, err, calls)
	}
	slow = false
	value, err = s.fetchSECForm4(context.Background(), "0001045810")
	if err != nil || value["status"] != "ready" || len(arr(value["items"])) != 2 || calls != 3 {
		t.Fatal(value, err, calls)
	}
}

func TestForm4MigratesExistingSubmissionsAndKeepsPublicCandidatesPrivate(t *testing.T) {
	redis := miniredis.RunT(t)
	data, raw := filingFixture(t)
	calls := 0
	s := officialFixture(t, redis, func(r *http.Request) (*http.Response, error) {
		calls++
		redis.FastForward(300 * time.Millisecond)
		if r.URL.Host == "data.sec.gov" {
			return jsonResponse(raw), nil
		}
		return htmlResponse(string(data), 200), nil
	})
	ctx := context.Background()
	old := normalizeFilings(raw, 1045810, s.now())
	old["slot"] = publicSlot(s.now())
	_ = s.store().SetShared(ctx, publicKey(kindSECFilings, "0001045810"), old, officialStale)
	_ = s.store().SetShared(ctx, publicKey(kindSECTickers, "us"), M{"tickers": M{"NVDA": M{"cik": 1045810}}, "slot": publicSlot(s.now()), "fetchedAt": iso(s.now())}, officialStale)
	value, err := s.fetchSECForm4(ctx, "0001045810")
	if err != nil || len(arr(value["items"])) != 3 || calls != 4 {
		t.Fatal(value, err, calls)
	}
	code, body := callOfficial(t, s.Filings, "/api/filings?symbol=NVDA")
	if code != 200 || body["form4Filings"] != nil || len(arr(body["items"])) != 3 {
		t.Fatal(code, body)
	}
	if s.publicSnapshot(ctx, kindSECFilings, "0001045810")["form4Filings"] == nil {
		t.Fatal("candidates missing from private snapshot")
	}
	value["slot"] = publicSlot(s.now().Add(-13 * time.Hour))
	_ = s.store().SetShared(ctx, publicKey(kindSECForm4, "0001045810"), value, officialStale)
	value["status"], value["partial"] = "partial", true
	body, _ = s.officialBody(context.Background(), "sec", core.CacheResult[M]{Value: value, Stale: true}, nil, nil)
	if body["status"] != "stale" || body["stale"] != true || body["partial"] != true {
		t.Fatal(body)
	}
}

func TestForm4SchedulerRotatesOneCIKPerTickAndRetriesPartial(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected source"); return nil, nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	_ = s.store().SetShared(ctx, publicKey(kindSECTickers, "us"), M{"tickers": M{"NVDA": M{"cik": 1045810}, "AAPL": M{"cik": 320193}}}, officialStale)
	s.registerPublic(ctx, registrySEC, []string{"AAPL"}, 50)
	first := s.form4IDs(ctx)
	second := s.form4IDs(ctx)
	if len(first) != 1 || len(second) != 1 || first[0] == second[0] {
		t.Fatal(first, second)
	}
	p := providerFor(t, s, kindSECForm4)
	s.savePublicItem(ctx, publicSlot(s.now()), p, first[0], M{"status": "partial", "partial": true, "pendingFilings": 1, "items": []any{}}, nil)
	if ttl := redis.TTL(physicalCacheKey(publicKey(kindSECForm4, first[0]) + ":attempt")); ttl != time.Minute {
		t.Fatal(ttl)
	}
	ids := s.form4IDs(ctx)
	if len(ids) != 1 || ids[0] != second[0] {
		t.Fatal(ids)
	}
	s.savePublicItem(ctx, publicSlot(s.now()), p, second[0], M{"status": "ready", "items": []any{}}, nil)
	redis.FastForward(time.Minute)
	ids = s.form4IDs(ctx)
	if len(ids) != 1 || ids[0] != first[0] {
		t.Fatal(ids)
	}
}

func TestForm4NoProgressTimeoutPreservesPreviousSnapshot(t *testing.T) {
	redis := miniredis.RunT(t)
	_, raw := filingFixture(t)
	s := officialFixture(t, redis, func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	ctx := context.Background()
	id := "0001045810"
	_ = s.store().SetShared(ctx, publicKey(kindSECFilings, id), M{"form4Filings": form4Candidates(raw, 1045810, s.now()), "slot": publicSlot(s.now()), "fetchedAt": iso(s.now())}, officialStale)
	previous := M{"status": "ready", "items": []any{M{"id": "previous-trade"}}, "fetchedAt": iso(s.now().Add(-13 * time.Hour)), "slot": publicSlot(s.now().Add(-13 * time.Hour))}
	_ = s.store().SetShared(ctx, publicKey(kindSECForm4, id), previous, officialStale)
	p := publicProvider{kind: kindSECForm4, retention: officialStale, fetch: func(ctx context.Context, id string) (M, error) {
		short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		return s.fetchSECForm4(short, id)
	}}
	s.syncPublicItem(ctx, publicSlot(s.now()), p, id)
	saved := s.publicSnapshot(ctx, kindSECForm4, id)
	if len(arr(saved["items"])) != 1 || obj(arr(saved["items"])[0])["id"] != "previous-trade" || saved["fetchedAt"] != previous["fetchedAt"] || int64(n(saved["slot"])) != int64(n(previous["slot"])) {
		t.Fatal("no-progress refresh replaced previous snapshot", saved)
	}
}

func TestForm4FailureOnlyRetryUsesNegativeDocumentCache(t *testing.T) {
	for _, mode := range []string{"403", "404", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			redis := miniredis.RunT(t)
			data, raw := filingFixture(t)
			calls := 0
			var candidates []any
			s := officialFixture(t, redis, func(r *http.Request) (*http.Response, error) {
				calls++
				redis.FastForward(300 * time.Millisecond)
				valid := strings.ReplaceAll(str(obj(candidates[0])["id"]), "-", "")
				if strings.Contains(r.URL.Path, valid) {
					return htmlResponse(string(data), 200), nil
				}
				switch mode {
				case "403":
					return htmlResponse("blocked", 403), nil
				case "404":
					return htmlResponse("not found", 404), nil
				default:
					return htmlResponse("<invalid", 200), nil
				}
			})
			ctx := context.Background()
			id := "0001045810"
			candidates = form4Candidates(raw, 1045810, s.now())[:2]
			_ = s.store().SetShared(ctx, publicKey(kindSECFilings, id), M{"form4Filings": candidates, "slot": publicSlot(s.now()), "fetchedAt": iso(s.now())}, officialStale)
			p := providerFor(t, s, kindSECForm4)
			s.syncPublicItem(ctx, publicSlot(s.now()), p, id)
			value := s.publicSnapshot(ctx, kindSECForm4, id)
			if value["partial"] != true || n(value["pendingFilings"]) != 0 || n(value["failedFilings"]) != 1 || calls != 2 {
				t.Fatal(value, calls)
			}
			if ttl := redis.TTL(physicalCacheKey(publicKey(kindSECForm4, id) + ":attempt")); ttl != publicRetryDelay {
				t.Fatal("failure-only retry interval", ttl)
			}
			negativeKey := publicKey("official-sec-form4-doc", str(obj(candidates[1])["id"]))
			if ttl := redis.TTL(physicalCacheKey(negativeKey)); ttl != 3*time.Hour {
				t.Fatal("negative retention", ttl)
			}
			redis.FastForward(time.Minute)
			s.syncPublicItem(ctx, publicSlot(s.now()), p, id)
			if calls != 2 {
				t.Fatal("failure retried after one minute", calls)
			}
			redis.FastForward(publicRetryDelay)
			s.syncPublicItem(ctx, publicSlot(s.now()), p, id)
			if calls != 2 {
				t.Fatal("negative cache did not suppress download", calls)
			}
			redis.FastForward(3 * time.Hour)
			if _, err := s.fetchSECForm4(ctx, id); err != nil || calls != 3 {
				t.Fatal("negative cache never expired", err, calls)
			}
		})
	}
}

func TestBoundedDueIDPrefersMissingSnapshotsOverOlderDueIDs(t *testing.T) {
	for _, kind := range []string{kindSECForm4, kindAnalyst} {
		t.Run(kind, func(t *testing.T) {
			redis := miniredis.RunT(t)
			s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected fetch"); return nil, nil })
			ctx := context.Background()
			ids := []string{}
			for i := 0; i < 51; i++ {
				id := fmt.Sprintf("ID%02d", i)
				ids = append(ids, id)
				if i < 50 {
					_ = s.store().SetShared(ctx, publicKey(kind, id), M{"items": []any{}}, officialStale)
					_ = s.store().SetShared(ctx, publicKey(kind, id)+":attempt", M{"slot": publicSlot(s.now().Add(-12 * time.Hour))}, officialStale)
				}
			}
			_ = s.store().SetShared(ctx, publicKey("cursor", kind), ids[20], publicRegistryTTL)
			chosen := s.boundedDueID(ctx, kind, ids)
			if len(chosen) != 1 || chosen[0] != ids[50] {
				t.Fatal("new symbol waited behind old snapshots", chosen)
			}
			_ = s.store().SetShared(ctx, publicKey(kind, ids[50])+":attempt", M{"slot": publicSlot(s.now())}, officialStale)
			chosen = s.boundedDueID(ctx, kind, ids)
			if len(chosen) != 1 || chosen[0] != ids[0] {
				t.Fatal("cursor order changed after missing id was reserved", chosen)
			}
		})
	}
}

func TestForm4SharedRateWaitDoesNotNegativelyCacheAnUnfetchedDocument(t *testing.T) {
	redis := miniredis.RunT(t)
	_, raw := filingFixture(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { t.Fatal("shared rate slot bypassed"); return nil, nil })
	ctx := context.Background()
	if err := s.officialLease(ctx, "official:sec:request-slot:v1", time.Hour); err != nil {
		t.Fatal(err)
	}
	filing := obj(form4Candidates(raw, 1045810, s.now())[0])
	if _, err := s.form4DocumentRows(ctx, filing, 1045810); !errors.Is(err, officialBusy) {
		t.Fatal(err)
	}
	if hit, _ := s.store().Get(ctx, publicKey("official-sec-form4-doc", str(filing["id"])), nil); hit {
		t.Fatal("unfetched filing was negatively cached")
	}
}
