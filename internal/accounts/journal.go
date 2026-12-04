package accounts

import (
	"kairotrade/internal/core"
	"net/http"
	"strconv"
	"strings"
)

func (s *Service) listJournal(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.user(w, r)
	if !ok {
		return
	}
	limit, offset := pageParams(r)
	v, e := s.sb(r.Context(), "GET", "journal_entries?"+query(map[string]string{"user_id": "eq." + uid, "order": "created_at.desc", "limit": strconv.Itoa(limit + 1), "offset": strconv.Itoa(offset)}), nil, "")
	if e != nil {
		fail(w, 500, core.RequestLanguage(r).Text("暂时无法读取交易日志。", "Failed to fetch journal"))
		return
	}
	rows, hasMore := trimPage(core.Array(v), limit)
	core.JSON(w, 200, map[string]any{"entries": rows, "has_more": hasMore})
}
func (s *Service) createJournal(w http.ResponseWriter, r *http.Request) {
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
	symbol := strings.TrimSpace(core.String(b["symbol"]))
	note := strings.TrimSpace(core.String(b["note"]))
	typ := core.String(b["entry_type"])
	if _, yes := b["entry_type"]; !yes {
		typ = "observation"
	}
	if symbol == "" {
		fail(w, 400, core.RequestLanguage(r).Text("请输入股票代码。", "Enter a stock ticker."))
		return
	}
	if note == "" {
		fail(w, 400, core.RequestLanguage(r).Text("请输入笔记内容。", "Enter a note."))
		return
	}
	if typ != "observation" && typ != "entry" && typ != "exit" && typ != "review" {
		coded(w, 400, core.RequestLanguage(r).Text("请选择记录类型：观察、入场、离场或复盘。", "Choose an entry type: observation, entry, exit, or review."), "INVALID_ENTRY_TYPE")
		return
	}
	v, e := s.sb(r.Context(), "POST", "journal_entries", map[string]any{"user_id": uid, "symbol": strings.ToUpper(symbol), "entry_type": typ, "note": note}, "return=representation")
	if e != nil {
		fail(w, 500, core.RequestLanguage(r).Text("无法保存记录。", "Failed to create entry"))
		return
	}
	core.JSON(w, 201, map[string]any{"entry": first(v)})
}
func (s *Service) deleteJournal(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.user(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !idRE.MatchString(id) {
		fail(w, 400, core.RequestLanguage(r).Text("请选择有效的记录。", "Choose a valid entry."))
		return
	}
	v, e := s.sb(r.Context(), "DELETE", "journal_entries?"+query(map[string]string{"id": "eq." + id, "user_id": "eq." + uid}), nil, "return=representation")
	if e != nil {
		fail(w, 500, core.RequestLanguage(r).Text("无法删除记录。", "Failed to delete entry"))
		return
	}
	if len(core.Array(v)) == 0 {
		fail(w, 404, core.RequestLanguage(r).Text("未找到这条记录。", "Entry not found"))
		return
	}
	core.JSON(w, 200, map[string]any{"ok": true})
}
