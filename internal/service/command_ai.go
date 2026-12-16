package service

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"njk_go/internal/client/pgstore"
	"njk_go/internal/util/urand"
	"njk_go/internal/util/utext"
	"njk_go/internal/util/utime"
)

const maxAIHistoryMessages = 500

func parseAIHistoryCount(value string) (int, bool) {
	count, err := strconv.Atoi(value)
	if err != nil || count > maxAIHistoryMessages {
		return 0, false
	}
	return count, true
}

func (s *Service) handleAIPromptCommand(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
	count, ok := parseAIHistoryCount(match.Groups[1])
	if !ok {
		return simpleOutbound(cmdCtx.GroupID, fmt.Sprintf("最多%d条", maxAIHistoryMessages)), nil
	}
	history, err := s.store.RecentMessageAndImages(ctx, cmdCtx.GroupID, count)
	if err != nil {
		return nil, err
	}
	if len(history) == 0 {
		return insufficientHistory(cmdCtx.GroupID), nil
	}
	textPrompt, imageURLs := buildMultimodalPrompt(history)
	latestReplyID := history[len(history)-1].Message.ReplyID
	if targeted, ok := s.resolveReplyTargetImages(ctx, cmdCtx.GroupID, cmdCtx.ReplyID, latestReplyID, true); ok {
		imageURLs = targeted
	}
	result, err := s.completeCommand(ctx, cmdCtx.GroupID, match.Command, textPrompt, imageURLs, nil)
	if err != nil {
		return nil, err
	}
	return simpleOutbound(cmdCtx.GroupID, result), nil
}

func (s *Service) handleAICommand(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
	count, ok := parseAIHistoryCount(match.Groups[1])
	if !ok {
		return simpleOutbound(cmdCtx.GroupID, fmt.Sprintf("最多%d条", maxAIHistoryMessages)), nil
	}
	history, err := s.store.RecentMessageAndImages(ctx, cmdCtx.GroupID, count)
	if err != nil {
		return nil, err
	}
	if len(history) == 0 {
		return insufficientHistory(cmdCtx.GroupID), nil
	}
	formattedHistory := formatStoredMessagesWithImages(history)
	historyPrompt := strings.Join(formattedHistory, "\n")
	_, imageURLs := buildMultimodalPrompt(history)
	latestReplyID := history[len(history)-1].Message.ReplyID
	if targeted, ok := s.resolveReplyTargetImages(ctx, cmdCtx.GroupID, cmdCtx.ReplyID, latestReplyID, true); ok {
		imageURLs = targeted
	}
	result, err := s.completeCommand(ctx, cmdCtx.GroupID, match.Command, historyPrompt, imageURLs, nil)
	if err != nil {
		return nil, err
	}
	s.setLastAI(cmdCtx.GroupID, history[0].Message.Time)
	return savedReplyOutbound(cmdCtx.GroupID, history[0].Message.MessageID, result), nil
}

func (s *Service) handleAICCommand(ctx context.Context, cmdCtx CommandContext) (*OutboundAction, error) {
	start, ok := s.getLastAI(cmdCtx.GroupID)
	if !ok {
		return simpleOutbound(cmdCtx.GroupID, "请先发起一次「.ai后接数字」"), nil
	}
	history, err := s.store.MessagesSince(ctx, cmdCtx.GroupID, start)
	if err != nil {
		return nil, err
	}
	if len(history) == 0 {
		return insufficientHistory(cmdCtx.GroupID), nil
	}
	command, err := s.aiCommand(commandAI)
	if err != nil {
		return nil, err
	}
	historyPrompt := strings.Join(formatStoredMessages(history), "\n")
	latestReplyID := history[len(history)-1].ReplyID
	imageURLs, targeted := s.resolveReplyTargetImages(ctx, cmdCtx.GroupID, cmdCtx.ReplyID, latestReplyID, true)
	if !targeted {
		imageURLs, err = s.messageImagesSince(ctx, cmdCtx.GroupID, start)
		if err != nil {
			return nil, err
		}
	}
	result, err := s.completeCommand(ctx, cmdCtx.GroupID, command, historyPrompt, imageURLs, nil)
	if err != nil {
		return nil, err
	}
	return savedReplyOutbound(cmdCtx.GroupID, history[0].MessageID, result), nil
}

func (s *Service) handleReportCommand(ctx context.Context, groupID string, match CommandMatch) (*OutboundAction, error) {
	dayNum, _ := strconv.Atoi(match.Groups[1])
	stats, err := s.store.ReportStats(ctx, groupID, utime.StartOfReport(dayNum, time.Now()), 10)
	if err != nil {
		return nil, err
	}
	return simpleOutbound(groupID, formatReport(stats, dayNum, 10)), nil
}

func (s *Service) loadNJKHistory(ctx context.Context, groupID string) ([]pgstore.MessageWithImages, error) {
	now := time.Now()
	if anchor, ok := s.getNJKAnchor(groupID); ok && !anchor.AnchorTime.IsZero() && now.Sub(anchor.LastUsedAt) <= njkAnchorTTL {
		history, err := s.store.MessageAndImagesSince(ctx, groupID, anchor.AnchorTime)
		if err != nil {
			return nil, err
		}
		if len(history) > 0 && len(history) <= njkAnchorHistoryMax {
			s.setNJKAnchor(groupID, anchor.AnchorTime, now)
			log.Printf("【NJK锚点窗口命中】group=%s count=%d anchor=%s", groupID, len(history), anchor.AnchorTime.Format(time.RFC3339))
			return history, nil
		}
		log.Printf("【NJK锚点窗口超限重置】group=%s count=%d max=%d", groupID, len(history), njkAnchorHistoryMax)
	}

	count := urand.Range(njkInitialHistoryMin, njkInitialHistoryMax)
	history, err := s.store.RecentMessageAndImages(ctx, groupID, count)
	if err != nil {
		return nil, err
	}
	if len(history) > 0 {
		s.setNJKAnchor(groupID, history[0].Message.Time, now)
		log.Printf("【NJK锚点窗口初始化】group=%s target=%d actual=%d anchor=%s", groupID, count, len(history), history[0].Message.Time.Format(time.RFC3339))
	}
	return history, nil
}

func (s *Service) GenerateNJKReply(ctx context.Context, cmdCtx CommandContext) (*OutboundAction, error) {
	history, err := s.loadNJKHistory(ctx, cmdCtx.GroupID)
	if err != nil {
		return nil, err
	}
	if len(history) == 0 {
		return nil, nil
	}
	count := len(history)

	formattedHistory := formatStoredMessagesWithImages(history)
	textHistory := strings.Join(formattedHistory, "\n")

	var groupMemory string
	if latestContext, ctxErr := s.store.LatestGroupContext(ctx, cmdCtx.GroupID); ctxErr != nil {
		log.Printf("【NJK读取group_context失败】group=%s err=%v", cmdCtx.GroupID, ctxErr)
	} else if latestContext != nil {
		groupMemory = latestContext.Content
	}

	action := njkGateActionText
	var memeKeywords []string
	var gateDecision *njkGateDecision
	if decision, ok := s.decideNJKGate(ctx, cmdCtx.GroupID, textHistory, groupMemory); ok {
		gateDecision = decision
		action = decision.Action
		memeKeywords = decision.Keywords
		log.Printf("【NJK门控决策】group=%s action=%s keywords=%v message_id=%s", cmdCtx.GroupID, action, memeKeywords, decision.MessageID)
	}

	switch action {
	case njkGateActionMemory:
		memoryNote, _ := s.resolveMemoryRecall(ctx, cmdCtx.GroupID, textHistory, gateDecision)
		return s.generateNJKTextReply(ctx, cmdCtx.GroupID, cmdCtx.ReplyID, history, memoryNote, groupMemory)

	case njkGateActionMoreContext:
		expandedMin := njkExpandedHistoryMin
		if expandedMin <= count {
			expandedMin = count + 1
		}
		expandedCount := urand.Range(expandedMin, max(expandedMin, njkExpandedHistoryMax))
		expandedHistory, err := s.store.RecentMessageAndImages(ctx, cmdCtx.GroupID, expandedCount)
		if err != nil {
			log.Printf("【NJK更多上文查询失败】group=%s initial=%d target=%d err=%v", cmdCtx.GroupID, count, expandedCount, err)
		} else if len(expandedHistory) > 0 {
			log.Printf("【NJK更多上文生效】group=%s initial=%d target=%d actual=%d", cmdCtx.GroupID, count, expandedCount, len(expandedHistory))
			history = expandedHistory
		}
		return s.generateNJKTextReply(ctx, cmdCtx.GroupID, cmdCtx.ReplyID, history, "", groupMemory)

	case njkGateActionMeme:
		if imageURL, phash, ok := s.pickMemeWithRandomFallback(ctx, cmdCtx.GroupID, memeKeywords); ok {
			return &OutboundAction{
				GroupID:      cmdCtx.GroupID,
				ImageURLs:    []string{imageURL},
				ImagePHashes: []string{phash},
				ShouldSave:   true,
			}, nil
		}
		log.Printf("【NJK表情包无可用图片】group=%s keywords=%v", cmdCtx.GroupID, memeKeywords)
		return nil, nil

	case njkGateActionSendFace:
		if faceID, ok := s.pickFaceIDWithRandomFallback(ctx, cmdCtx.GroupID, memeKeywords); ok {
			return &OutboundAction{
				GroupID:    cmdCtx.GroupID,
				Message:    fmt.Sprintf("[CQ:face,id=%s]", faceID),
				ShouldSave: true,
			}, nil
		}
		log.Printf("【NJK系统表情无可用face】group=%s keywords=%v", cmdCtx.GroupID, memeKeywords)
		return nil, nil

	case njkGateActionStickFace:
		if faceID, ok := s.pickFaceIDWithRandomFallback(ctx, cmdCtx.GroupID, memeKeywords); ok {
			targetMessageID := strings.TrimSpace(cmdCtx.MessageID)
			if gateDecision != nil && strings.TrimSpace(gateDecision.MessageID) != "" {
				targetMessageID = strings.TrimSpace(gateDecision.MessageID)
			}
			if targetMessageID == "" {
				log.Printf("【NJK贴表情缺少message_id，改发face】group=%s face_id=%s", cmdCtx.GroupID, faceID)
				return &OutboundAction{
					GroupID:    cmdCtx.GroupID,
					Message:    fmt.Sprintf("[CQ:face,id=%s]", faceID),
					ShouldSave: true,
				}, nil
			}
			return &OutboundAction{
				GroupID:            cmdCtx.GroupID,
				EmojiLikeMessageID: targetMessageID,
				EmojiLikeIDs:       []string{faceID},
			}, nil
		}
		log.Printf("【NJK贴表情无可用face】group=%s keywords=%v", cmdCtx.GroupID, memeKeywords)
		return nil, nil

	default:
		return s.generateNJKTextReply(ctx, cmdCtx.GroupID, cmdCtx.ReplyID, history, "", groupMemory)
	}
}

func (s *Service) generateNJKTextReply(ctx context.Context, groupID string, cmdReplyID string, history []pgstore.MessageWithImages, extraContextNote string, groupMemory string) (*OutboundAction, error) {
	command, err := s.aiCommand(commandNJK)
	if err != nil {
		return nil, err
	}
	command.SystemPrompt = buildNJKSystemPromptWithMemory(command.SystemPrompt, groupMemory)
	formattedHistory := formatStoredMessagesWithImages(history)
	historyPrompt := strings.Join(formattedHistory, "\n")
	if strings.TrimSpace(extraContextNote) != "" {
		historyPrompt = historyPrompt + "\n" + strings.TrimSpace(extraContextNote)
	}
	_, imageURLs := buildMultimodalPrompt(history)
	latestReplyID := ""
	if len(history) > 0 {
		latestReplyID = history[len(history)-1].Message.ReplyID
	}
	if targeted, ok := s.resolveReplyTargetImages(ctx, groupID, cmdReplyID, latestReplyID, true); ok {
		imageURLs = targeted
	}

	var result string
	for i := 0; i < 5; i++ {
		temperature := 0.8 + urand.Float64()*0.1
		candidate, err := s.completeCommand(ctx, groupID, command, historyPrompt, imageURLs, &temperature)
		if err != nil {
			return nil, err
		}
		if !utext.ContainsExact(formattedHistory, candidate) {
			result = candidate
			break
		}
		result = candidate
	}
	if result == "" {
		return nil, nil
	}
	return &OutboundAction{GroupID: groupID, Message: result, ShouldSave: true}, nil
}

func (s *Service) historyStrings(ctx context.Context, groupID string, count int) ([]string, error) {
	messages, err := s.store.RecentMessages(ctx, groupID, count)
	if err != nil {
		return nil, err
	}
	return formatStoredMessages(messages), nil
}

func formatStoredMessagesWithImages(messages []pgstore.MessageWithImages) []string {
	result := make([]string, 0, len(messages))
	for _, item := range messages {
		result = append(result, item.Message.Format())
	}
	return result
}

func buildMultimodalPrompt(messages []pgstore.MessageWithImages) (string, []string) {
	texts := formatStoredMessagesWithImages(messages)
	imageURLs := make([]string, 0)
	seen := map[string]struct{}{}
	for _, item := range messages {
		for _, image := range item.Images {
			if image.URL == nil {
				continue
			}
			url := strings.TrimSpace(*image.URL)
			if url == "" {
				continue
			}
			if _, exists := seen[url]; exists {
				continue
			}
			seen[url] = struct{}{}
			imageURLs = append(imageURLs, url)
		}
	}
	return strings.Join(texts, "\n"), imageURLs
}

func (s *Service) messageImagesSince(ctx context.Context, groupID string, start time.Time) ([]string, error) {
	messages, err := s.store.MessagesSince(ctx, groupID, start)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, nil
	}
	latest := messages[len(messages)-1].Time
	rows, err := s.store.RecentMessageAndImages(ctx, groupID, len(messages))
	if err != nil {
		return nil, err
	}
	imageURLs := make([]string, 0)
	seen := map[string]struct{}{}
	for _, row := range rows {
		if row.Message.Time.Before(start) || row.Message.Time.After(latest) {
			continue
		}
		for _, image := range row.Images {
			if image.URL == nil {
				continue
			}
			url := strings.TrimSpace(*image.URL)
			if url == "" {
				continue
			}
			if _, exists := seen[url]; exists {
				continue
			}
			seen[url] = struct{}{}
			imageURLs = append(imageURLs, url)
		}
	}
	return imageURLs, nil
}

func formatStoredMessages(messages []pgstore.StoredMessage) []string {
	result := make([]string, 0, len(messages))
	for _, item := range messages {
		result = append(result, item.Format())
	}
	return result
}
