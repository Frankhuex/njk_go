package service

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"njk_go/internal/client/pgstore"
)

const groupContextUpdateInterval = 180 * time.Minute

func (s *Service) groupContextLock(groupID string) *sync.Mutex {
	s.contextUpdateMu.Lock()
	defer s.contextUpdateMu.Unlock()
	if s.contextLocks == nil {
		s.contextLocks = map[string]*sync.Mutex{}
	}
	lock, ok := s.contextLocks[groupID]
	if !ok {
		lock = &sync.Mutex{}
		s.contextLocks[groupID] = lock
	}
	return lock
}

func buildNJKSystemPromptWithMemory(baseSystemPrompt string, memory string) string {
	trimmedMemory := strings.TrimSpace(memory)
	if trimmedMemory == "" {
		return baseSystemPrompt
	}
	memoryBlock := "以下是你目前记住的部分群聊背景（并非全部记忆）：\n" + trimmedMemory
	trimmedBase := strings.TrimSpace(baseSystemPrompt)
	if trimmedBase == "" {
		return memoryBlock
	}
	return trimmedBase + "\n\n" + memoryBlock
}

func buildGroupContextUpdatePrompt(currentContext string, formattedHistory []string) string {
	current := strings.TrimSpace(currentContext)
	if current == "" {
		current = "（无）"
	}
	return fmt.Sprintf("【当前群聊记忆】\n%s\n\n【最新聊天记录】\n%s", current, strings.Join(formattedHistory, "\n"))
}

func (s *Service) handleContextCommand(ctx context.Context, groupID string) (*OutboundAction, error) {
	latest, err := s.store.LatestGroupContext(ctx, groupID)
	if err != nil {
		return nil, err
	}
	if latest == nil || strings.TrimSpace(latest.Content) == "" {
		return simpleOutbound(groupID, "当前群暂无 context 记录"), nil
	}
	return simpleOutbound(groupID, latest.Content), nil
}

func (s *Service) handleUpdateContextCommand(ctx context.Context, groupID string, match CommandMatch) (*OutboundAction, error) {
	count, ok := parseAIHistoryCount(match.Groups[1])
	if !ok {
		return simpleOutbound(groupID, fmt.Sprintf("最多%d条", maxAIHistoryMessages)), nil
	}
	if count <= 0 {
		return insufficientHistory(groupID), nil
	}
	history, err := s.store.RecentMessageAndImages(ctx, groupID, count)
	if err != nil {
		return nil, err
	}
	if len(history) == 0 {
		return insufficientHistory(groupID), nil
	}
	formattedHistory := formatStoredMessagesWithImages(history)
	_, imageURLs := buildMultimodalPrompt(history)
	saved, err := s.updateGroupContextWithHistory(ctx, groupID, formattedHistory, imageURLs)
	if err != nil {
		return nil, err
	}
	if saved == nil {
		return simpleOutbound(groupID, "更新群 context 失败：模型未返回有效内容"), nil
	}
	return simpleOutbound(groupID, fmt.Sprintf("已更新群 context（v%d），使用 .context 查看完整内容", saved.Version)), nil
}

func (s *Service) updateGroupContextWithHistory(ctx context.Context, groupID string, formattedHistory []string, imageURLs []string) (*pgstore.StoredGroupContext, error) {
	if len(formattedHistory) == 0 {
		return nil, nil
	}
	lock := s.groupContextLock(groupID)
	lock.Lock()
	defer lock.Unlock()

	command, err := s.aiCommand(commandUpdateContext)
	if err != nil {
		return nil, err
	}
	latest, err := s.store.LatestGroupContext(ctx, groupID)
	if err != nil {
		return nil, err
	}
	var currentContent string
	if latest != nil {
		currentContent = latest.Content
	}
	userPrompt := buildGroupContextUpdatePrompt(currentContent, formattedHistory)
	result, err := s.completeCommand(ctx, groupID, command, userPrompt, imageURLs, nil)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(result)
	if trimmed == "" {
		return nil, nil
	}
	return s.store.SaveGroupContext(ctx, groupID, trimmed)
}

func (s *Service) StartGroupContextScheduler(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(groupContextUpdateInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.runGroupContextTick(ctx, now)
			}
		}
	}()
}

func (s *Service) runGroupContextTick(ctx context.Context, now time.Time) {
	if s.store == nil {
		return
	}
	since := now.Add(-groupContextUpdateInterval)
	groupIDs, err := s.store.ActiveGroupIDsSince(ctx, since)
	if err != nil {
		log.Printf("【定时更新group_context失败】查询活跃群出错: %v", err)
		return
	}
	for _, groupID := range groupIDs {
		if ctx.Err() != nil {
			return
		}
		messages, err := s.store.MessagesSince(ctx, groupID, since)
		if err != nil {
			log.Printf("【定时更新group_context失败】group=%s 查询消息出错: %v", groupID, err)
			continue
		}
		if len(messages) == 0 {
			continue
		}
		imageURLs, err := s.messageImagesSince(ctx, groupID, since)
		if err != nil {
			log.Printf("【定时更新group_context】group=%s 查询图片出错，降级纯文本: %v", groupID, err)
			imageURLs = nil
		}
		saved, err := s.updateGroupContextWithHistory(ctx, groupID, formatStoredMessages(messages), imageURLs)
		if err != nil {
			log.Printf("【定时更新group_context失败】group=%s err=%v", groupID, err)
			continue
		}
		if saved != nil {
			log.Printf("【定时更新group_context成功】group=%s version=%d messages=%d images=%d", groupID, saved.Version, len(messages), len(imageURLs))
		}
	}
}
