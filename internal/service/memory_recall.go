package service

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"njk_go/internal/client/ai"
	"njk_go/internal/client/pgstore"
)

const (
	memoryRecallAnchorLimit      = 5
	memoryRecallWindowBefore     = 5
	memoryRecallWindowAfter      = 5
	memoryRecallMaxTotalMessages = 60
	memoryRecallSummaryTimeout   = 20 * time.Second
)

func parseMemoryQueryTime(raw string, isEnd bool, loc *time.Location) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if loc == nil {
		loc = time.Local
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02 15",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
	} {
		if parsed, err := time.ParseInLocation(layout, trimmed, loc); err == nil {
			return &parsed, nil
		}
	}
	if parsed, err := time.ParseInLocation("2006-01-02", trimmed, loc); err == nil {
		if isEnd {
			endOfDay := time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 23, 59, 59, 0, loc)
			return &endOfDay, nil
		}
		return &parsed, nil
	}
	return nil, fmt.Errorf("invalid memory query time=%q", raw)
}

func buildMemoryQueryParams(groupID string, query *njkMemoryQuery, loc *time.Location) (pgstore.MemoryQueryParams, string, bool) {
	if query == nil {
		return pgstore.MemoryQueryParams{}, "", false
	}
	question := strings.TrimSpace(query.Question)
	if question == "" {
		return pgstore.MemoryQueryParams{}, "", false
	}

	startTime, err := parseMemoryQueryTime(query.StartTime, false, loc)
	if err != nil {
		log.Printf("【NJK记忆查询时间解析失败】group=%s field=start_time raw=%q err=%v", groupID, query.StartTime, err)
	}
	endTime, err := parseMemoryQueryTime(query.EndTime, true, loc)
	if err != nil {
		log.Printf("【NJK记忆查询时间解析失败】group=%s field=end_time raw=%q err=%v", groupID, query.EndTime, err)
	}
	if startTime != nil && endTime != nil && startTime.After(*endTime) {
		startTime, endTime = endTime, startTime
	}

	params := pgstore.MemoryQueryParams{
		GroupID:   groupID,
		StartTime: startTime,
		EndTime:   endTime,
		QQIDs:     query.QQIDs,
		Aliases:   query.Aliases,
		Keywords:  query.Keywords,
		Limit:     memoryRecallAnchorLimit,
	}
	if !params.HasAnyFilter() {
		return pgstore.MemoryQueryParams{}, question, false
	}
	return params, question, true
}

func formatMemoryRecallWindows(windows []pgstore.MemoryRecallWindow) string {
	sections := make([]string, 0, len(windows))
	for _, win := range windows {
		if len(win.Messages) == 0 {
			continue
		}
		lines := make([]string, 0, len(win.Messages))
		for _, msg := range win.Messages {
			lines = append(lines, msg.Format())
		}
		sections = append(sections, strings.Join(lines, "\n"))
	}
	return strings.Join(sections, "\n---\n")
}

func buildMemoryFollowUpMessages(decision *njkGateDecision, textHistory string, question string, recalledText string) []ai.ChatMessage {
	followUpUser := fmt.Sprintf(
		"以下是系统根据你的查询条件检索到的历史聊天片段：\n%s\n\n请根据以上历史记录，直接用纯文本简明回答你刚才提出的问题：%s\n不要输出JSON，不要编造原文中不存在的细节。",
		recalledText,
		question,
	)
	return []ai.ChatMessage{
		{Role: "system", Content: decision.SystemPrompt},
		{Role: "user", Content: textHistory},
		{Role: "assistant", Content: decision.RawJSON},
		{Role: "user", Content: followUpUser},
	}
}

func formatMemoryRecallNote(question string, answer string) string {
	return fmt.Sprintf("【历史记忆查证结果】\n问题：%s\n结论：%s", strings.TrimSpace(question), strings.TrimSpace(answer))
}

func (s *Service) resolveMemoryRecall(ctx context.Context, groupID string, textHistory string, decision *njkGateDecision) (string, bool) {
	if s == nil || s.store == nil || s.aiClient == nil || decision == nil {
		return "", false
	}
	params, question, ok := buildMemoryQueryParams(groupID, decision.MemoryQuery, time.Local)
	if !ok {
		log.Printf("【NJK记忆召回降级】group=%s reason=查询体无效或全空 raw=%s", groupID, decision.RawJSON)
		return "", false
	}
	log.Printf("【NJK记忆查询体】group=%s question=%q start=%q end=%q qq_ids=%v aliases=%v keywords=%v",
		groupID, question, decision.MemoryQuery.StartTime, decision.MemoryQuery.EndTime,
		decision.MemoryQuery.QQIDs, decision.MemoryQuery.Aliases, decision.MemoryQuery.Keywords)

	windows, err := s.store.RecallMemoryWindows(ctx, params, memoryRecallWindowBefore, memoryRecallWindowAfter, memoryRecallMaxTotalMessages)
	if err != nil {
		log.Printf("【NJK记忆召回查询失败】group=%s question=%q err=%v", groupID, question, err)
		return "", false
	}

	recalledText := formatMemoryRecallWindows(windows)
	if strings.TrimSpace(recalledText) == "" {
		log.Printf("【NJK记忆召回未命中】group=%s question=%q", groupID, question)
		return formatMemoryRecallNote(question, "翻看历史聊天记录后，未找到相关原文。"), true
	}
	log.Printf("【NJK记忆召回原文】group=%s question=%q windows=%d\n%s", groupID, question, len(windows), recalledText)

	messages := buildMemoryFollowUpMessages(decision, textHistory, question, recalledText)
	summaryCtx, cancel := context.WithTimeout(ctx, memoryRecallSummaryTimeout)
	defer cancel()

	answer, err := s.aiClient.CompleteMessages(summaryCtx, messages, nil)
	if err != nil {
		log.Printf("【NJK记忆总结失败】group=%s question=%q err=%v", groupID, question, err)
		return "", false
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return "", false
	}
	log.Printf("【NJK记忆召回成功】group=%s windows=%d question=%q answer=%q", groupID, len(windows), question, answer)
	return formatMemoryRecallNote(question, answer), true
}
