package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"

	"njk_go/internal/client/ai"
)

// completeCommand applies command-specific presentation once, after context assembly.
func (s *Service) completeCommand(ctx context.Context, groupID string, command compiledCommand, chatContext string, imageURLs []string, temperature *float64) (string, error) {
	return s.completeWithMultimodalFallback(ctx, groupID, command.SystemPrompt, command.userPrompt(chatContext), imageURLs, temperature)
}

func (s *Service) completeWithMultimodalFallback(ctx context.Context, groupID string, systemPrompt string, text string, imageURLs []string, temperature *float64) (string, error) {
	if s == nil || s.aiClient == nil {
		return "", fmt.Errorf("ai client not configured")
	}

	text = strings.TrimSpace(text)
	filteredImageURLs := make([]string, 0, len(imageURLs))
	for _, imageURL := range imageURLs {
		resolved, ok := s.resolveMultimodalImageURL(imageURL)
		if !ok {
			continue
		}
		filteredImageURLs = append(filteredImageURLs, resolved)
	}

	if len(filteredImageURLs) == 0 {
		return s.aiClient.Complete(ctx, systemPrompt, text, temperature)
	}

	result, err := s.aiClient.CompleteMultimodal(ctx, systemPrompt, text, filteredImageURLs, temperature)
	if err == nil {
		return result, nil
	}

	if errors.Is(err, ai.ErrHighRiskRejection) {
		return "", err
	}

	log.Printf("【多模态降级到最新图】group=%s images=%d err=%v", groupID, len(filteredImageURLs), err)
	latestOnly := []string{filteredImageURLs[len(filteredImageURLs)-1]}
	result, latestErr := s.aiClient.CompleteMultimodal(ctx, systemPrompt, text, latestOnly, temperature)
	if latestErr == nil {
		return result, nil
	}

	if errors.Is(latestErr, ai.ErrHighRiskRejection) {
		return "", latestErr
	}

	log.Printf("【多模态回退单模态】group=%s latest_image=1 err=%v", groupID, latestErr)
	fallbackResult, fallbackErr := s.aiClient.Complete(ctx, systemPrompt, text, temperature)
	if fallbackErr != nil {
		return "", fmt.Errorf("multimodal failed: %v; latest-image multimodal failed: %v; fallback failed: %w", err, latestErr, fallbackErr)
	}
	return fallbackResult, nil
}

func (s *Service) resolveMultimodalImageURL(imageURL string) (string, bool) {
	imageURL = strings.TrimSpace(imageURL)
	if imageURL == "" {
		return "", false
	}

	myURL := strings.TrimRight(strings.TrimSpace(s.cfg.MyURL), "/")
	if myURL == "" || s.imageStore == nil {
		return imageURL, true
	}

	prefix := myURL + "/images/"
	if !strings.HasPrefix(imageURL, prefix) {
		return imageURL, true
	}

	rawName := strings.TrimPrefix(imageURL, prefix)
	if idx := strings.IndexAny(rawName, "?#"); idx != -1 {
		rawName = rawName[:idx]
	}
	fileName, err := url.PathUnescape(rawName)
	if err != nil {
		log.Printf("【多模态本地图解码失败】url=%s err=%v", imageURL, err)
		return "", false
	}
	data, err := s.imageStore.ReadBytes(fileName)
	if err != nil {
		log.Printf("【多模态本地图读取失败】file=%s err=%v", fileName, err)
		return "", false
	}
	mimeType, _, err := detectImageMIMEAndExt(data)
	if err != nil {
		log.Printf("【多模态本地图格式识别失败】file=%s err=%v", fileName, err)
		return "", false
	}
	return encodeImageDataURL(data, mimeType), true
}
