package service

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"

	"njk_go/internal/dal/model"
	"njk_go/internal/napcat"
	"njk_go/internal/util/urand"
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

	if left < 0 || right < 0 || left > right {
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

	var faceMap map[string]model.Face
	if s != nil && s.store != nil {
		faceMap, err = s.store.FacesByIDs(ctx, faceIDs)
		if err != nil {
			return nil, err
		}
	}

	var msg string
	if left == right {
		idStr := faceIDs[0]
		face, ok := faceMap[idStr]
		if !ok {
			return simpleOutbound(groupID, fmt.Sprintf("face %s 不存在", idStr)), nil
		}
		msg = formatFaceWithMetaCQ(face)
	} else {
		faces := make([]model.Face, 0, len(faceIDs))
		foundEmojiIDs := make([]string, 0, min(len(faceIDs), maxFaceStickers))
		for _, idStr := range faceIDs {
			face, ok := faceMap[idStr]
			if !ok {
				continue
			}
			faces = append(faces, face)
			if len(foundEmojiIDs) < maxFaceStickers {
				foundEmojiIDs = append(foundEmojiIDs, idStr)
			}
		}
		if len(faces) == 0 {
			return simpleOutbound(groupID, fmt.Sprintf("face %d-%d 不存在", left, right)), nil
		}
		emojiIDs = foundEmojiIDs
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
	oldTags, found, err := s.store.ClearFaceTags(ctx, faceID)
	if err != nil {
		return nil, err
	}
	if !found {
		return simpleOutbound(groupID, fmt.Sprintf("face %s 不存在", faceID)), nil
	}
	return simpleOutbound(groupID, fmt.Sprintf("%s[CQ:face,id=%s] tag已清空：%s", faceID, faceID, oldTags)), nil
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

func (s *Service) pickFaceIDWithRandomFallback(ctx context.Context, groupID string, keywords []string) (string, bool) {
	if s == nil || s.store == nil {
		log.Printf("【NJK系统表情检索跳过】group=%s reason=store未初始化", groupID)
		return "", false
	}

	if len(keywords) > 0 {
		candidates, err := s.store.SearchFacesByKeywords(ctx, keywords, njkMemeTopK)
		if err != nil {
			log.Printf("【NJK系统表情检索失败】group=%s keywords=%v err=%v", groupID, keywords, err)
		} else if len(candidates) == 0 {
			log.Printf("【NJK系统表情未命中】group=%s keywords=%v", groupID, keywords)
		} else {
			selected := candidates[urand.Range(0, len(candidates)-1)]
			log.Printf("【NJK命中系统表情】group=%s candidates=%d face_id=%s keywords=%v", groupID, len(candidates), selected.FaceID, keywords)
			return selected.FaceID, true
		}
	}

	log.Printf("【NJK系统表情兜底随机抽取】group=%s keywords=%v", groupID, keywords)
	candidates, err := s.store.RandomFaces(ctx, njkMemeTopK)
	if err != nil {
		log.Printf("【NJK随机系统表情查询失败】group=%s err=%v", groupID, err)
		return "", false
	}
	if len(candidates) == 0 {
		log.Printf("【NJK随机系统表情为空】group=%s", groupID)
		return "", false
	}
	selected := candidates[0]
	log.Printf("【NJK随机命中系统表情】group=%s face_id=%s", groupID, selected.FaceID)
	return selected.FaceID, true
}

func formatFaceWithMetaCQ(face model.Face) string {
	entry := fmt.Sprintf("%s[CQ:face,id=%s]", face.FaceID, face.FaceID)
	if face.EmojiChar != nil {
		if v := strings.TrimSpace(*face.EmojiChar); v != "" {
			entry += v
		}
	}
	for _, field := range []*string{face.Describe, face.Tags} {
		if field != nil {
			if v := strings.TrimSpace(*field); v != "" {
				entry += " " + v
			}
		}
	}
	return entry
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
		parts = append(parts, formatFaceWithMetaCQ(face))
	}
	return strings.Join(parts, "，")
}
