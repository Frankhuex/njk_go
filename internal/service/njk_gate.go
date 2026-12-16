package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
)

type njkGateAction string

const (
	njkGateActionText        njkGateAction = "text"
	njkGateActionMoreContext njkGateAction = "more_context"
	njkGateActionMeme        njkGateAction = "meme"
	njkGateActionSendFace    njkGateAction = "send_face"
	njkGateActionStickFace   njkGateAction = "stick_face"
	njkGateActionMemory      njkGateAction = "memory"

	njkInitialHistoryMin  = 10
	njkInitialHistoryMax  = 30
	njkAnchorHistoryMax   = 40
	njkAnchorTTL          = 10 * time.Minute
	njkExpandedHistoryMin = 30
	njkExpandedHistoryMax = 50
	njkGateAttemptTimeout = 8 * time.Second
	njkGateMaxRetries     = 2
	njkMemeTopK           = 5
)

type njkMemoryQuery struct {
	Question  string   `json:"question"`
	StartTime string   `json:"start_time"`
	EndTime   string   `json:"end_time"`
	QQIDs     []string `json:"qq_ids"`
	Aliases   []string `json:"aliases"`
	Keywords  []string `json:"keywords"`
}

type njkGateDecision struct {
	Action       njkGateAction   `json:"action"`
	Keywords     []string        `json:"keywords"`
	MemeKeywords []string        `json:"meme_keywords"`
	MessageID    string          `json:"message_id"`
	MemoryQuery  *njkMemoryQuery `json:"memory_query,omitempty"`
	RawJSON      string          `json:"-"`
	SystemPrompt string          `json:"-"`
}

func isValidNJKGateAction(action njkGateAction) bool {
	switch action {
	case njkGateActionText, njkGateActionMoreContext, njkGateActionMeme, njkGateActionSendFace, njkGateActionStickFace, njkGateActionMemory:
		return true
	default:
		return false
	}
}

func parseNJKGateDecision(raw string) (*njkGateDecision, error) {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty gate response")
	}

	var rawDecision struct {
		Action       njkGateAction   `json:"action"`
		Keywords     []string        `json:"keywords"`
		MemeKeywords []string        `json:"meme_keywords"`
		MessageID    json.RawMessage `json:"message_id"`
		MemoryQuery  *njkMemoryQuery `json:"memory_query,omitempty"`
	}
	if err := json.Unmarshal([]byte(cleaned), &rawDecision); err != nil {
		return nil, fmt.Errorf("unmarshal gate decision: %w", err)
	}

	decision := njkGateDecision{
		Action:       njkGateAction(strings.ToLower(strings.TrimSpace(string(rawDecision.Action)))),
		Keywords:     rawDecision.Keywords,
		MemeKeywords: rawDecision.MemeKeywords,
		MessageID:    parseGateMessageID(rawDecision.MessageID),
		MemoryQuery:  rawDecision.MemoryQuery,
	}
	if !isValidNJKGateAction(decision.Action) {
		return nil, fmt.Errorf("invalid gate action=%q", decision.Action)
	}

	rawKeywords := decision.Keywords
	if len(rawKeywords) == 0 {
		rawKeywords = decision.MemeKeywords
	}
	decision.Keywords = sanitizeMemeKeywords(rawKeywords)
	decision.MemeKeywords = decision.Keywords
	decision.RawJSON = cleaned
	return &decision, nil
}

func parseGateMessageID(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		return strings.TrimSpace(asString)
	}
	var asNumber json.Number
	if err := json.Unmarshal(raw, &asNumber); err == nil {
		return strings.TrimSpace(asNumber.String())
	}
	return ""
}

func sanitizeMemeKeywords(rawKeywords []string) []string {
	result := make([]string, 0, len(rawKeywords))
	seen := make(map[string]struct{}, len(rawKeywords))
	for _, item := range rawKeywords {
		for _, token := range strings.Fields(item) {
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

func buildNJKGateSystemPrompt(memory string, now time.Time) string {
	base := njkGateSystemPrompt + fmt.Sprintf("\n\n当前时间：%s", now.Format("2006-01-02 15:04"))
	return buildNJKSystemPromptWithMemory(base, memory)
}

func (s *Service) decideNJKGate(ctx context.Context, groupID string, textHistory string, memory string) (*njkGateDecision, bool) {
	if s == nil || s.aiClient == nil {
		log.Printf("【NJK门控跳过】group=%s reason=aiClient未配置", groupID)
		return nil, false
	}
	systemPrompt := buildNJKGateSystemPrompt(memory, time.Now())
	decision, ok := runNJKGateWithPromptAndRetry(ctx, s.aiClient, groupID, systemPrompt, textHistory, njkGateAttemptTimeout, njkGateMaxRetries)
	if ok && decision != nil {
		decision.SystemPrompt = systemPrompt
	}
	return decision, ok
}

func runNJKGateWithRetry(
	ctx context.Context,
	client AICompleter,
	groupID string,
	textHistory string,
	timeout time.Duration,
	maxRetries int,
) (*njkGateDecision, bool) {
	return runNJKGateWithPromptAndRetry(ctx, client, groupID, njkGateSystemPrompt, textHistory, timeout, maxRetries)
}

func runNJKGateWithPromptAndRetry(
	ctx context.Context,
	client AICompleter,
	groupID string,
	systemPrompt string,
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
		raw, err := client.Complete(attemptCtx, systemPrompt, textHistory, nil)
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
