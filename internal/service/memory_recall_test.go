package service

import (
	"strings"
	"testing"
	"time"
)

func TestParseNJKGateDecisionMemoryAction(t *testing.T) {
	raw := `{"action":"memory","keywords":[],"memory_query":{"question":"昨天老王说去哪吃火锅？","start_time":"2026-12-01 18:00","end_time":"2026-12-01 23:00","qq_ids":["12345"],"aliases":["老王"],"keywords":["火锅"]}}`
	decision, err := parseNJKGateDecision(raw)
	if err != nil {
		t.Fatalf("expected valid memory decision, got err=%v", err)
	}
	if decision.Action != njkGateActionMemory {
		t.Fatalf("expected action=memory, got=%q", decision.Action)
	}
	if decision.MemoryQuery == nil || decision.MemoryQuery.Question != "昨天老王说去哪吃火锅？" {
		t.Fatalf("unexpected memory_query: %+v", decision.MemoryQuery)
	}
	if decision.RawJSON != raw {
		t.Fatalf("expected RawJSON to preserve cleaned JSON")
	}
}

func TestParseMemoryQueryTimeFormats(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)

	tHour, err := parseMemoryQueryTime("2026-12-01 18:00", false, loc)
	if err != nil || tHour == nil || tHour.Hour() != 18 || tHour.Minute() != 0 {
		t.Fatalf("unexpected hour parse: t=%v err=%v", tHour, err)
	}

	tDateStart, err := parseMemoryQueryTime("2026-12-01", false, loc)
	if err != nil || tDateStart == nil || tDateStart.Hour() != 0 || tDateStart.Minute() != 0 {
		t.Fatalf("unexpected date start parse: t=%v err=%v", tDateStart, err)
	}

	tDateEnd, err := parseMemoryQueryTime("2026-12-01", true, loc)
	if err != nil || tDateEnd == nil || tDateEnd.Hour() != 23 || tDateEnd.Minute() != 59 || tDateEnd.Second() != 59 {
		t.Fatalf("unexpected date end parse: t=%v err=%v", tDateEnd, err)
	}

	tEmpty, err := parseMemoryQueryTime("  ", false, loc)
	if err != nil || tEmpty != nil {
		t.Fatalf("expected nil for empty time, got t=%v err=%v", tEmpty, err)
	}
}

func TestBuildMemoryQueryParamsAllowsPartialAndRejectsAllEmpty(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)

	if _, _, ok := buildMemoryQueryParams("10001", &njkMemoryQuery{Question: "问啥"}, loc); ok {
		t.Fatal("expected all-empty filter dimensions to be rejected")
	}

	params, question, ok := buildMemoryQueryParams("10001", &njkMemoryQuery{
		Question: "昨天聊了啥",
		Keywords: []string{"火锅"},
	}, loc)
	if !ok || question != "昨天聊了啥" || len(params.Keywords) != 1 {
		t.Fatalf("expected single keyword dimension to be accepted, got ok=%v question=%q params=%+v", ok, question, params)
	}
}

func TestBuildMemoryFollowUpMessagesPreservesCachePrefix(t *testing.T) {
	decision := &njkGateDecision{
		Action:       njkGateActionMemory,
		SystemPrompt: "GATE_SYS_PROMPT",
		RawJSON:      `{"action":"memory"}`,
	}
	msgs := buildMemoryFollowUpMessages(decision, "Alice: 昨天说去哪吃来着", "昨天说去哪吃", "[2026-12-01 19:00] Bob: 去海底捞")
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got=%d", len(msgs))
	}
	if msgs[0].Role != "system" || msgs[0].Content != "GATE_SYS_PROMPT" {
		t.Fatalf("system prefix mismatch: %+v", msgs[0])
	}
	if msgs[1].Role != "user" || msgs[1].Content != "Alice: 昨天说去哪吃来着" {
		t.Fatalf("first user prefix mismatch: %+v", msgs[1])
	}
	if msgs[2].Role != "assistant" || msgs[2].Content != `{"action":"memory"}` {
		t.Fatalf("assistant prefix mismatch: %+v", msgs[2])
	}
	if msgs[3].Role != "user" || !strings.Contains(msgs[3].Content, "去海底捞") || !strings.Contains(msgs[3].Content, "昨天说去哪吃") {
		t.Fatalf("unexpected follow-up user message: %+v", msgs[3])
	}
}
