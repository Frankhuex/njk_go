package service

import (
	"context"
	"log"

	"njk_go/internal/util/urand"
)

func (s *Service) handleMemeCommand(ctx context.Context, groupID string, match CommandMatch) (*OutboundAction, error) {
	rawKeywords := ""
	if len(match.Groups) > 1 {
		rawKeywords = match.Groups[1]
	}
	keywords := sanitizeMemeKeywords([]string{rawKeywords})
	if len(keywords) == 0 {
		if imageURL, phash, ok := s.pickRandomMeme(ctx, groupID); ok {
			return savedImageOutbound(groupID, []string{imageURL}, []string{phash}), nil
		}
		return simpleOutbound(groupID, "表情包库为空"), nil
	}

	if imageURL, phash, ok := s.searchMemeByKeywords(ctx, groupID, keywords); ok {
		return savedImageOutbound(groupID, []string{imageURL}, []string{phash}), nil
	}
	return simpleOutbound(groupID, "没找到相关表情包"), nil
}

func (s *Service) pickMemeWithRandomFallback(ctx context.Context, groupID string, keywords []string) (string, string, bool) {
	if len(keywords) > 0 {
		if imageURL, phash, ok := s.searchMemeByKeywords(ctx, groupID, keywords); ok {
			return imageURL, phash, true
		}
	}
	log.Printf("【NJK表情包兜底随机抽取】group=%s keywords=%v", groupID, keywords)
	return s.pickRandomMeme(ctx, groupID)
}

func (s *Service) searchMemeByKeywords(ctx context.Context, groupID string, keywords []string) (string, string, bool) {
	if s == nil || s.store == nil || s.imageStore == nil {
		log.Printf("【表情包检索跳过】group=%s reason=依赖未初始化", groupID)
		return "", "", false
	}
	if len(keywords) == 0 {
		return "", "", false
	}

	candidates, err := s.store.SearchMemesByKeywords(ctx, keywords, njkMemeTopK)
	if err != nil {
		log.Printf("【表情包检索失败】group=%s keywords=%v err=%v", groupID, keywords, err)
		return "", "", false
	}
	if len(candidates) == 0 {
		log.Printf("【表情包未命中】group=%s keywords=%v", groupID, keywords)
		return "", "", false
	}
	log.Printf("【表情包检索命中】group=%s candidates=%d keywords=%v", groupID, len(candidates), keywords)

	indices := make([]int, len(candidates))
	for i := range indices {
		indices[i] = i
	}
	for i := len(indices) - 1; i > 0; i-- {
		j := urand.Range(0, i)
		indices[i], indices[j] = indices[j], indices[i]
	}

	for _, idx := range indices {
		meme := candidates[idx]
		imageURL, err := s.imageStore.ReadImage(meme.FileName)
		if err != nil {
			log.Printf("【表情包文件不可读】group=%s meme_id=%d file=%s err=%v", groupID, meme.ID, meme.FileName, err)
			continue
		}
		log.Printf("【命中表情包】group=%s meme_id=%d file=%s keywords=%v", groupID, meme.ID, meme.FileName, keywords)
		return imageURL, meme.Phash, true
	}

	return "", "", false
}

func (s *Service) pickRandomMeme(ctx context.Context, groupID string) (string, string, bool) {
	if s == nil || s.store == nil || s.imageStore == nil {
		log.Printf("【随机表情包跳过】group=%s reason=依赖未初始化", groupID)
		return "", "", false
	}

	candidates, err := s.store.RandomMemes(ctx, njkMemeTopK)
	if err != nil {
		log.Printf("【随机表情包查询失败】group=%s err=%v", groupID, err)
		return "", "", false
	}
	if len(candidates) == 0 {
		log.Printf("【随机表情包为空】group=%s", groupID)
		return "", "", false
	}

	for _, meme := range candidates {
		imageURL, err := s.imageStore.ReadImage(meme.FileName)
		if err != nil {
			log.Printf("【表情包文件不可读】group=%s meme_id=%d file=%s err=%v", groupID, meme.ID, meme.FileName, err)
			continue
		}
		if isMemeUntagged(meme) {
			s.retryTagMemeFromFileAsync(meme)
		}
		log.Printf("【随机命中表情包】group=%s meme_id=%d file=%s", groupID, meme.ID, meme.FileName)
		return imageURL, meme.Phash, true
	}

	return "", "", false
}
