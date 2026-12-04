package market

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"kairotrade/internal/core"
)

var errNotIssuer = errors.New("Form 4 belongs to another issuer")

var secXSL = regexp.MustCompile(`^xslF345X[0-9]+/`)

type form4Owner struct {
	ID struct {
		Name string `xml:"rptOwnerName"`
	} `xml:"reportingOwnerId"`
	Relationship struct {
		Director   string `xml:"isDirector"`
		Officer    string `xml:"isOfficer"`
		TenPercent string `xml:"isTenPercentOwner"`
		Other      string `xml:"isOther"`
		Title      string `xml:"officerTitle"`
		OtherText  string `xml:"otherText"`
	} `xml:"reportingOwnerRelationship"`
}

type form4Document struct {
	XMLName      xml.Name     `xml:"ownershipDocument"`
	Type         string       `xml:"documentType"`
	CIK          string       `xml:"issuer>issuerCik"`
	Owners       []form4Owner `xml:"reportingOwner"`
	Transactions []struct {
		Security         string `xml:"securityTitle>value"`
		Date             string `xml:"transactionDate>value"`
		Code             string `xml:"transactionCoding>transactionCode"`
		Shares           string `xml:"transactionAmounts>transactionShares>value"`
		Price            string `xml:"transactionAmounts>transactionPricePerShare>value"`
		AcquiredDisposed string `xml:"transactionAmounts>transactionAcquiredDisposedCode>value"`
		OwnedAfter       string `xml:"postTransactionAmounts>sharesOwnedFollowingTransaction>value"`
		Ownership        string `xml:"ownershipNature>directOrIndirectOwnership>value"`
	} `xml:"nonDerivativeTable>nonDerivativeTransaction"`
}

func form4Candidates(raw secSubmissions, cik int64, now time.Time) []any {
	out := []any{}
	cutoff := now.UTC().AddDate(0, 0, -90).Format("2006-01-02")
	for _, item := range secFilingItems(raw, cik, now) {
		row := obj(item)
		if row["form"] == "4" && str(row["date"]) >= cutoff {
			out = append(out, row)
			if len(out) == 25 {
				break
			}
		}
	}
	return out
}

func form4Number(value string) any {
	v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if _, finite := number(v); err != nil || !finite || v < 0 {
		return nil
	}
	return v
}

func parseForm4(data []byte, filing M, cik int64, now time.Time) ([]any, error) {
	var doc form4Document
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, errors.New("invalid Form 4 XML")
	}
	issuer, err := strconv.ParseInt(strings.TrimSpace(doc.CIK), 10, 64)
	if err != nil || issuer <= 0 || doc.Type != "4" || len(doc.Owners) == 0 {
		return nil, errors.New("invalid Form 4 issuer or document")
	}
	if issuer != cik {
		return nil, errNotIssuer
	}
	owners := []any{}
	for _, owner := range doc.Owners {
		if strings.TrimSpace(owner.ID.Name) == "" {
			continue
		}
		yes := func(v string) bool { return v == "1" || strings.EqualFold(v, "true") }
		r := owner.Relationship
		owners = append(owners, M{"name": strings.TrimSpace(owner.ID.Name), "isDirector": yes(r.Director), "isOfficer": yes(r.Officer), "isTenPercentOwner": yes(r.TenPercent), "isOther": yes(r.Other), "officerTitle": strings.TrimSpace(r.Title), "otherText": strings.TrimSpace(r.OtherText)})
	}
	if len(owners) == 0 {
		return nil, errors.New("Form 4 owner missing")
	}
	rows := []any{}
	for i, tx := range doc.Transactions {
		date, err := time.Parse("2006-01-02", tx.Date)
		if err != nil || date.After(now) || len(tx.Code) != 1 || tx.Code[0] < 'A' || tx.Code[0] > 'Z' || (tx.AcquiredDisposed != "A" && tx.AcquiredDisposed != "D") {
			continue
		}
		action := "other"
		if tx.Code == "P" {
			action = "buy"
		} else if tx.Code == "S" {
			action = "sell"
		}
		rows = append(rows, M{"id": fmt.Sprintf("%s:%d", filing["id"], i), "owners": owners, "securityTitle": tx.Security, "transactionDate": tx.Date, "code": tx.Code, "action": action, "shares": form4Number(tx.Shares), "pricePerShare": form4Number(tx.Price), "acquiredDisposed": tx.AcquiredDisposed, "sharesOwnedAfter": form4Number(tx.OwnedAfter), "ownership": tx.Ownership, "filingDate": filing["date"], "url": filing["url"]})
	}
	return rows, nil
}

func (s *Service) fetchSECForm4(ctx context.Context, id string) (M, error) {
	if s.secAgent() == "" {
		return nil, errors.New("SEC contact missing")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cik, err := strconv.ParseInt(id, 10, 64)
	if err != nil || cik <= 0 {
		return nil, errors.New("invalid CIK")
	}
	submissions := s.publicSnapshot(ctx, kindSECFilings, id)
	if submissions == nil || submissions["form4Filings"] == nil || s.officialResult(submissions).Stale {
		submissions, err = s.fetchSECSubmissions(ctx, cik)
		if err != nil {
			return nil, err
		}
		submissions["slot"] = publicSlot(s.now())
		if err := s.store().SetShared(ctx, publicKey(kindSECFilings, id), submissions, officialStale); err != nil {
			return nil, err
		}
	}
	candidates := arr(submissions["form4Filings"])
	candidates = candidates[:min(len(candidates), 25)]
	rows := []any{}
	failed, processed, skipped := 0, 0, 0
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		parsed, err := s.form4DocumentRows(ctx, obj(candidate), cik)
		if err != nil && ctx.Err() != nil {
			break
		}
		if errors.Is(err, errNotIssuer) {
			skipped++
			processed++
			continue
		}
		if err != nil {
			failed++
			continue
		}
		processed++
		rows = append(rows, parsed...)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}
	pending := len(candidates) - processed - failed
	if len(candidates) > 0 && processed == 0 {
		return nil, errors.New("Form 4 documents unavailable")
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return str(obj(rows[i])["transactionDate"]) > str(obj(rows[j])["transactionDate"])
	})
	partial := failed > 0 || pending > 0
	status := "ready"
	if partial {
		status = "partial"
	}
	var asOf any
	if len(rows) > 0 {
		asOf = obj(rows[0])["transactionDate"]
	}
	return M{"status": status, "partial": partial, "items": rows, "asOf": asOf, "fetchedAt": iso(s.now()), "filingCount": len(candidates), "processedFilings": processed, "skippedFilings": skipped, "failedFilings": failed, "pendingFilings": pending, "windowDays": 90, "filingLimit": 25}, nil
}

// An accession is immutable and may appear under both an issuer and a reporting owner's CIK.
func (s *Service) form4DocumentRows(ctx context.Context, filing M, cik int64) ([]any, error) {
	accession := str(filing["id"])
	if !secAccession.MatchString(accession) {
		return nil, errors.New("invalid accession")
	}
	key := publicKey("official-sec-form4-doc", accession)
	var saved M
	hit, err := s.store().Get(ctx, key, &saved)
	if err != nil {
		return nil, err
	}
	if !hit {
		token, acquired, err := s.store().Acquire(ctx, key+":load", 15*time.Second)
		if err != nil {
			return nil, err
		}
		if !acquired {
			return nil, core.ErrCacheBusy
		}
		defer s.store().Release(context.WithoutCancel(ctx), key+":load", token)
		if hit, _ := s.store().Get(ctx, key, &saved); !hit {
			target := str(filing["url"])
			prefix := fmt.Sprintf("https://www.sec.gov/Archives/edgar/data/%d/%s/", cik, strings.ReplaceAll(accession, "-", ""))
			if !strings.HasPrefix(target, prefix) {
				return nil, errors.New("invalid filing URL")
			}
			target = prefix + secXSL.ReplaceAllString(strings.TrimPrefix(target, prefix), "")
			unavailable := true
			defer func() {
				if unavailable && ctx.Err() == nil {
					saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
					defer cancel()
					_ = s.store().SetShared(saveCtx, key, M{"unavailable": true}, 3*time.Hour)
				}
			}()
			data, err := s.secBytes(ctx, target)
			if err != nil {
				unavailable = !errors.Is(err, officialBusy) && !errors.Is(err, core.ErrCacheUnavailable)
				return nil, err
			}
			var document form4Document
			if xml.Unmarshal(data, &document) != nil {
				return nil, errors.New("invalid Form 4 XML")
			}
			issuer, err := strconv.ParseInt(strings.TrimSpace(document.CIK), 10, 64)
			if err != nil {
				return nil, errors.New("invalid Form 4 issuer")
			}
			rows, err := parseForm4(data, filing, issuer, s.now())
			if err != nil {
				return nil, err
			}
			unavailable = false
			saved = M{"issuerCIK": issuer, "items": rows}
			// Preserve completed documents even when the aggregate refresh exhausts its budget.
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			err = s.store().SetShared(saveCtx, key, saved, 95*24*time.Hour)
			cancel()
			if err != nil {
				return nil, err
			}
		}
	}
	if saved["unavailable"] == true {
		return nil, errors.New("Form 4 document unavailable")
	}
	if int64(n(saved["issuerCIK"])) != cik {
		return nil, errNotIssuer
	}
	return arr(saved["items"]), nil
}

func (s *Service) Form4(w http.ResponseWriter, r *http.Request) {
	symbol, valid := query(r, "symbol", "")
	if !valid {
		core.JSON(w, 400, M{"code": "INVALID_SYMBOL", "error": core.RequestLanguage(r).Text("请提供有效的股票代码。", "Enter a valid stock ticker.")})
		return
	}
	body, status := s.secSymbolData(core.WithRequestLanguage(r, "").Context(), symbol, true)
	w.Header().Set("Cache-Control", "no-store")
	body["items"] = withoutRecordURLs(arr(body["items"]))
	core.JSON(w, status, body)
}
