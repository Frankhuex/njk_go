package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"njk_go/internal/dal/model"
	"njk_go/internal/napcat"
)

const (
	maxFaceIDSegments = 50
	maxFaceStickers   = 10
)

func (s *Service) handleFaceIDCommand(ctx context.Context, groupID string, messageID string, match CommandMatch) (*OutboundAction, error) {
	return s.handleFaceID(ctx, groupID, messageID, match, false)
}

func (s *Service) handleFaceIDTagCommand(ctx context.Context, groupID string, messageID string, match CommandMatch) (*OutboundAction, error) {
	return s.handleFaceID(ctx, groupID, messageID, match, true)
}

func (s *Service) handleFaceID(ctx context.Context, groupID string, messageID string, match CommandMatch, showTag bool) (*OutboundAction, error) {
	if len(match.Groups) < 2 {
		return simpleOutbound(groupID, "参数错误"), nil
	}

	left, err := strconv.Atoi(match.Groups[1])
	if err != nil {
		return simpleOutbound(groupID, "参数错误"), nil
	}
	right := left
	if len(match.Groups) > 2 && match.Groups[2] != "" {
		right, err = strconv.Atoi(match.Groups[2])
		if err != nil {
			return simpleOutbound(groupID, "参数错误"), nil
		}
	}

	if left <= 0 || right <= 0 || left > right {
		return simpleOutbound(groupID, "参数错误"), nil
	}
	if right-left+1 > maxFaceIDSegments {
		return simpleOutbound(groupID, fmt.Sprintf("太多啦，最多%d个", maxFaceIDSegments)), nil
	}

	emojiIDs := make([]string, 0, right-left+1)
	faceIDs := make([]string, 0, right-left+1)
	for id := left; id <= right; id++ {
		idStr := strconv.Itoa(id)
		faceIDs = append(faceIDs, idStr)
		if id-left+1 <= maxFaceStickers {
			emojiIDs = append(emojiIDs, idStr)
		}
	}

	if !showTag {
		segments := make([]napcat.MessageSegment, 0, len(faceIDs))
		for _, idStr := range faceIDs {
			segments = append(segments, napcat.NewFaceSegment(napcat.ID(idStr)))
		}
		return &OutboundAction{
			GroupID:            groupID,
			Segments:           segments,
			EmojiLikeMessageID: messageID,
			EmojiLikeIDs:       emojiIDs,
			ShouldSave:         true,
		}, nil
	}

	var tagMap map[string]string
	if s != nil && s.store != nil {
		tagMap, err = s.store.FaceTagsByIDs(ctx, faceIDs)
		if err != nil {
			return nil, err
		}
	}

	var msg string
	if left == right {
		idStr := faceIDs[0]
		msg = formatSingleFaceWithTagCQ(idStr, tagMap[idStr])
	} else {
		faces := make([]model.Face, 0, len(faceIDs))
		for _, idStr := range faceIDs {
			var tagsPtr *string
			if t := tagMap[idStr]; t != "" {
				tagVal := t
				tagsPtr = &tagVal
			}
			faces = append(faces, model.Face{
				FaceID: idStr,
				Tags:   tagsPtr,
			})
		}
		msg = formatFacesWithTagsCQ(faces)
	}

	return &OutboundAction{
		GroupID:            groupID,
		Message:            msg,
		EmojiLikeMessageID: messageID,
		EmojiLikeIDs:       emojiIDs,
		ShouldSave:         true,
	}, nil
}

func (s *Service) handleFaceIDAddTagCommand(ctx context.Context, groupID string, match CommandMatch) (*OutboundAction, error) {
	if len(match.Groups) < 3 {
		return simpleOutbound(groupID, "参数错误"), nil
	}
	faceID := strings.TrimSpace(match.Groups[1])
	tags := strings.Fields(match.Groups[2])
	if faceID == "" || len(tags) == 0 {
		return simpleOutbound(groupID, "参数错误"), nil
	}
	updated, found, err := s.store.AppendFaceTags(ctx, faceID, tags)
	if err != nil {
		return nil, err
	}
	if !found {
		return simpleOutbound(groupID, fmt.Sprintf("face %s 不存在", faceID)), nil
	}
	return simpleOutbound(groupID, formatSingleFaceWithTagCQ(faceID, updated)), nil
}

func (s *Service) handleFaceIDDeleteTagCommand(ctx context.Context, groupID string, match CommandMatch) (*OutboundAction, error) {
	if len(match.Groups) < 2 {
		return simpleOutbound(groupID, "参数错误"), nil
	}
	faceID := strings.TrimSpace(match.Groups[1])
	if faceID == "" {
		return simpleOutbound(groupID, "参数错误"), nil
	}
	found, err := s.store.ClearFaceTags(ctx, faceID)
	if err != nil {
		return nil, err
	}
	if !found {
		return simpleOutbound(groupID, fmt.Sprintf("face %s 不存在", faceID)), nil
	}
	return simpleOutbound(groupID, fmt.Sprintf("%s[CQ:face,id=%s] tag已清空", faceID, faceID)), nil
}

func (s *Service) handleSearchFaceCommand(ctx context.Context, groupID string, messageID string, match CommandMatch) (*OutboundAction, error) {
	if len(match.Groups) < 2 {
		return simpleOutbound(groupID, "参数错误"), nil
	}
	keywords := strings.Fields(match.Groups[1])
	if len(keywords) == 0 {
		return simpleOutbound(groupID, "参数错误"), nil
	}
	faces, err := s.store.SearchFacesByKeywords(ctx, keywords, maxFaceIDSegments)
	if err != nil {
		return nil, err
	}
	if len(faces) == 0 {
		return simpleOutbound(groupID, "没找到相关系统表情"), nil
	}

	emojiIDs := make([]string, 0, min(len(faces), maxFaceStickers))
	for i, face := range faces {
		if i >= maxFaceStickers {
			break
		}
		emojiIDs = append(emojiIDs, face.FaceID)
	}

	return &OutboundAction{
		GroupID:            groupID,
		Message:            formatFacesWithTagsCQ(faces),
		EmojiLikeMessageID: messageID,
		EmojiLikeIDs:       emojiIDs,
		ShouldSave:         false,
	}, nil
}

func formatSingleFaceWithTagCQ(faceID string, tags string) string {
	tags = strings.TrimSpace(tags)
	if tags == "" {
		return fmt.Sprintf("%s[CQ:face,id=%s]", faceID, faceID)
	}
	return fmt.Sprintf("%s[CQ:face,id=%s] %s", faceID, faceID, tags)
}

func formatFacesWithTagsCQ(faces []model.Face) string {
	parts := make([]string, 0, len(faces))
	for _, face := range faces {
		entry := fmt.Sprintf("%s[CQ:face,id=%s]", face.FaceID, face.FaceID)
		if face.Tags != nil {
			if tags := strings.TrimSpace(*face.Tags); tags != "" {
				entry += " " + tags
			}
		}
		parts = append(parts, entry)
	}
	return strings.Join(parts, "，")
}
