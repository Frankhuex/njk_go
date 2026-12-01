package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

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

func TestParseNJKGateDecision(t *testing.T) {
	raw := "好的，这是结果：\n```json\n{\"weights\":{\"text\":50,\"more_context\":-10,\"meme\":30},\"meme_keywords\":[\"???\", \"地铁 老人\", \"???\", \"+1\"]}\n```"
	decision, err := parseNJKGateDecision(raw)
	if err != nil {
		t.Fatalf("expected valid decision, got err=%v", err)
	}
	if decision.Weights.Text != 50 || decision.Weights.MoreContext != 0 || decision.Weights.Meme != 30 {
		t.Fatalf("unexpected weights: %+v", decision.Weights)
	}
	wantKeywords := []string{"???", "地铁", "老人", "+1"}
	if !reflect.DeepEqual(decision.MemeKeywords, wantKeywords) {
		t.Fatalf("unexpected keywords: got=%v want=%v", decision.MemeKeywords, wantKeywords)
	}
}

func TestParseNJKGateDecisionRejectsZeroWeights(t *testing.T) {
	if _, err := parseNJKGateDecision(`{"weights":{"text":0,"more_context":0,"meme":0}}`); err == nil {
		t.Fatal("expected error for zero total weights")
	}
}

func TestPickNJKGateAction(t *testing.T) {
	weights := njkGateWeights{Text: 30, MoreContext: 20, Meme: 20, SendFace: 15, StickFace: 15}
	cases := []struct {
		roll int
		want njkGateAction
	}{
		{0, njkGateActionText},
		{29, njkGateActionText},
		{30, njkGateActionMoreContext},
		{49, njkGateActionMoreContext},
		{50, njkGateActionMeme},
		{69, njkGateActionMeme},
		{70, njkGateActionSendFace},
		{84, njkGateActionSendFace},
		{85, njkGateActionStickFace},
		{99, njkGateActionStickFace},
	}
	for _, tc := range cases {
		got := pickNJKGateAction(weights, func(total int) int {
			if total != 100 {
				t.Fatalf("unexpected total=%d", total)
			}
			return tc.roll
		})
		if got != tc.want {
			t.Fatalf("roll=%d got=%s want=%s", tc.roll, got, tc.want)
		}
	}

	if got := pickNJKGateAction(njkGateWeights{}, func(total int) int { return 0 }); got != njkGateActionText {
		t.Fatalf("expected zero weights fallback to text, got=%s", got)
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
				return `{"weights":{"text":10,"more_context":20,"meme":70},"meme_keywords":["震惊"]}`, nil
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
	if decision.Weights.Meme != 70 {
		t.Fatalf("unexpected weights: %+v", decision.Weights)
	}
}

func TestRunNJKGateWithRetryExhausted(t *testing.T) {
	client := &stubGateAIClient{
		responses: []func(ctx context.Context) (string, error){
			func(ctx context.Context) (string, error) { return "", errors.New("rate limited") },
			func(ctx context.Context) (string, error) { return "bad", nil },
			func(ctx context.Context) (string, error) { return `{"weights":{"text":0,"more_context":0,"meme":0}}`, nil },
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
