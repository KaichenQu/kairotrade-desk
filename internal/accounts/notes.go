package accounts

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

func (s *Service) listNotes(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.user(w, r)
	if !ok {
		return
	}
	limit, offset := pageParams(r)
	q := map[string]string{"user_id": "eq." + uid, "order": "note_date.desc,created_at.desc", "limit": strconv.Itoa(limit + 1), "offset": strconv.Itoa(offset)}
	if sym := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("symbol"))); sym != "" {
		q["symbol_base"] = "eq." + sym
	}
	v, e := s.sb(r.Context(), "GET", "trade_notes?"+query(q), nil, "")
	if e != nil {
		fail(w, 500, core.RequestLanguage(r).Text("暂时无法读取笔记。", "Failed to fetch notes"))
		return
	}
	rows, hasMore := trimPage(core.Array(v), limit)
	core.JSON(w, 200, map[string]any{"notes": rows, "has_more": hasMore})
}
func (s *Service) deleteNote(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.user(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !idRE.MatchString(id) {
		fail(w, 400, core.RequestLanguage(r).Text("请选择有效的记录。", "Choose a valid entry."))
		return
	}
	q := map[string]string{"id": "eq." + id, "user_id": "eq." + uid, "select": "r2_key"}
	v, e := s.sb(r.Context(), "GET", "trade_notes?"+query(q), nil, "")
	if e != nil {
		fail(w, 500, core.RequestLanguage(r).Text("暂时无法删除笔记。", "Failed to delete note"))
		return
	}
	rows := core.Array(v)
	if len(rows) == 0 {
		fail(w, 404, core.RequestLanguage(r).Text("未找到笔记。", "Note not found"))
		return
	}
	key := core.String(core.Object(rows[0])["r2_key"])
	if !ownedNoteKey(uid, key) {
		core.Logger(s.app).Warn("note_delete_refused", "cause", "object_key_mismatch")
		coded(w, 403, core.RequestLanguage(r).Text("这条笔记无法删除。", "This note cannot be deleted."), "NOTE_DELETE_FORBIDDEN")
		return
	}
	if s.r2Enabled() {
		e = s.r2Delete(r.Context(), key)
		if e != nil {
			fail(w, 500, core.RequestLanguage(r).Text("暂时无法删除笔记。", "Failed to delete note"))
			return
		}
	}
	delete(q, "select")
	_, e = s.sb(r.Context(), "DELETE", "trade_notes?"+query(q), nil, "")
	if e != nil {
		fail(w, 500, core.RequestLanguage(r).Text("暂时无法删除笔记。", "Failed to delete note"))
		return
	}
	core.JSON(w, 200, map[string]any{"ok": true})
}

func ownedNoteKey(uid, key string) bool {
	// Canonical storage uses notes/<uid>/<filename>.md; retain older flat
	// filenames while rejecting foreign owners and encoded/path traversal.
	if uid == "" || strings.ContainsAny(uid, "/\\%\x00\r\n") || !strings.HasPrefix(key, "notes/"+uid+"/") {
		return false
	}
	name := strings.TrimPrefix(key, "notes/"+uid+"/")
	return len(name) > len(".md") && strings.HasSuffix(name, ".md") && !strings.ContainsAny(name, "/\\%\x00\r\n")
}

const normalizeSystem = `You convert raw trading records (markdown notes, CSV rows, or free text) into canonical trade notes.
Respond with JSON: {"notes": [{...}]} — one object per distinct trade/observation.
Each note object has exactly these keys:
symbol (ticker string as written), date (YYYY-MM-DD; null if truly absent),
direction ("long" | "short" | "neutral"), entry_price, stop_loss, take_profit,
risk_reward (numbers or null), outcome ("win" | "loss" | "breakeven" | "open" | "unknown"),
confidence (integer 1-5 or null), analysis_type (short lowercase string),
body (the original text for this trade, verbatim, in its original language).
Use null for anything unknown. Never invent prices. For CSV input, emit one note per data row.`

func (s *Service) importNotes(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.user(w, r)
	if !ok {
		return
	}
	b, e := core.ReadJSON(r)
	r = core.WithRequestLanguage(r, core.String(b["lang"]))
	if e != nil {
		fail(w, 400, core.RequestLanguage(r).Text("请求格式无效。", "Invalid request."))
		return
	}
	lang := core.RequestLanguage(r)
	typ := core.String(b["type"])
	v, e := s.sb(r.Context(), "GET", "trade_notes?"+query(map[string]string{"user_id": "eq." + uid, "select": "body_hash"}), nil, "")
	if e != nil {
		fail(w, 500, core.RequestLanguage(r).Text("导入失败。", "Import failed"))
		return
	}
	seen := map[string]bool{}
	for _, x := range core.Array(v) {
		seen[core.String(core.Object(x)["body_hash"])] = true
	}
	imported, skipped, errs := []any{}, []any{}, []any{}
	charged := 0
	store := func(c map[string]any, body string) {
		c["source"] = typ
		n, e := renderNote(uid, c, body, "")
		if e != nil {
			input := str(c["symbol"])
			if input == "" {
				input = str(c["symbol_raw"])
			}
			if input == "" {
				input = "?"
			}
			errs = append(errs, map[string]any{"input": input, "message": core.ErrorText(lang, e)})
			return
		}
		if seen[n.hash] {
			skipped = append(skipped, map[string]any{"reason": "duplicate", "body_hash": n.hash})
			return
		}
		saved, e := s.storeRendered(r.Context(), uid, n)
		if e != nil {
			errs = append(errs, map[string]any{"input": n.fields["symbol"], "message": lang.Text("无法保存笔记，请稍后重试。", "Could not save the note. Please try again later.")})
			return
		}
		seen[n.hash] = true
		imported = append(imported, map[string]any{"id": saved["id"], "symbol": n.fields["symbol"], "date": n.fields["date"], "r2_key": saved["r2_key"]})
	}
	finish := func() {
		status := 400
		if len(imported) > 0 {
			status = 201
		}
		core.JSON(w, status, map[string]any{"imported": imported, "skipped": skipped, "errors": errs, "charged": charged})
	}
	if typ == "web_form" {
		b["symbol_raw"] = b["symbol"]
		b["analysis_type"] = "manual"
		store(b, core.String(b["note"]))
		finish()
		return
	}
	if typ != "md_upload" && typ != "csv" && typ != "freetext" {
		fail(w, 400, lang.Text("请选择支持的导入类型。", "Choose a supported import type."))
		return
	}
	raw, yes := b["raw"].(string)
	if !yes || strings.TrimSpace(raw) == "" {
		coded(w, 400, core.RequestLanguage(r).Text("请粘贴或上传要导入的内容。", "Paste or upload the content you want to import."), "IMPORT_CONTENT_REQUIRED")
		return
	}
	if len(raw) > 2<<20 {
		fail(w, 400, core.RequestLanguage(r).Text("单次最多导入 2 MB。", "Content too large (max 2MB per request)"))
		return
	}
	if typ == "md_upload" {
		fm, body, yes := parseMD(raw)
		if yes {
			date := normDate(filenameDate.FindString(core.String(b["filename"])))
			c := fm
			if str(fm["symbol"]) != "" || str(fm["symbol_raw"]) != "" {
				if str(c["symbol_raw"]) == "" {
					c["symbol_raw"] = c["symbol"]
				}
				if str(c["date"]) == "" {
					c["date"] = date
				}
			} else {
				c = mapFrontmatter(fm, date)
			}
			c["source"] = typ
			if _, err := validateNote(c); err == nil {
				store(c, body)
				finish()
				return
			}
		}
	}
	if s.app.Get("DEEPSEEK_API_KEY", "") == "" {
		core.Logger(s.app).Warn("ai_import_unavailable", "cause", "model_key_missing")
		coded(w, 503, core.RequestLanguage(r).Text("AI 导入暂不可用。", "AI import is temporarily unavailable."), "AI_IMPORT_UNAVAILABLE")
		return
	}
	chunks := []string{}
	dataRows := 0
	if typ == "csv" {
		lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(raw), "\r\n", "\n"), "\n")
		rows := lines[1:]
		dataRows = len(rows)
		if len(rows) > 200 {
			fail(w, 400, core.RequestLanguage(r).Text("单次最多导入 200 条记录。", "Too many rows (max 200 per request)"))
			return
		}
		for i := 0; i < len(rows); i += 50 {
			chunks = append(chunks, lines[0]+"\n"+strings.Join(rows[i:min(i+50, len(rows))], "\n"))
		}
	} else {
		chunks = append(chunks, raw)
	}
	if len(chunks) == 0 {
		fail(w, 400, core.RequestLanguage(r).Text("未找到可导入的记录。", "No import rows found"))
		return
	}
	budget, err := s.planImport(len(chunks))
	if err != nil {
		coded(w, 503, core.RequestLanguage(r).Text("导入费用上限尚未配置。", "The import spending limit has not been set."), "IMPORT_BUDGET_UNAVAILABLE")
		return
	}
	lease, decision, err := core.BeginUsage(r.Context(), s.app, "note_import", budget.maximum)
	if err != nil {
		coded(w, 503, core.RequestLanguage(r).Text("额度服务暂时不可用。", "Credits are temporarily unavailable. Please try again later."), "CREDITS_UNAVAILABLE")
		return
	}
	if !decision.Allowed {
		core.JSON(w, 402, map[string]any{"needCredits": true, "balance": decision.Balance, "need": decision.Need})
		return
	}
	defer lease.Release()
	actual := 0
	for i, chunk := range chunks {
		out, usage, err := llm.New(s.app).CompleteJSONBounded(r.Context(), normalizeSystem, []any{map[string]any{"role": "user", "content": chunk}}, budget.outputLimit)
		if err != nil && actual == 0 {
			fail(w, 500, core.RequestLanguage(r).Text("导入失败。", "Import failed"))
			return
		}
		if err != nil {
			// Earlier chunks are already stored; charge for them and report the rest.
			errs = append(errs, map[string]any{"input": skippedRange("chunk", i+1, len(chunks), lang), "message": lang.Text("未导入（", "Not imported (") + skippedRange("row", i*50+1, dataRows, lang) + lang.Text("）", ")")})
			break
		}
		fee, usageErr := budget.charge(usage.PromptTokens, usage.CompletionTokens)
		if !usage.Valid || usageErr != nil || actual > budget.maximum-fee {
			_ = lease.Pending()
			coded(w, 503, core.RequestLanguage(r).Text("导入额度正在核对，请勿重复导入。", "We’re checking the credits for this import. Please wait before importing again."), "ACCOUNTING_PENDING")
			return
		}
		actual += fee
		notes := core.Array(out["notes"])
		for _, x := range notes[:min(200, len(notes))] {
			c := core.Object(x)
			c["symbol_raw"] = c["symbol"]
			if str(c["analysis_type"]) == "" {
				c["analysis_type"] = "unknown"
			}
			store(c, core.String(c["body"]))
		}
	}
	settlement, err := lease.Complete(actual)
	if err != nil {
		coded(w, 503, core.RequestLanguage(r).Text("导入额度正在核对，请勿重复导入。", "We’re checking the credits for this import. Please wait before importing again."), "ACCOUNTING_PENDING")
		return
	}
	charged = settlement.Charged
	finish()
}

// skippedRange renders "chunk 2" for a single item and "chunks 2-4" for a span.
func skippedRange(word string, from, to int, lang core.Language) string {
	unit := lang.Text("行", "row")
	if word == "chunk" {
		unit = lang.Text("批", "chunk")
	}
	if from >= to {
		return fmt.Sprintf(lang.Text("第 %[1]d %[2]s", "%[2]s %[1]d"), from, unit)
	}
	return fmt.Sprintf(lang.Text("第 %[1]d–%[2]d %[3]s", "%[3]ss %[1]d-%[2]d"), from, to, unit)
}
