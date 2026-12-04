package accounts

import (
	"context"
)

func (s *Service) storeRendered(ctx context.Context, uid string, n renderedNote) (map[string]any, error) {
	if s.r2Enabled() {
		if err := s.r2Put(ctx, n.key, n.md); err != nil {
			return nil, err
		}
	}
	return s.upsertNoteIndex(ctx, uid, n.fields, n.key, n.hash)
}

func (s *Service) upsertNoteIndex(ctx context.Context, uid string, fields map[string]any, key, hash string) (map[string]any, error) {
	row := map[string]any{"user_id": uid, "symbol_base": fields["symbol"], "symbol_raw": fields["symbol_raw"], "note_date": fields["date"], "r2_key": key, "body_hash": hash, "updated_at": iso(s.now())}
	for _, k := range frontKeys[3:] {
		row[k] = fields[k]
	}
	value, err := s.sb(ctx, "POST", "trade_notes?on_conflict=user_id,r2_key", row, "resolution=merge-duplicates,return=representation")
	return first(value), err
}
