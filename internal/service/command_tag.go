package service

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"njk_go/internal/dal/model"
)

type memeTagOutput struct {
	ID           int64   `json:"id"`
	FileName     string  `json:"file_name"`
	OcrWords     *string `json:"ocr_words"`
	EmotionWords *string `json:"emotion_words"`
	SceneWords   *string `json:"scene_words"`
	VisualWords  *string `json:"visual_words"`
}

func (s *Service) handleTagCommand(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
	rawCount := ""
	if len(match.Groups) > 1 {
		rawCount = strings.TrimSpace(match.Groups[1])
	}
	replyID := strings.TrimSpace(cmdCtx.ReplyID)

	var (
		memes []model.Meme
		err   error
	)
	if rawCount != "" {
		count, convErr := strconv.Atoi(rawCount)
		if convErr != nil || count <= 0 {
			return simpleOutbound(cmdCtx.GroupID, "参数错误"), nil
		}
		if s == nil || s.store == nil {
			return simpleOutbound(cmdCtx.GroupID, "未找到表情包"), nil
		}
		memes, err = s.store.RecentAndReplyMessageMemes(ctx, cmdCtx.GroupID, count, replyID)
	} else {
		if replyID == "" {
			return simpleOutbound(cmdCtx.GroupID, "需要引用表情包消息"), nil
		}
		if s == nil || s.store == nil {
			return simpleOutbound(cmdCtx.GroupID, "未找到表情包"), nil
		}
		memes, err = s.store.MemesByMessageID(ctx, cmdCtx.GroupID, replyID)
	}
	if err != nil {
		return nil, err
	}
	if len(memes) == 0 {
		return simpleOutbound(cmdCtx.GroupID, "未找到表情包"), nil
	}

	for _, meme := range memes {
		if isMemeUntagged(meme) {
			s.retryTagMemeFromFileAsync(meme)
		}
	}

	message, err := formatMemeTagJSON(memes)
	if err != nil {
		return nil, err
	}
	return &OutboundAction{
		GroupID:      cmdCtx.GroupID,
		Message:      message,
		PreserveText: true,
		ShouldSave:   false,
	}, nil
}

func formatMemeTagJSON(memes []model.Meme) (string, error) {
	items := make([]string, 0, len(memes))
	for _, meme := range memes {
		view := memeTagOutput{
			ID:           meme.ID,
			FileName:     meme.FileName,
			OcrWords:     meme.OcrWords,
			EmotionWords: meme.EmotionWords,
			SceneWords:   meme.SceneWords,
			VisualWords:  meme.VisualWords,
		}
		encoded, err := json.MarshalIndent(view, "", "    ")
		if err != nil {
			return "", err
		}
		items = append(items, string(encoded))
	}
	return strings.Join(items, "\n"), nil
}
