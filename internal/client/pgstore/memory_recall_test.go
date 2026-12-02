package pgstore

import (
	"strings"
	"testing"
	"time"
)

func TestBuildMemoryAnchorQueryAllDimensions(t *testing.T) {
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	end := time.Date(2026, 12, 1, 18, 0, 0, 0, time.Local)

	query, args := buildMemoryAnchorQuery(MemoryQueryParams{
		GroupID:   "10001",
		StartTime: &start,
		EndTime:   &end,
		QQIDs:     []string{"12345", "12345"},
		Aliases:   []string{"老王"},
		Keywords:  []string{"火锅", "50%"},
		Limit:     5,
	})

	for _, fragment := range []string{
		`m.group_id = ?`,
		`m."time" >= ?`,
		`m."time" <= ?`,
		`m.sender_id IN ?`,
		`FROM at_user a`,
		`FROM message rm WHERE rm.message_id = m.reply_id`,
		`COALESCE(m.text, '') ILIKE ? ESCAPE '\'`,
	} {
		if !strings.Contains(query, fragment) {
			t.Fatalf("expected query to contain %q, got:\n%s", fragment, query)
		}
	}
	if len(args) != 10 {
		t.Fatalf("unexpected args length: got=%d args=%#v", len(args), args)
	}
	if args[8] != `%50\%%` {
		t.Fatalf("expected escaped LIKE pattern for keyword, got=%v", args[8])
	}
}

func TestBuildMemoryAnchorQueryPartialDimensions(t *testing.T) {
	query, args := buildMemoryAnchorQuery(MemoryQueryParams{
		GroupID:  "10001",
		Keywords: []string{"聚餐"},
	})
	if strings.Contains(query, `m."time" >= ?`) || strings.Contains(query, `m.sender_id IN ?`) {
		t.Fatalf("unexpected time/person clause when omitted:\n%s", query)
	}
	if len(args) != 3 {
		t.Fatalf("unexpected args length: got=%d args=%#v", len(args), args)
	}
}

func TestMergeRecallWindowsOverlappingAndDisjoint(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	m1 := StoredMessage{MessageID: "1", Time: t0}
	m2 := StoredMessage{MessageID: "2", Time: t0.Add(time.Minute)}
	m3 := StoredMessage{MessageID: "3", Time: t0.Add(2 * time.Minute)}
	m4 := StoredMessage{MessageID: "4", Time: t0.Add(10 * time.Minute)}
	m5 := StoredMessage{MessageID: "5", Time: t0.Add(11 * time.Minute)}

	merged := mergeRecallWindows([][]StoredMessage{
		{m2, m3},
		{m1, m2},
		{m4, m5},
	}, 60)

	if len(merged) != 2 {
		t.Fatalf("expected 2 merged windows, got=%d", len(merged))
	}
	if len(merged[0].Messages) != 3 || merged[0].Messages[0].MessageID != "1" || merged[0].Messages[2].MessageID != "3" {
		t.Fatalf("unexpected first window: %+v", merged[0].Messages)
	}
	if len(merged[1].Messages) != 2 || merged[1].Messages[0].MessageID != "4" || merged[1].Messages[1].MessageID != "5" {
		t.Fatalf("unexpected second window: %+v", merged[1].Messages)
	}
}
