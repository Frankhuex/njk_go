package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"njk_go/internal/client/ai"
	"njk_go/internal/config"
)

type stubGateAIClient struct {
	calls     int
	responses []func(ctx context.Context) (string, error)
}

func (c *stubGateAIClient) Complete(ctx context.Context, systemPrompt string, userPrompt string, temperature *float64) (string, error) {
	idx := c.calls
	c.calls++
	if idx < len(c.responses) {
		return c.responses[idx](ctx)
	}
	return "", errors.New("unexpected call")
}

func (c *stubGateAIClient) CompleteMultimodal(ctx context.Context, systemPrompt string, text string, imageURLs []string, temperature *float64) (string, error) {
	return "", errors.New("multimodal should not be called in gate")
}

func (c *stubGateAIClient) CompleteMessages(ctx context.Context, messages []ai.ChatMessage, temperature *float64) (string, error) {
	idx := c.calls
	c.calls++
	if idx < len(c.responses) {
		return c.responses[idx](ctx)
	}
	return "", errors.New("unexpected call")
}

func TestParseNJKGateDecision(t *testing.T) {
	raw := "好的，这是结果：\n```json\n{\"action\":\" MEME \",\"keywords\":[\"???\", \"地铁 老人\", \"???\", \"+1\"]}\n```"
	decision, err := parseNJKGateDecision(raw)
	if err != nil {
		t.Fatalf("expected valid decision, got err=%v", err)
	}
	if decision.Action != njkGateActionMeme {
		t.Fatalf("unexpected action: %q", decision.Action)
	}
	wantKeywords := []string{"???", "地铁", "老人", "+1"}
	if !reflect.DeepEqual(decision.Keywords, wantKeywords) {
		t.Fatalf("unexpected keywords: got=%v want=%v", decision.Keywords, wantKeywords)
	}
}

func TestParseNJKGateDecisionRejectsInvalidAction(t *testing.T) {
	if _, err := parseNJKGateDecision(`{"action":"unknown"}`); err == nil {
		t.Fatal("expected error for invalid action")
	}
	if _, err := parseNJKGateDecision(`{"keywords":["无语"]}`); err == nil {
		t.Fatal("expected error for missing action")
	}
}

func TestRunNJKGateWithRetrySucceedsAfterFailures(t *testing.T) {
	client := &stubGateAIClient{
		responses: []func(ctx context.Context) (string, error){
			func(ctx context.Context) (string, error) {
				<-ctx.Done()
				return "", ctx.Err()
			},
			func(ctx context.Context) (string, error) {
				return "not json at all", nil
			},
			func(ctx context.Context) (string, error) {
				return `{"action":"stick_face","keywords":["震惊"]}`, nil
			},
		},
	}

	decision, ok := runNJKGateWithRetry(context.Background(), client, "10001", "Alice: 你好", 20*time.Millisecond, 2)
	if !ok || decision == nil {
		t.Fatal("expected gate decision to succeed on third attempt")
	}
	if client.calls != 3 {
		t.Fatalf("expected 3 attempts, got=%d", client.calls)
	}
	if decision.Action != njkGateActionStickFace {
		t.Fatalf("unexpected action: %q", decision.Action)
	}
}

func TestRunNJKGateWithRetryExhausted(t *testing.T) {
	client := &stubGateAIClient{
		responses: []func(ctx context.Context) (string, error){
			func(ctx context.Context) (string, error) { return "", errors.New("rate limited") },
			func(ctx context.Context) (string, error) { return "bad", nil },
			func(ctx context.Context) (string, error) { return `{"action":"invalid"}`, nil },
		},
	}

	decision, ok := runNJKGateWithRetry(context.Background(), client, "10001", "Alice: 你好", time.Second, 2)
	if ok || decision != nil {
		t.Fatalf("expected fallback after retries exhausted, got decision=%+v ok=%v", decision, ok)
	}
	if client.calls != 3 {
		t.Fatalf("expected 3 attempts, got=%d", client.calls)
	}
}

func TestMatchCommandSupportsDotMeme(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
	}, nil, nil, nil, nil, nil)

	cases := []struct {
		input string
		want  []string
	}{
		{".meme 好厉害", []string{"好厉害"}},
		{".meme好厉害", []string{"好厉害"}},
		{".meme   好 厉害  ", []string{"好", "厉害"}},
		{".MEME 点赞 赞同", []string{"点赞", "赞同"}},
		{".meme", []string{}},
	}
	for _, tc := range cases {
		match := svc.MatchCommand(tc.input)
		if match == nil || match.Command.Key != commandMeme {
			t.Fatalf("input=%q expected commandMeme, got=%v", tc.input, match)
		}
		got := sanitizeMemeKeywords([]string{match.Groups[1]})
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("input=%q got keywords=%v want=%v", tc.input, got, tc.want)
		}
	}
}
