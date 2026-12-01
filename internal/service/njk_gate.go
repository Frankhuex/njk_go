package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"
)

type njkGateAction string

const (
	njkGateActionText        njkGateAction = "text"
	njkGateActionMoreContext njkGateAction = "more_context"
	njkGateActionMeme        njkGateAction = "meme"

	njkInitialHistoryMin  = 10
	njkInitialHistoryMax  = 30
	njkExpandedHistoryMin = 30
	njkExpandedHistoryMax = 50
	njkGateAttemptTimeout = 8 * time.Second
	njkGateMaxRetries     = 2
	njkMemeTopK           = 5
)

type njkGateWeights struct {
	Text        int `json:"text"`
	MoreContext int `json:"more_context"`
	Meme        int `json:"meme"`
}

type njkGateDecision struct {
	Weights      njkGateWeights `json:"weights"`
	MemeKeywords []string       `json:"meme_keywords"`
}

func parseNJKGateDecision(raw string) (*njkGateDecision, error) {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty gate response")
	}

	var decision njkGateDecision
	if err := json.Unmarshal([]byte(cleaned), &decision); err != nil {
		return nil, fmt.Errorf("unmarshal gate decision: %w", err)
	}

	if decision.Weights.Text < 0 {
		decision.Weights.Text = 0
	}
	if decision.Weights.MoreContext < 0 {
		decision.Weights.MoreContext = 0
	}
	if decision.Weights.Meme < 0 {
		decision.Weights.Meme = 0
	}
	total := decision.Weights.Text + decision.Weights.MoreContext + decision.Weights.Meme
	if total <= 0 {
		return nil, fmt.Errorf("invalid gate weights total=%d", total)
	}

	decision.MemeKeywords = sanitizeMemeKeywords(decision.MemeKeywords)
	return &decision, nil
}

func sanitizeMemeKeywords(rawKeywords []string) []string {
	result := make([]string, 0, len(rawKeywords))
	seen := make(map[string]struct{}, len(rawKeywords))
	for _, item := range rawKeywords {
		for _, field := range strings.Fields(item) {
			token := strings.TrimFunc(field, func(r rune) bool {
				return unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r)
			})
			if token == "" {
				continue
			}
			if _, exists := seen[token]; exists {
				continue
			}
			seen[token] = struct{}{}
			result = append(result, token)
		}
	}
	return result
}

func pickNJKGateAction(weights njkGateWeights, draw func(total int) int) njkGateAction {
	textWeight := max(weights.Text, 0)
	moreContextWeight := max(weights.MoreContext, 0)
	memeWeight := max(weights.Meme, 0)
	total := textWeight + moreContextWeight + memeWeight
	if total <= 0 {
		return njkGateActionText
	}

	roll := draw(total)
	if roll < 0 {
		roll = 0
	}
	if roll >= total {
		roll = total - 1
	}

	if roll < textWeight {
		return njkGateActionText
	}
	if roll < textWeight+moreContextWeight {
		return njkGateActionMoreContext
	}
	return njkGateActionMeme
}

func (s *Service) decideNJKGate(ctx context.Context, groupID string, textHistory string) (*njkGateDecision, bool) {
	if s == nil || s.aiClient == nil {
		log.Printf("【NJK门控跳过】group=%s reason=aiClient未配置", groupID)
		return nil, false
	}
	return runNJKGateWithRetry(ctx, s.aiClient, groupID, textHistory, njkGateAttemptTimeout, njkGateMaxRetries)
}

func runNJKGateWithRetry(
	ctx context.Context,
	client AICompleter,
	groupID string,
	textHistory string,
	timeout time.Duration,
	maxRetries int,
) (*njkGateDecision, bool) {
	if client == nil {
		return nil, false
	}
	if maxRetries < 0 {
		maxRetries = 0
	}

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if ctx.Err() != nil {
			log.Printf("【NJK门控中止】group=%s attempt=%d/%d err=%v", groupID, attempt+1, maxRetries+1, ctx.Err())
			return nil, false
		}

		attemptCtx := ctx
		var cancel context.CancelFunc
		if timeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, timeout)
		}
		raw, err := client.Complete(attemptCtx, njkGateSystemPrompt, textHistory, nil)
		if cancel != nil {
			cancel()
		}
		if err != nil {
			log.Printf("【NJK门控调用失败】group=%s attempt=%d/%d err=%v", groupID, attempt+1, maxRetries+1, err)
			continue
		}

		decision, err := parseNJKGateDecision(raw)
		if err != nil {
			log.Printf("【NJK门控解析失败】group=%s attempt=%d/%d err=%v raw=%q", groupID, attempt+1, maxRetries+1, err, raw)
			continue
		}
		return decision, true
	}

	log.Printf("【NJK门控降级发文字】group=%s retries=%d", groupID, maxRetries)
	return nil, false
}
