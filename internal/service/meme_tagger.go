package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"njk_go/internal/client/ai"
	"njk_go/internal/dal/model"
)

const (
	memeTagMaxAttempts = 3
	memeTagTimeout     = 30 * time.Second
)

const memeTagSystemPrompt = `你是一个群聊表情包标注助手。请观察用户发送的表情包图片，提取四类中文关键词用于后续检索。
你必须只返回一个合法的 JSON 对象，不要包含任何额外解释或前后缀文本，格式严格如下：
{
  "ocr_words": "图片中出现的文字关键词，用空格分隔；若图中没有文字则为空字符串",
  "emotion_words": "表情包传达的情绪关键词，用空格分隔；若无则为空字符串",
  "scene_words": "适合发送该表情包的聊天场景关键词，用空格分隔；若无则为空字符串",
  "visual_words": "画面主体、角色、动作、风格等视觉特征关键词，用空格分隔；若无则为空字符串"
}
要求：
1. 四个字段必须全部存在且值为字符串。
2. 每个字段内用单个空格分隔多个简短关键词，不要使用顿号、逗号或换行。`

const memeTagUserPrompt = "请识别这张表情包并按要求的 JSON 格式输出四类关键词。"

type memeKeywords struct {
	OCRWords     string
	EmotionWords string
	SceneWords   string
	VisualWords  string
}

type rawMemeKeywords struct {
	OCRWords     *string `json:"ocr_words"`
	EmotionWords *string `json:"emotion_words"`
	SceneWords   *string `json:"scene_words"`
	VisualWords  *string `json:"visual_words"`
}

func detectImageMIMEAndExt(data []byte) (string, string, error) {
	if len(data) == 0 {
		return "", "", fmt.Errorf("image data is empty")
	}
	mimeType := http.DetectContentType(data)
	switch mimeType {
	case "image/jpeg":
		return mimeType, ".jpg", nil
	case "image/png":
		return mimeType, ".png", nil
	case "image/gif":
		return mimeType, ".gif", nil
	case "image/webp":
		return mimeType, ".webp", nil
	case "image/bmp":
		return mimeType, ".bmp", nil
	default:
		return "", "", fmt.Errorf("unsupported image mime type: %s", mimeType)
	}
}

func encodeImageDataURL(data []byte, mimeType string) string {
	return fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(data))
}

func parseMemeKeywords(raw string) (*memeKeywords, error) {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty json object in response")
	}

	var parsed rawMemeKeywords
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return nil, fmt.Errorf("unmarshal meme keywords json: %w", err)
	}
	if parsed.OCRWords == nil || parsed.EmotionWords == nil || parsed.SceneWords == nil || parsed.VisualWords == nil {
		return nil, fmt.Errorf("missing required keyword fields in json")
	}

	return &memeKeywords{
		OCRWords:     normalizeKeywordList(*parsed.OCRWords),
		EmotionWords: normalizeKeywordList(*parsed.EmotionWords),
		SceneWords:   normalizeKeywordList(*parsed.SceneWords),
		VisualWords:  normalizeKeywordList(*parsed.VisualWords),
	}, nil
}

func extractJSONObject(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start == -1 || end == -1 || end < start {
		return ""
	}
	return strings.TrimSpace(trimmed[start : end+1])
}

func normalizeKeywordList(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(fields))
	result := make([]string, 0, len(fields))
	for _, field := range fields {
		if _, ok := seen[field]; ok {
			continue
		}
		seen[field] = struct{}{}
		result = append(result, field)
	}
	return strings.Join(result, " ")
}

func (s *Service) generateMemeKeywords(ctx context.Context, data []byte, mimeType string) (*memeKeywords, error) {
	if s == nil || s.aiClient == nil {
		return nil, fmt.Errorf("ai client not configured")
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("image data is empty")
	}
	if strings.TrimSpace(mimeType) == "" {
		return nil, fmt.Errorf("image mime type is empty")
	}

	dataURL := encodeImageDataURL(data, mimeType)
	var lastErr error

	for attempt := 1; attempt <= memeTagMaxAttempts; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, memeTagTimeout)
		content, err := s.aiClient.CompleteMultimodal(attemptCtx, memeTagSystemPrompt, memeTagUserPrompt, []string{dataURL}, nil)
		cancel()
		if err != nil {
			if errors.Is(err, ai.ErrHighRiskRejection) {
				return nil, err
			}
			lastErr = err
			log.Printf("【表情包VLM调用失败】attempt=%d/%d err=%v", attempt, memeTagMaxAttempts, err)
			continue
		}

		keywords, err := parseMemeKeywords(content)
		if err != nil {
			lastErr = err
			log.Printf("【表情包关键词JSON解析失败】attempt=%d/%d err=%v raw=%q", attempt, memeTagMaxAttempts, err, content)
			continue
		}
		return keywords, nil
	}

	return nil, lastErr
}

func isMemeUntagged(meme model.Meme) bool {
	return meme.OcrWords == nil && meme.EmotionWords == nil && meme.SceneWords == nil && meme.VisualWords == nil
}

func (s *Service) acquireMemeTagSlot(memeID int64) (func(), bool) {
	s.memeTagInFlightMu.Lock()
	defer s.memeTagInFlightMu.Unlock()

	if s.memeTagInFlight == nil {
		s.memeTagInFlight = map[int64]struct{}{}
	}
	if _, exists := s.memeTagInFlight[memeID]; exists {
		return nil, false
	}
	s.memeTagInFlight[memeID] = struct{}{}
	return func() {
		s.memeTagInFlightMu.Lock()
		delete(s.memeTagInFlight, memeID)
		s.memeTagInFlightMu.Unlock()
	}, true
}

func (s *Service) retryTagMemeFromFileAsync(meme model.Meme) {
	if s == nil || !isMemeUntagged(meme) || meme.ID <= 0 {
		return
	}
	if s.store == nil || s.aiClient == nil || s.imageStore == nil {
		return
	}
	fileName := strings.TrimSpace(meme.FileName)
	if fileName == "" {
		return
	}
	data, err := s.imageStore.ReadBytes(fileName)
	if err != nil {
		log.Printf("【表情包补标跳过】meme_id=%d file=%s reason=读取原文件失败 err=%v", meme.ID, fileName, err)
		return
	}
	mimeType, _, err := detectImageMIMEAndExt(data)
	if err != nil {
		log.Printf("【表情包补标跳过】meme_id=%d file=%s reason=识别图片格式失败 err=%v", meme.ID, fileName, err)
		return
	}
	log.Printf("【表情包触发补标】meme_id=%d file=%s mime=%s", meme.ID, fileName, mimeType)
	s.tagMemeAsync(meme.ID, data, mimeType)
}

func (s *Service) tagMemeAsync(memeID int64, data []byte, mimeType string) {
	if s == nil || s.store == nil || s.aiClient == nil || memeID <= 0 {
		log.Printf("【表情包未关键词】meme_id=%d reason=异步依赖未就绪", memeID)
		return
	}

	release, acquired := s.acquireMemeTagSlot(memeID)
	if !acquired {
		log.Printf("【表情包补标跳过】meme_id=%d reason=正在异步标注中", memeID)
		return
	}

	// Copy bytes so the async worker owns its buffer.
	buf := append([]byte(nil), data...)
	go func() {
		defer release()
		log.Printf("【表情包开始生成关键词】meme_id=%d mime=%s bytes=%d", memeID, mimeType, len(buf))
		ctx := context.Background()
		keywords, err := s.generateMemeKeywords(ctx, buf, mimeType)
		if err != nil {
			log.Printf("【表情包未关键词】meme_id=%d reason=VLM生成失败 err=%v", memeID, err)
			return
		}

		updateCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := s.store.UpdateMemeKeywords(updateCtx, memeID, keywords.OCRWords, keywords.EmotionWords, keywords.SceneWords, keywords.VisualWords); err != nil {
			log.Printf("【表情包未关键词】meme_id=%d reason=回写数据库失败 err=%v", memeID, err)
			return
		}
		log.Printf("【表情包已关键词】meme_id=%d ocr=%q emotion=%q scene=%q visual=%q", memeID, keywords.OCRWords, keywords.EmotionWords, keywords.SceneWords, keywords.VisualWords)
	}()
}
