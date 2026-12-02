package pgstore

import (
	"context"
	"sort"
	"strings"
	"time"
)

const (
	defaultMemoryAnchorLimit     = 5
	defaultMemoryWindowBefore    = 5
	defaultMemoryWindowAfter     = 5
	defaultMemoryMaxTotalMessage = 60
)

type MemoryQueryParams struct {
	GroupID   string
	StartTime *time.Time
	EndTime   *time.Time
	QQIDs     []string
	Aliases   []string
	Keywords  []string
	Limit     int
}

type MemoryRecallWindow struct {
	Messages []StoredMessage
}

func (p MemoryQueryParams) HasTimeFilter() bool {
	return p.StartTime != nil || p.EndTime != nil
}

func (p MemoryQueryParams) HasPersonFilter() bool {
	return len(cleanNonEmptyStrings(p.QQIDs)) > 0 || len(cleanNonEmptyStrings(p.Aliases)) > 0
}

func (p MemoryQueryParams) HasKeywordFilter() bool {
	return len(cleanNonEmptyStrings(p.Keywords)) > 0
}

func (p MemoryQueryParams) HasAnyFilter() bool {
	return p.HasTimeFilter() || p.HasPersonFilter() || p.HasKeywordFilter()
}

func cleanNonEmptyStrings(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

func escapeLikePattern(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(value) + "%"
}

func buildMemoryAnchorQuery(params MemoryQueryParams) (string, []any) {
	limit := params.Limit
	if limit <= 0 {
		limit = defaultMemoryAnchorLimit
	}

	whereParts := []string{"m.group_id = ?"}
	args := []any{params.GroupID}

	if params.StartTime != nil {
		whereParts = append(whereParts, `m."time" >= ?`)
		args = append(args, *params.StartTime)
	}
	if params.EndTime != nil {
		whereParts = append(whereParts, `m."time" <= ?`)
		args = append(args, *params.EndTime)
	}

	qqIDs := cleanNonEmptyStrings(params.QQIDs)
	aliases := cleanNonEmptyStrings(params.Aliases)
	if len(qqIDs) > 0 || len(aliases) > 0 {
		personParts := make([]string, 0, 3+len(aliases))
		if len(qqIDs) > 0 {
			personParts = append(personParts,
				"m.sender_id IN ?",
				"EXISTS (SELECT 1 FROM at_user a WHERE a.message_id = m.message_id AND a.user_id IN ?)",
				"EXISTS (SELECT 1 FROM message rm WHERE rm.message_id = m.reply_id AND rm.sender_id IN ?)",
			)
			args = append(args, qqIDs, qqIDs, qqIDs)
		}
		for _, alias := range aliases {
			personParts = append(personParts, `COALESCE(m.text, '') ILIKE ? ESCAPE '\'`)
			args = append(args, escapeLikePattern(alias))
		}
		whereParts = append(whereParts, "("+strings.Join(personParts, " OR ")+")")
	}

	keywords := cleanNonEmptyStrings(params.Keywords)
	if len(keywords) > 0 {
		kwParts := make([]string, 0, len(keywords))
		for _, kw := range keywords {
			kwParts = append(kwParts, `COALESCE(m.text, '') ILIKE ? ESCAPE '\'`)
			args = append(args, escapeLikePattern(kw))
		}
		whereParts = append(whereParts, "("+strings.Join(kwParts, " OR ")+")")
	}

	query := `
		SELECT
			m.message_id,
			m."time",
			COALESCE(m.sender_id, '') AS sender_id,
			COALESCE(u.nickname, '') AS nickname,
			COALESCE(m.card, '') AS card,
			COALESCE(m.text, '') AS text,
			COALESCE(m.raw_message, '') AS raw_message,
			COALESCE(m.raw_json::text, '') AS raw_json
		FROM message m
		LEFT JOIN "user" u ON m.sender_id = u.user_id
		WHERE ` + strings.Join(whereParts, " AND ") + `
		ORDER BY m."time" DESC, m.message_id DESC
		LIMIT ?
	`
	args = append(args, limit)
	return query, args
}

func (s *Store) SearchMemoryAnchors(ctx context.Context, params MemoryQueryParams) ([]StoredMessage, error) {
	if s == nil || s.db == nil || strings.TrimSpace(params.GroupID) == "" || !params.HasAnyFilter() {
		return nil, nil
	}
	query, args := buildMemoryAnchorQuery(params)
	var rows []StoredMessage
	if err := s.db.WithContext(ctx).Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) SearchMemoryAnchorsWithFallback(ctx context.Context, params MemoryQueryParams) ([]StoredMessage, error) {
	anchors, err := s.SearchMemoryAnchors(ctx, params)
	if err != nil || len(anchors) > 0 {
		return anchors, err
	}

	// Relax one dimension at a time when strict multi-condition query returns nothing.
	if params.HasTimeFilter() && params.HasPersonFilter() && params.HasKeywordFilter() {
		relaxedNoPerson := params
		relaxedNoPerson.QQIDs = nil
		relaxedNoPerson.Aliases = nil
		anchors, err = s.SearchMemoryAnchors(ctx, relaxedNoPerson)
		if err != nil || len(anchors) > 0 {
			return anchors, err
		}

		relaxedNoTime := params
		relaxedNoTime.StartTime = nil
		relaxedNoTime.EndTime = nil
		return s.SearchMemoryAnchors(ctx, relaxedNoTime)
	}
	return nil, nil
}

func (s *Store) ExpandMessageWindow(ctx context.Context, groupID string, anchor StoredMessage, before int, after int) ([]StoredMessage, error) {
	if s == nil || s.db == nil || strings.TrimSpace(groupID) == "" || anchor.MessageID == "" {
		return nil, nil
	}
	if before < 0 {
		before = 0
	}
	if after < 0 {
		after = 0
	}

	var beforeRows []StoredMessage
	if before > 0 {
		err := s.db.WithContext(ctx).Raw(`
			SELECT
				m.message_id,
				m."time",
				COALESCE(m.sender_id, '') AS sender_id,
				COALESCE(u.nickname, '') AS nickname,
				COALESCE(m.card, '') AS card,
				COALESCE(m.text, '') AS text,
				COALESCE(m.raw_message, '') AS raw_message,
				COALESCE(m.raw_json::text, '') AS raw_json
			FROM message m
			LEFT JOIN "user" u ON m.sender_id = u.user_id
			WHERE m.group_id = ?
				AND (m."time" < ? OR (m."time" = ? AND m.message_id < ?))
			ORDER BY m."time" DESC, m.message_id DESC
			LIMIT ?
		`, groupID, anchor.Time, anchor.Time, anchor.MessageID, before).Scan(&beforeRows).Error
		if err != nil {
			return nil, err
		}
		for i, j := 0, len(beforeRows)-1; i < j; i, j = i+1, j-1 {
			beforeRows[i], beforeRows[j] = beforeRows[j], beforeRows[i]
		}
	}

	var afterRows []StoredMessage
	if after > 0 {
		err := s.db.WithContext(ctx).Raw(`
			SELECT
				m.message_id,
				m."time",
				COALESCE(m.sender_id, '') AS sender_id,
				COALESCE(u.nickname, '') AS nickname,
				COALESCE(m.card, '') AS card,
				COALESCE(m.text, '') AS text,
				COALESCE(m.raw_message, '') AS raw_message,
				COALESCE(m.raw_json::text, '') AS raw_json
			FROM message m
			LEFT JOIN "user" u ON m.sender_id = u.user_id
			WHERE m.group_id = ?
				AND (m."time" > ? OR (m."time" = ? AND m.message_id > ?))
			ORDER BY m."time" ASC, m.message_id ASC
			LIMIT ?
		`, groupID, anchor.Time, anchor.Time, anchor.MessageID, after).Scan(&afterRows).Error
		if err != nil {
			return nil, err
		}
	}

	result := make([]StoredMessage, 0, len(beforeRows)+1+len(afterRows))
	result = append(result, beforeRows...)
	result = append(result, anchor)
	result = append(result, afterRows...)
	return result, nil
}

func (s *Store) RecallMemoryWindows(ctx context.Context, params MemoryQueryParams, before int, after int, maxTotalMessages int) ([]MemoryRecallWindow, error) {
	if before <= 0 {
		before = defaultMemoryWindowBefore
	}
	if after <= 0 {
		after = defaultMemoryWindowAfter
	}
	if maxTotalMessages <= 0 {
		maxTotalMessages = defaultMemoryMaxTotalMessage
	}

	anchors, err := s.SearchMemoryAnchorsWithFallback(ctx, params)
	if err != nil || len(anchors) == 0 {
		return nil, err
	}

	rawWindows := make([][]StoredMessage, 0, len(anchors))
	for _, anchor := range anchors {
		window, err := s.ExpandMessageWindow(ctx, params.GroupID, anchor, before, after)
		if err != nil {
			return nil, err
		}
		if len(window) > 0 {
			rawWindows = append(rawWindows, window)
		}
	}
	return mergeRecallWindows(rawWindows, maxTotalMessages), nil
}

func compareStoredMessage(a StoredMessage, b StoredMessage) int {
	if a.Time.Before(b.Time) {
		return -1
	}
	if a.Time.After(b.Time) {
		return 1
	}
	return strings.Compare(a.MessageID, b.MessageID)
}

func mergeRecallWindows(rawWindows [][]StoredMessage, maxTotal int) []MemoryRecallWindow {
	type indexedWindow struct {
		messages []StoredMessage
		start    StoredMessage
		end      StoredMessage
	}

	valid := make([]indexedWindow, 0, len(rawWindows))
	for _, win := range rawWindows {
		if len(win) == 0 {
			continue
		}
		sorted := append([]StoredMessage(nil), win...)
		sort.Slice(sorted, func(i, j int) bool {
			return compareStoredMessage(sorted[i], sorted[j]) < 0
		})
		valid = append(valid, indexedWindow{
			messages: sorted,
			start:    sorted[0],
			end:      sorted[len(sorted)-1],
		})
	}
	if len(valid) == 0 {
		return nil
	}

	sort.Slice(valid, func(i, j int) bool {
		return compareStoredMessage(valid[i].start, valid[j].start) < 0
	})

	merged := make([]MemoryRecallWindow, 0, len(valid))
	totalCount := 0

	appendUnique := func(dst []StoredMessage, src []StoredMessage) []StoredMessage {
		seen := make(map[string]struct{}, len(dst))
		for _, m := range dst {
			seen[m.MessageID] = struct{}{}
		}
		for _, m := range src {
			if _, ok := seen[m.MessageID]; ok {
				continue
			}
			if maxTotal > 0 && totalCount >= maxTotal {
				break
			}
			seen[m.MessageID] = struct{}{}
			dst = append(dst, m)
			totalCount++
		}
		sort.Slice(dst, func(i, j int) bool {
			return compareStoredMessage(dst[i], dst[j]) < 0
		})
		return dst
	}

	for _, item := range valid {
		if maxTotal > 0 && totalCount >= maxTotal {
			break
		}
		if len(merged) == 0 {
			msgs := appendUnique(nil, item.messages)
			if len(msgs) > 0 {
				merged = append(merged, MemoryRecallWindow{Messages: msgs})
			}
			continue
		}
		last := &merged[len(merged)-1]
		lastEnd := last.Messages[len(last.Messages)-1]
		if compareStoredMessage(item.start, lastEnd) <= 0 {
			last.Messages = appendUnique(last.Messages, item.messages)
		} else {
			msgs := appendUnique(nil, item.messages)
			if len(msgs) > 0 {
				merged = append(merged, MemoryRecallWindow{Messages: msgs})
			}
		}
	}
	return merged
}
