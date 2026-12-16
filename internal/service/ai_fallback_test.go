package service

import (
	"context"
	"errors"
	"testing"

	"njk_go/internal/client/ai"
	"njk_go/internal/config"
)

type stubFallbackAIClient struct {
	multimodalCalls [][]string
	textCalls       int
	multimodalErr   error
	textResult      string
}

func (s *stubFallbackAIClient) Complete(_ context.Context, _ string, _ string, _ *float64) (string, error) {
	s.textCalls++
	return s.textResult, nil
}

func (s *stubFallbackAIClient) CompleteMessages(_ context.Context, _ []ai.ChatMessage, _ *float64) (string, error) {
	return "", nil
}

func (s *stubFallbackAIClient) CompleteMultimodal(_ context.Context, _ string, _ string, imageURLs []string, _ *float64) (string, error) {
	copied := append([]string(nil), imageURLs...)
	s.multimodalCalls = append(s.multimodalCalls, copied)
	if s.multimodalErr != nil {
		return "", s.multimodalErr
	}
	return "ok", nil
}

func TestMatchCommandSupportsReplyPrefixForMultimodalCommands(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
	}, nil, nil, nil, nil, nil)

	cases := []struct {
		input   string
		wantKey commandKey
	}{
		{"[CQ:reply,id=101].生图 3", commandGenerateImage},
		{"[CQ:reply,id=101][CQ:at,qq=222] .生图 1", commandGenerateImage},
		{"[CQ:reply,id=101] .ai 5", commandAI},
		{"[CQ:reply,id=101][CQ:at,qq=222] .aic", commandAIC},
		{"[CQ:reply,id=101] .概括 10", commandSummarize},
		{"[CQ:reply,id=101] .总结 10", commandAnalyze},
		{"[CQ:reply,id=101] .俳句 10", commandHaiku},
		{"[CQ:reply,id=101] .无只因 10", commandWuzhiyin},
		{"[CQ:reply,id=101] .最 10", commandMost},
		{"[CQ:reply,id=101] .vs 10", commandVS},
		{"[CQ:reply,id=101] .ccb 10", commandCCB},
		{"[CQ:reply,id=101] .xmas 10", commandXmas},
	}

	for _, tc := range cases {
		match := svc.MatchCommand(tc.input)
		if match == nil {
			t.Fatalf("input=%q expected match key=%s, got nil", tc.input, tc.wantKey)
		}
		if match.Command.Key != tc.wantKey {
			t.Fatalf("input=%q got key=%s want=%s", tc.input, match.Command.Key, tc.wantKey)
		}
	}
}

func TestCompleteWithMultimodalFallbackSkipsDuplicateSingleImageRetry(t *testing.T) {
	stub := &stubFallbackAIClient{
		multimodalErr: errors.New("boom"),
		textResult:    "text fallback",
	}
	svc := &Service{aiClient: stub}

	got, err := svc.completeWithMultimodalFallback(context.Background(), "g1", "sys", "hello", []string{"https://example.com/a.png"}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "text fallback" {
		t.Fatalf("got %q, want %q", got, "text fallback")
	}
	if len(stub.multimodalCalls) != 1 {
		t.Fatalf("expected 1 multimodal call for single image, got %d", len(stub.multimodalCalls))
	}
	if stub.textCalls != 1 {
		t.Fatalf("expected 1 text fallback call, got %d", stub.textCalls)
	}
}

func TestCompleteWithMultimodalFallbackMultiImageDegradesToLatestThenText(t *testing.T) {
	stub := &stubFallbackAIClient{
		multimodalErr: errors.New("boom"),
		textResult:    "text fallback",
	}
	svc := &Service{aiClient: stub}

	got, err := svc.completeWithMultimodalFallback(context.Background(), "g1", "sys", "hello", []string{"https://example.com/a.png", "https://example.com/b.png"}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "text fallback" {
		t.Fatalf("got %q, want %q", got, "text fallback")
	}
	if len(stub.multimodalCalls) != 2 {
		t.Fatalf("expected 2 multimodal calls (multi -> latest), got %d", len(stub.multimodalCalls))
	}
	if len(stub.multimodalCalls[0]) != 2 || len(stub.multimodalCalls[1]) != 1 || stub.multimodalCalls[1][0] != "https://example.com/b.png" {
		t.Fatalf("unexpected multimodal call sequence: %#v", stub.multimodalCalls)
	}
	if stub.textCalls != 1 {
		t.Fatalf("expected 1 text fallback call, got %d", stub.textCalls)
	}
}
