package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"strings"
	"time"

	"njk_go/internal/client/pgstore"
	"njk_go/internal/napcat"

	"github.com/corona10/goimagehash"
	_ "golang.org/x/image/webp"
)

const duplicateImageThreshold = 5

func (s *Service) SaveAndCheckDuplicate(ctx context.Context, groupID string, imageURL string, messageID string) (*DuplicateImage, error) {
	return s.saveAndCheckImage(ctx, groupID, imageURL, messageID, false)
}

func (s *Service) saveAndCheckImage(ctx context.Context, groupID string, imageURL string, messageID string, isEmoji bool) (*DuplicateImage, error) {
	data, err := s.DownloadImageBytes(ctx, imageURL)
	if err != nil {
		return nil, err
	}
	hash, err := calculatePHash(data)
	if err != nil {
		return nil, err
	}

	if isEmoji {
		if err := s.ensureMemeStored(ctx, data, hash); err != nil {
			log.Printf("【表情包入库失败】group=%s message=%s err=%v", groupID, messageID, err)
		}
	}

	record, err := s.store.SaveImage(ctx, messageID, hash, imageURL)
	if err != nil {
		return nil, err
	}

	whitelisted, err := s.store.IsMemePHash(ctx, hash)
	if err != nil {
		return nil, err
	}
	if whitelisted {
		log.Printf("【表情包免重命中】group=%s message=%s phash=%s", groupID, messageID, hash)
		return nil, nil
	}

	candidates, err := s.store.GroupImageCandidates(ctx, groupID, record.ID, messageID)
	if err != nil {
		return nil, err
	}

	target, err := decodeHash(hash)
	if err != nil {
		return nil, err
	}

	var duplicates []pgstore.StoredImage
	for _, candidate := range candidates {
		source, err := decodeHash(candidate.ImageHash)
		if err != nil {
			continue
		}
		if hammingDistance(target, source) <= duplicateImageThreshold {
			duplicates = append(duplicates, candidate)
		}
	}
	if len(duplicates) == 0 {
		return nil, nil
	}

	earliest := duplicates[0]
	for _, item := range duplicates[1:] {
		if item.Time.Before(earliest.Time) {
			earliest = item
		}
	}

	name := earliest.Card
	if name == "" {
		name = earliest.Nickname
	}
	if name == "" {
		name = "Unknown User"
	}

	return &DuplicateImage{
		Count:      len(duplicates),
		MessageID:  earliest.MessageID,
		SenderName: name,
		SentAt:     earliest.Time,
	}, nil
}

func (s *Service) ensureMemeStored(ctx context.Context, data []byte, phash string) error {
	if s == nil || s.store == nil || s.imageStore == nil {
		log.Printf("【表情包未写入】reason=依赖未初始化 phash=%s", phash)
		return fmt.Errorf("meme store dependencies not available")
	}

	sha256Hex := calculateSHA256(data)
	release, acquired := s.acquireMemeSlot(sha256Hex)
	if !acquired {
		log.Printf("【表情包未写入】reason=同sha256并发处理中 sha256=%s phash=%s", sha256Hex, phash)
		return nil
	}
	defer release()

	existing, err := s.store.FindMemeBySHA256(ctx, sha256Hex)
	if err != nil {
		log.Printf("【表情包未写入】reason=查询sha256失败 sha256=%s phash=%s err=%v", sha256Hex, phash, err)
		return err
	}
	if existing != nil {
		if isMemeUntagged(*existing) {
			mimeType, _, mimeErr := detectImageMIMEAndExt(data)
			if mimeErr != nil {
				log.Printf("【表情包补标跳过】meme_id=%d sha256=%s reason=识别图片格式失败 err=%v", existing.ID, sha256Hex, mimeErr)
				return nil
			}
			log.Printf("【表情包已存在但未标注，触发补标】meme_id=%d sha256=%s phash=%s mime=%s", existing.ID, sha256Hex, phash, mimeType)
			s.tagMemeAsync(existing.ID, data, mimeType)
			return nil
		}
		log.Printf("【表情包未写入】reason=sha256已存在 sha256=%s phash=%s", sha256Hex, phash)
		return nil
	}

	mimeType, ext, err := detectImageMIMEAndExt(data)
	if err != nil {
		log.Printf("【表情包未写入】reason=识别图片格式失败 sha256=%s phash=%s err=%v", sha256Hex, phash, err)
		return err
	}

	fileName := fmt.Sprintf("meme_%s%s", sha256Hex[:16], ext)
	if err := s.imageStore.SaveRaw(data, fileName); err != nil {
		log.Printf("【表情包未写入】reason=保存原文件失败 sha256=%s file=%s err=%v", sha256Hex, fileName, err)
		return err
	}

	meme, err := s.store.CreateMeme(ctx, sha256Hex, phash, fileName)
	if err != nil {
		log.Printf("【表情包未写入】reason=写入数据库失败 sha256=%s phash=%s file=%s err=%v", sha256Hex, phash, fileName, err)
		return err
	}

	log.Printf("【表情包已写入】meme_id=%d sha256=%s phash=%s file=%s mime=%s", meme.ID, sha256Hex, phash, fileName, mimeType)
	s.tagMemeAsync(meme.ID, data, mimeType)
	return nil
}

func (s *Service) acquireMemeSlot(sha256Hex string) (func(), bool) {
	s.memeInFlightMu.Lock()
	defer s.memeInFlightMu.Unlock()

	if s.memeInFlight == nil {
		s.memeInFlight = map[string]struct{}{}
	}
	if _, exists := s.memeInFlight[sha256Hex]; exists {
		return nil, false
	}
	s.memeInFlight[sha256Hex] = struct{}{}
	return func() {
		s.memeInFlightMu.Lock()
		delete(s.memeInFlight, sha256Hex)
		s.memeInFlightMu.Unlock()
	}, true
}

func calculateSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *Service) DownloadImageBytes(ctx context.Context, url string) ([]byte, error) {
	if s == nil || s.httpClient == nil {
		return nil, fmt.Errorf("http client not available")
	}
	return s.httpClient.DownloadBytes(ctx, url)
}

func calculatePHash(data []byte) (string, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	hash, err := goimagehash.PerceptionHash(img)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%016x", hash.GetHash()), nil
}

func decodeHash(hash string) ([]byte, error) {
	hash = normalizeStoredHash(hash)
	return hex.DecodeString(hash)
}

func normalizeStoredHash(hash string) string {
	hash = strings.TrimSpace(hash)
	if len(hash) >= 2 && hash[1] == ':' {
		return hash[2:]
	}
	return hash
}

func hammingDistance(left []byte, right []byte) int {
	limit := len(left)
	if len(right) < limit {
		limit = len(right)
	}
	distance := 0
	for i := 0; i < limit; i++ {
		distance += bitsCount(left[i] ^ right[i])
	}
	return distance
}

func bitsCount(v byte) int {
	count := 0
	for v > 0 {
		count += int(v & 1)
		v >>= 1
	}
	return count
}

type DuplicateImage struct {
	Count      int
	MessageID  string
	SenderName string
	SentAt     time.Time
}

func isEmojiImage(segment napcat.MessageSegment) bool {
	data := segment.Data
	return data.EmojiID != "" || data.EmojiPackageID != 0 || data.Key != "" || data.SubType == 1 || strings.Contains(data.Summary, "动画表情")
}
