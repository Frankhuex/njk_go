package pgstore

import (
	"context"
	"strings"
	"time"
)

type StoredGroupContext struct {
	ID        int64
	GroupID   string
	Version   int
	Content   string
	CreatedAt time.Time
}

func (s *Store) LatestGroupContext(ctx context.Context, groupID string) (*StoredGroupContext, error) {
	if s == nil || s.db == nil || strings.TrimSpace(groupID) == "" {
		return nil, nil
	}
	var rows []StoredGroupContext
	err := s.db.WithContext(ctx).Raw(`
		SELECT id, group_id, version, content, created_at
		FROM group_context
		WHERE group_id = ?
		ORDER BY version DESC
		LIMIT 1
	`, groupID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

func (s *Store) SaveGroupContext(ctx context.Context, groupID string, content string) (*StoredGroupContext, error) {
	if s == nil || s.db == nil || strings.TrimSpace(groupID) == "" {
		return nil, nil
	}
	var saved StoredGroupContext
	err := s.db.WithContext(ctx).Raw(`
		INSERT INTO group_context (group_id, version, content)
		SELECT ?, COALESCE(MAX(version), 0) + 1, ?
		FROM group_context
		WHERE group_id = ?
		RETURNING id, group_id, version, content, created_at
	`, groupID, content, groupID).Scan(&saved).Error
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

func (s *Store) ActiveGroupIDsSince(ctx context.Context, since time.Time) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	var groupIDs []string
	err := s.db.WithContext(ctx).Raw(`
		SELECT DISTINCT group_id
		FROM message
		WHERE group_id IS NOT NULL AND group_id <> '' AND "time" >= ?
		ORDER BY group_id ASC
	`, since).Scan(&groupIDs).Error
	if err != nil {
		return nil, err
	}
	return groupIDs, nil
}
