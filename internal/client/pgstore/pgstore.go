package pgstore

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"njk_go/internal/dal/model"
	"njk_go/internal/util/uface"
	"njk_go/internal/util/uslice"
	"njk_go/internal/util/utime"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct {
	db *gorm.DB
}

type GetFaceIDMessageRow struct {
	MessageID        string
	SegmentFaceIDs   []string
	EmojiLikeFaceIDs []string
}

func NewStore(db *gorm.DB) *Store {
	return &Store{db: db}
}

func InitStore(dsn string) (*Store, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		log.Printf("数据库连接失败: %v", err)
		return nil, err
	}
	return NewStore(db), nil
}

func (s *Store) UpsertUser(ctx context.Context, userID string, nickname string) error {
	if userID == "" {
		return nil
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"nickname"}),
	}).Create(&model.User{
		UserID:   userID,
		Nickname: nickname,
	}).Error
}

func (s *Store) UpsertGroup(ctx context.Context, groupID string, groupName string) error {
	if groupID == "" {
		return nil
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "group_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"group_name"}),
	}).Create(&model.Group{
		GroupID:   groupID,
		GroupName: groupName,
	}).Error
}

func (s *Store) FindUser(ctx context.Context, userID string) (*model.User, error) {
	if userID == "" {
		return nil, nil
	}
	var user model.User
	err := s.db.WithContext(ctx).First(&user, "user_id = ?", userID).Error
	if err == nil {
		return &user, nil
	}
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	return nil, err
}

func (s *Store) FindMessage(ctx context.Context, messageID string) (*model.Message, error) {
	if messageID == "" {
		return nil, nil
	}
	var message model.Message
	err := s.db.WithContext(ctx).First(&message, "message_id = ?", messageID).Error
	if err == nil {
		return &message, nil
	}
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	return nil, err
}

func (s *Store) SaveMessage(ctx context.Context, message *model.Message) error {
	return s.db.WithContext(ctx).Create(message).Error
}

func (s *Store) SaveAtUser(ctx context.Context, messageID string, userID string) error {
	if messageID == "" || userID == "" {
		return nil
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model.AtUser{
		MessageID: messageID,
		UserID:    userID,
	}).Error
}

func (s *Store) UpsertFace(ctx context.Context, faceID string) error {
	if faceID == "" {
		return nil
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model.Face{
		FaceID: faceID,
	}).Error
}

func (s *Store) MessageExists(ctx context.Context, messageID string) (bool, error) {
	if messageID == "" {
		return false, nil
	}
	var count int64
	if err := s.db.WithContext(ctx).Model(&model.Message{}).Where("message_id = ?", messageID).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) SaveEmojiLike(ctx context.Context, messageID string, userID string, faceID string) error {
	if messageID == "" || userID == "" || faceID == "" {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.Face{
			FaceID: faceID,
		}).Error; err != nil {
			return err
		}
		return tx.Create(&model.EmojiLike{
			MessageID: messageID,
			UserID:    userID,
			FaceID:    faceID,
		}).Error
	})
}

func (s *Store) EnsureNoticeMessage(ctx context.Context, messageID string, groupID string, userID string, eventTime int64) error {
	if messageID == "" {
		return nil
	}
	messageTime := time.Now()
	if eventTime > 0 {
		messageTime = time.Unix(eventTime, 0)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if userID != "" {
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "user_id"}},
				DoNothing: true,
			}).Create(&model.User{
				UserID:   userID,
				Nickname: "",
			}).Error; err != nil {
				return err
			}
		}
		if groupID != "" {
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "group_id"}},
				DoNothing: true,
			}).Create(&model.Group{
				GroupID:   groupID,
				GroupName: "",
			}).Error; err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.Message{
			MessageID: messageID,
			Time:      messageTime,
			SenderID:  nullableString(userID),
			GroupID:   nullableString(groupID),
		}).Error
	})
}

func (s *Store) SaveImage(ctx context.Context, messageID string, imageHash string, imageURL string) (*model.Image, error) {
	record := &model.Image{
		MessageID: messageID,
		ImageHash: imageHash,
		URL:       nullableString(imageURL),
	}
	if err := s.db.WithContext(ctx).Create(record).Error; err != nil {
		return nil, err
	}
	return record, nil
}

func (s *Store) IsMemePHash(ctx context.Context, phash string) (bool, error) {
	if phash == "" {
		return false, nil
	}
	var count int64
	err := s.db.WithContext(ctx).Model(&model.Meme{}).Where("phash = ?", phash).Count(&count).Error
	return count > 0, err
}

func (s *Store) MemeExistsBySHA256(ctx context.Context, sha256Hex string) (bool, error) {
	if sha256Hex == "" {
		return false, nil
	}
	var count int64
	err := s.db.WithContext(ctx).Model(&model.Meme{}).Where("sha256 = ?", sha256Hex).Count(&count).Error
	return count > 0, err
}

func (s *Store) FindMemeBySHA256(ctx context.Context, sha256Hex string) (*model.Meme, error) {
	if sha256Hex == "" {
		return nil, nil
	}
	var meme model.Meme
	err := s.db.WithContext(ctx).Where("sha256 = ?", sha256Hex).Order("id ASC").First(&meme).Error
	if err == nil {
		return &meme, nil
	}
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	return nil, err
}

func (s *Store) CreateMeme(ctx context.Context, sha256Hex string, phash string, fileName string) (*model.Meme, error) {
	record := &model.Meme{
		Sha256:   sha256Hex,
		Phash:    phash,
		FileName: fileName,
	}
	if err := s.db.WithContext(ctx).Create(record).Error; err != nil {
		return nil, err
	}
	return record, nil
}

func (s *Store) UpdateMemeKeywords(ctx context.Context, id int64, ocrWords string, emotionWords string, sceneWords string, visualWords string) error {
	return s.db.WithContext(ctx).Model(&model.Meme{}).Where("id = ?", id).Updates(map[string]any{
		"ocr_words":     ocrWords,
		"emotion_words": emotionWords,
		"scene_words":   sceneWords,
		"visual_words":  visualWords,
	}).Error
}

func escapeILIKEPattern(token string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(token) + "%"
}

func dedupeNonEmptyTokens(keywords []string) []string {
	result := make([]string, 0, len(keywords))
	seen := make(map[string]struct{}, len(keywords))
	for _, keyword := range keywords {
		for _, token := range strings.Fields(keyword) {
			if token == "" {
				continue
			}
			if _, exists := seen[token]; exists {
				continue
			}
			seen[token] = struct{}{}
			result = append(result, token)
		}
	}
	return result
}

func (s *Store) SearchMemesByKeywords(ctx context.Context, keywords []string, limit int) ([]model.Meme, error) {
	if limit <= 0 {
		return nil, nil
	}
	tokens := dedupeNonEmptyTokens(keywords)
	if len(tokens) == 0 {
		return nil, nil
	}

	const expr = `(COALESCE(m.ocr_words, '') || ' ' || COALESCE(m.emotion_words, '') || ' ' || COALESCE(m.scene_words, '') || ' ' || COALESCE(m.visual_words, ''))`
	whereParts := make([]string, 0, len(tokens))
	scoreParts := make([]string, 0, len(tokens))
	args := make([]any, 0, len(tokens)*2+1)

	for _, token := range tokens {
		pattern := escapeILIKEPattern(token)
		whereParts = append(whereParts, expr+` ILIKE ? ESCAPE '\'`)
		args = append(args, pattern)
	}
	for _, token := range tokens {
		pattern := escapeILIKEPattern(token)
		scoreParts = append(scoreParts, `CASE WHEN `+expr+` ILIKE ? ESCAPE '\' THEN 1 ELSE 0 END`)
		args = append(args, pattern)
	}
	args = append(args, limit)

	querySQL := fmt.Sprintf(`
SELECT m.id, m.sha256, m.phash, m.file_name, m.ocr_words, m.emotion_words, m.scene_words, m.visual_words
FROM meme m
WHERE %s
ORDER BY (%s) DESC, m.id DESC
LIMIT ?`, strings.Join(whereParts, " OR "), strings.Join(scoreParts, " + "))

	var memes []model.Meme
	if err := s.db.WithContext(ctx).Raw(querySQL, args...).Scan(&memes).Error; err != nil {
		return nil, err
	}
	return memes, nil
}

func (s *Store) RandomMemes(ctx context.Context, limit int) ([]model.Meme, error) {
	if limit <= 0 {
		return nil, nil
	}
	const querySQL = `
SELECT id, sha256, phash, file_name, ocr_words, emotion_words, scene_words, visual_words
FROM meme
WHERE file_name <> ''
ORDER BY RANDOM()
LIMIT ?`

	var memes []model.Meme
	if err := s.db.WithContext(ctx).Raw(querySQL, limit).Scan(&memes).Error; err != nil {
		return nil, err
	}
	return memes, nil
}

func (s *Store) IsHashWhitelisted(ctx context.Context, imageHash string) (bool, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&model.ImgWhitelist{}).Where("image_hash = ?", imageHash).Count(&count).Error
	return count > 0, err
}

func (s *Store) AddWhitelistHash(ctx context.Context, imageHash string) error {
	if imageHash == "" {
		return nil
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model.ImgWhitelist{
		ImageHash: imageHash,
	}).Error
}

func (s *Store) RecentMessages(ctx context.Context, groupID string, limit int) ([]StoredMessage, error) {
	if limit <= 0 {
		return nil, nil
	}
	var rows []StoredMessage
	err := s.db.WithContext(ctx).
		Table(`message AS m`).
		Select(`m.message_id, m.time, COALESCE(m.sender_id, '') AS sender_id, COALESCE(u.nickname, '') AS nickname, COALESCE(m.card, '') AS card, COALESCE(m.text, '') AS text, COALESCE(m.reply_id, '') AS reply_id, COALESCE(m.raw_message, '') AS raw_message, COALESCE(m.raw_json::text, '') AS raw_json`).
		Joins(`LEFT JOIN "user" u ON m.sender_id = u.user_id`).
		Where("m.group_id = ?", groupID).
		Order("m.time DESC").
		Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	reverseStoredMessages(rows)
	return rows, nil
}

func (s *Store) RecentMessageImages(ctx context.Context, groupID string, limit int) ([]model.Image, error) {
	if limit <= 0 {
		return nil, nil
	}

	var rows []model.Image
	recentMessageIDs := s.db.WithContext(ctx).
		Table(`message AS recent_m`).
		Select(`recent_m.message_id`).
		Where("recent_m.group_id = ?", groupID).
		Order("recent_m.time DESC").
		Limit(limit)

	err := s.db.WithContext(ctx).
		Table(`image AS i`).
		Select(`i.id, i.message_id, i.image_hash, i.url`).
		Joins(`JOIN message m ON i.message_id = m.message_id`).
		Where("i.message_id IN (?)", recentMessageIDs).
		Order("m.time ASC, i.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) MessageImagesByMessageID(ctx context.Context, groupID string, messageID string) ([]model.Image, error) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return nil, nil
	}

	var rows []model.Image
	query := s.db.WithContext(ctx).
		Table(`image AS i`).
		Select(`i.id, i.message_id, i.image_hash, i.url`).
		Joins(`JOIN message m ON i.message_id = m.message_id`).
		Where("i.message_id = ?", messageID)
	if strings.TrimSpace(groupID) != "" {
		query = query.Where("m.group_id = ?", groupID)
	}
	err := query.Order("i.id ASC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) MemesByMessageID(ctx context.Context, groupID string, messageID string) ([]model.Meme, error) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return nil, nil
	}

	var rows []model.Meme
	query := s.db.WithContext(ctx).
		Table(`message AS m`).
		Select(`me.id, me.sha256, me.phash, me.file_name, me.ocr_words, me.emotion_words, me.scene_words, me.visual_words`).
		Joins(`JOIN image i ON i.message_id = m.message_id`).
		Joins(`JOIN meme me ON me.phash = i.image_hash`).
		Where("m.message_id = ? AND me.file_name <> ''", messageID)
	if strings.TrimSpace(groupID) != "" {
		query = query.Where("m.group_id = ?", groupID)
	}
	if err := query.Order("i.id ASC, me.id ASC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	return dedupeMemesByID(rows), nil
}

func (s *Store) RecentMessageMemes(ctx context.Context, groupID string, limit int) ([]model.Meme, error) {
	return s.RecentAndReplyMessageMemes(ctx, groupID, limit, "")
}

func (s *Store) RecentAndReplyMessageMemes(ctx context.Context, groupID string, limit int, replyMessageID string) ([]model.Meme, error) {
	replyMessageID = strings.TrimSpace(replyMessageID)
	if limit <= 0 && replyMessageID == "" {
		return nil, nil
	}
	if limit <= 0 {
		return s.MemesByMessageID(ctx, groupID, replyMessageID)
	}

	recentMessageIDs := s.db.WithContext(ctx).
		Table(`message AS recent_m`).
		Select(`recent_m.message_id`).
		Where("recent_m.group_id = ?", groupID).
		Order("recent_m.time DESC").
		Limit(limit)

	query := s.db.WithContext(ctx).
		Table(`image AS i`).
		Select(`me.id, me.sha256, me.phash, me.file_name, me.ocr_words, me.emotion_words, me.scene_words, me.visual_words`).
		Joins(`JOIN message m ON i.message_id = m.message_id`).
		Joins(`JOIN meme me ON me.phash = i.image_hash`).
		Where("m.group_id = ? AND me.file_name <> ''", groupID)
	if replyMessageID != "" {
		query = query.Where("(i.message_id IN (?) OR i.message_id = ?)", recentMessageIDs, replyMessageID)
	} else {
		query = query.Where("i.message_id IN (?)", recentMessageIDs)
	}

	var rows []model.Meme
	if err := query.Order("m.time ASC, i.id ASC, me.id ASC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	return dedupeMemesByID(rows), nil
}

func dedupeMemesByID(rows []model.Meme) []model.Meme {
	if len(rows) <= 1 {
		return rows
	}
	seen := make(map[int64]struct{}, len(rows))
	deduped := make([]model.Meme, 0, len(rows))
	for _, row := range rows {
		if _, exists := seen[row.ID]; exists {
			continue
		}
		seen[row.ID] = struct{}{}
		deduped = append(deduped, row)
	}
	return deduped
}

func (s *Store) RecentMessageAndImages(ctx context.Context, groupID string, limit int) ([]MessageWithImages, error) {
	if limit <= 0 {
		return nil, nil
	}
	messages, err := s.RecentMessages(ctx, groupID, limit)
	if err != nil {
		return nil, err
	}
	return s.attachImagesToMessages(ctx, messages)
}

func (s *Store) MessageAndImagesSince(ctx context.Context, groupID string, start time.Time) ([]MessageWithImages, error) {
	messages, err := s.MessagesSince(ctx, groupID, start)
	if err != nil {
		return nil, err
	}
	return s.attachImagesToMessages(ctx, messages)
}

func (s *Store) attachImagesToMessages(ctx context.Context, messages []StoredMessage) ([]MessageWithImages, error) {
	if len(messages) == 0 {
		return nil, nil
	}

	messageIDs := make([]string, 0, len(messages))
	rowsByID := make(map[string]*MessageWithImages, len(messages))
	result := make([]MessageWithImages, 0, len(messages))
	for _, message := range messages {
		row := MessageWithImages{Message: message}
		result = append(result, row)
		rowsByID[message.MessageID] = &result[len(result)-1]
		messageIDs = append(messageIDs, message.MessageID)
	}

	var images []StoredImage
	err := s.db.WithContext(ctx).
		Table(`image AS i`).
		Select(`i.id, i.message_id, i.image_hash, COALESCE(i.url, '') AS url, m.time, COALESCE(m.sender_id, '') AS sender_id, COALESCE(u.nickname, '') AS nickname, COALESCE(m.card, '') AS card`).
		Joins(`JOIN message m ON i.message_id = m.message_id`).
		Joins(`LEFT JOIN "user" u ON m.sender_id = u.user_id`).
		Where("i.message_id IN ?", messageIDs).
		Order("m.time ASC, i.id ASC").
		Scan(&images).Error
	if err != nil {
		return nil, err
	}
	for _, image := range images {
		row := rowsByID[image.MessageID]
		if row == nil {
			continue
		}
		row.Images = append(row.Images, image)
	}
	return result, nil
}

func (s *Store) RecentFaceIDRows(ctx context.Context, groupID string, limit int) ([]GetFaceIDMessageRow, error) {
	if limit <= 0 {
		return nil, nil
	}

	type recentMessageRow struct {
		MessageID string `gorm:"column:message_id"`
		RawJSON   string `gorm:"column:raw_json"`
	}
	var recentMessages []recentMessageRow
	if err := s.db.WithContext(ctx).Raw(`
		SELECT
			recent.message_id,
			CASE
				WHEN recent.raw_json IS NOT NULL
				 AND jsonb_typeof(recent.raw_json::jsonb) = 'array'
				 AND recent.raw_json::jsonb @> '[{"type":"face"}]'::jsonb
				THEN recent.raw_json::text
				ELSE ''
			END AS raw_json
		FROM (
			SELECT m.message_id, m."time", m.raw_json
			FROM message AS m
			WHERE m.group_id = ?
			ORDER BY m."time" DESC
			LIMIT ?
		) AS recent
		ORDER BY recent."time" ASC
	`, groupID, limit).Scan(&recentMessages).Error; err != nil {
		return nil, err
	}
	if len(recentMessages) == 0 {
		return nil, nil
	}

	result := make([]GetFaceIDMessageRow, 0, len(recentMessages))
	rowByMessageID := make(map[string]*GetFaceIDMessageRow, len(recentMessages))
	for _, recent := range recentMessages {
		row := GetFaceIDMessageRow{MessageID: recent.MessageID}
		if faceIDs, err := uface.ExtractFaceIDsFromRawJSON(recent.RawJSON); err == nil {
			row.SegmentFaceIDs = faceIDs
			uslice.SortIntStrings(row.SegmentFaceIDs)
		}
		result = append(result, row)
		rowByMessageID[recent.MessageID] = &result[len(result)-1]
	}

	type emojiLikeFaceIDRow struct {
		MessageID string `gorm:"column:message_id"`
		FaceID    string `gorm:"column:face_id"`
	}
	var likeRows []emojiLikeFaceIDRow
	if err := s.db.WithContext(ctx).Raw(`
		SELECT recent.message_id, el.face_id
		FROM emoji_like AS el
		INNER JOIN (
			SELECT m.message_id, m."time"
			FROM message AS m
			WHERE m.group_id = ?
			ORDER BY m."time" DESC
			LIMIT ?
		) AS recent ON recent.message_id = el.message_id
		ORDER BY
			recent."time" ASC,
			CASE WHEN el.face_id ~ '^\d+$' THEN el.face_id::bigint END ASC NULLS LAST,
			el.face_id ASC
	`, groupID, limit).Scan(&likeRows).Error; err != nil {
		return nil, err
	}
	for _, likeRow := range likeRows {
		row := rowByMessageID[likeRow.MessageID]
		if row == nil {
			continue
		}
		row.EmojiLikeFaceIDs = append(row.EmojiLikeFaceIDs, likeRow.FaceID)
	}
	for i := range result {
		uslice.SortIntStrings(result[i].EmojiLikeFaceIDs)
	}
	return result, nil
}

func (s *Store) AllFaceIDs(ctx context.Context) ([]string, error) {
	var allFaceIDs []string
	if err := s.db.WithContext(ctx).Raw(`SELECT face_id FROM face`).Scan(&allFaceIDs).Error; err != nil {
		return nil, err
	}
	uslice.SortIntStrings(allFaceIDs)

	return allFaceIDs, nil
}

func (s *Store) AllFaces(ctx context.Context) ([]model.Face, error) {
	var faces []model.Face
	if err := s.db.WithContext(ctx).Model(&model.Face{}).Find(&faces).Error; err != nil {
		return nil, err
	}
	if len(faces) == 0 {
		return faces, nil
	}
	faceMap := make(map[string]model.Face, len(faces))
	ids := make([]string, 0, len(faces))
	for _, item := range faces {
		faceMap[item.FaceID] = item
		ids = append(ids, item.FaceID)
	}
	uslice.SortIntStrings(ids)
	sorted := make([]model.Face, 0, len(ids))
	for _, id := range ids {
		sorted = append(sorted, faceMap[id])
	}
	return sorted, nil
}

func (s *Store) FacesByIDs(ctx context.Context, faceIDs []string) (map[string]model.Face, error) {
	result := make(map[string]model.Face, len(faceIDs))
	if len(faceIDs) == 0 {
		return result, nil
	}
	var faces []model.Face
	if err := s.db.WithContext(ctx).Model(&model.Face{}).Where("face_id IN ?", faceIDs).Find(&faces).Error; err != nil {
		return nil, err
	}
	for _, item := range faces {
		result[item.FaceID] = item
	}
	return result, nil
}

func (s *Store) FaceTagsByIDs(ctx context.Context, faceIDs []string) (map[string]string, error) {
	result := make(map[string]string, len(faceIDs))
	if len(faceIDs) == 0 {
		return result, nil
	}
	var faces []model.Face
	if err := s.db.WithContext(ctx).Model(&model.Face{}).Where("face_id IN ?", faceIDs).Find(&faces).Error; err != nil {
		return nil, err
	}
	for _, item := range faces {
		if item.Tags != nil && strings.TrimSpace(*item.Tags) != "" {
			result[item.FaceID] = strings.TrimSpace(*item.Tags)
		}
	}
	return result, nil
}

func (s *Store) AppendFaceTags(ctx context.Context, faceID string, newTags []string) (string, bool, error) {
	var face model.Face
	tx := s.db.WithContext(ctx).Model(&model.Face{}).Where("face_id = ?", faceID).Limit(1).Find(&face)
	if tx.Error != nil {
		return "", false, tx.Error
	}
	if tx.RowsAffected == 0 {
		return "", false, nil
	}

	merged := make([]string, 0)
	seen := make(map[string]struct{})
	appendClean := func(raw string) {
		for _, token := range strings.Fields(raw) {
			if token == "" {
				continue
			}
			if _, exists := seen[token]; exists {
				continue
			}
			seen[token] = struct{}{}
			merged = append(merged, token)
		}
	}

	if face.Tags != nil {
		appendClean(*face.Tags)
	}
	for _, tag := range newTags {
		appendClean(tag)
	}

	updated := strings.Join(merged, " ")
	if err := s.db.WithContext(ctx).Model(&model.Face{}).Where("face_id = ?", faceID).Update("tags", updated).Error; err != nil {
		return "", false, err
	}
	return updated, true, nil
}

func (s *Store) ClearFaceTags(ctx context.Context, faceID string) (string, bool, error) {
	var face model.Face
	tx := s.db.WithContext(ctx).Model(&model.Face{}).Where("face_id = ?", faceID).Limit(1).Find(&face)
	if tx.Error != nil {
		return "", false, tx.Error
	}
	if tx.RowsAffected == 0 {
		return "", false, nil
	}
	oldTags := ""
	if face.Tags != nil {
		oldTags = strings.TrimSpace(*face.Tags)
	}
	if err := s.db.WithContext(ctx).Model(&model.Face{}).Where("face_id = ?", faceID).Update("tags", "").Error; err != nil {
		return "", false, err
	}
	return oldTags, true, nil
}

func (s *Store) SearchFacesByKeywords(ctx context.Context, keywords []string, limit int) ([]model.Face, error) {
	if limit <= 0 {
		return nil, nil
	}
	tokens := dedupeNonEmptyTokens(keywords)
	if len(tokens) == 0 {
		return nil, nil
	}

	const expr = `(COALESCE(f.tags, '') || ' ' || COALESCE(f.describe, '') || ' ' || COALESCE(f.emoji_char, ''))`
	whereParts := make([]string, 0, len(tokens))
	scoreParts := make([]string, 0, len(tokens))
	args := make([]any, 0, len(tokens)*2+1)

	for _, token := range tokens {
		pattern := escapeILIKEPattern(token)
		whereParts = append(whereParts, expr+` ILIKE ? ESCAPE '\'`)
		args = append(args, pattern)
	}
	for _, token := range tokens {
		pattern := escapeILIKEPattern(token)
		scoreParts = append(scoreParts, `CASE WHEN `+expr+` ILIKE ? ESCAPE '\' THEN 1 ELSE 0 END`)
		args = append(args, pattern)
	}
	args = append(args, limit)

	querySQL := fmt.Sprintf(`
SELECT f.face_id, f.tags, f.describe, f.emoji_char
FROM face f
WHERE %s
ORDER BY (%s) DESC, f.face_id ASC
LIMIT ?`, strings.Join(whereParts, " OR "), strings.Join(scoreParts, " + "))

	var faces []model.Face
	if err := s.db.WithContext(ctx).Raw(querySQL, args...).Scan(&faces).Error; err != nil {
		return nil, err
	}
	return faces, nil
}

func (s *Store) RandomFaces(ctx context.Context, limit int) ([]model.Face, error) {
	if limit <= 0 {
		return nil, nil
	}
	const querySQL = `
SELECT face_id, tags
FROM face
ORDER BY RANDOM()
LIMIT ?`

	var faces []model.Face
	if err := s.db.WithContext(ctx).Raw(querySQL, limit).Scan(&faces).Error; err != nil {
		return nil, err
	}
	return faces, nil
}

func (s *Store) MessagesSince(ctx context.Context, groupID string, start time.Time) ([]StoredMessage, error) {
	var rows []StoredMessage
	err := s.db.WithContext(ctx).
		Table(`message AS m`).
		Select(`m.message_id, m.time, COALESCE(m.sender_id, '') AS sender_id, COALESCE(u.nickname, '') AS nickname, COALESCE(m.card, '') AS card, COALESCE(m.text, '') AS text, COALESCE(m.reply_id, '') AS reply_id, COALESCE(m.raw_message, '') AS raw_message, COALESCE(m.raw_json::text, '') AS raw_json`).
		Joins(`LEFT JOIN "user" u ON m.sender_id = u.user_id`).
		Where("m.group_id = ? AND m.time >= ?", groupID, start).
		Order("m.time ASC").
		Scan(&rows).Error
	return rows, err
}

func (s *Store) GroupImageCandidates(ctx context.Context, groupID string, excludeImageID int32, excludeMessageID string) ([]StoredImage, error) {
	var rows []StoredImage
	err := s.db.WithContext(ctx).
		Table(`image AS i`).
		Select(`i.id, i.message_id, i.image_hash, i.url, m.time, COALESCE(m.sender_id, '') AS sender_id, COALESCE(u.nickname, '') AS nickname, COALESCE(m.card, '') AS card`).
		Joins(`JOIN message m ON i.message_id = m.message_id`).
		Joins(`LEFT JOIN "user" u ON m.sender_id = u.user_id`).
		Where("m.group_id = ? AND i.id <> ? AND i.message_id <> ?", groupID, excludeImageID, excludeMessageID).
		Scan(&rows).Error
	return rows, err
}

func (s *Store) ReportStats(ctx context.Context, groupID string, start time.Time, limit int) (*ReportStats, error) {
	var total int64
	if err := s.db.WithContext(ctx).Model(&model.Message{}).Where("group_id = ? AND time >= ?", groupID, start).Count(&total).Error; err != nil {
		return nil, err
	}

	var group model.Group
	if err := s.db.WithContext(ctx).First(&group, "group_id = ?", groupID).Error; err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}

	var days []ReportDay
	if err := s.db.WithContext(ctx).
		Table("message").
		Select(`DATE(time - interval '5 hours') AS date, COUNT(*) AS count`).
		Where("group_id = ? AND time >= ?", groupID, start).
		Group(`DATE(time - interval '5 hours')`).
		Order("count DESC").
		Limit(limit).
		Scan(&days).Error; err != nil {
		return nil, err
	}

	var rawNight []nightRow
	if err := s.db.WithContext(ctx).Raw(`
		SELECT ranked.time, ranked.card, ranked.sender_id, COALESCE(u.nickname, '') AS nickname
		FROM (
			SELECT m.time,
			       m.card,
			       m.sender_id,
			       ROW_NUMBER() OVER (PARTITION BY DATE(m.time - interval '5 hours') ORDER BY m.time DESC) AS rn
			FROM message m
			WHERE m.group_id = ? AND m.time >= ?
		) ranked
		LEFT JOIN "user" u ON ranked.sender_id = u.user_id
		WHERE ranked.rn = 1
	`, groupID, start).Scan(&rawNight).Error; err != nil {
		return nil, err
	}

	nightRank := rankNightRows(rawNight, limit)

	var atted []ReportAtUser
	if err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(u.nickname, '') AS nickname, u.user_id, COUNT(a.id) AS count
		FROM at_user a
		JOIN message m ON a.message_id = m.message_id
		JOIN "user" u ON a.user_id = u.user_id
		WHERE m.group_id = ? AND m.time >= ?
		GROUP BY u.user_id, u.nickname
		ORDER BY count DESC
		LIMIT ?
	`, groupID, start, limit).Scan(&atted).Error; err != nil {
		return nil, err
	}

	var topFaces []ReportFace
	if err := s.db.WithContext(ctx).Raw(`
		SELECT ranked.face_id, COALESCE(f.emoji_char, '') AS emoji_char, ranked.count
		FROM (
			SELECT face_id, COUNT(*) AS count
			FROM (
				SELECT btrim(seg->'data'->>'id') AS face_id
				FROM message m
				CROSS JOIN LATERAL jsonb_array_elements(
					CASE
						WHEN m.raw_json IS NOT NULL AND jsonb_typeof(m.raw_json::jsonb) = 'array'
						THEN m.raw_json::jsonb
						ELSE '[]'::jsonb
					END
				) AS seg
				WHERE m.group_id = ? AND m.time >= ?
				  AND m.raw_json IS NOT NULL
				  AND jsonb_typeof(m.raw_json::jsonb) = 'array'
				  AND m.raw_json::jsonb @> '[{"type":"face"}]'::jsonb
				  AND seg->>'type' = 'face'
				  AND COALESCE(btrim(seg->'data'->>'id'), '') <> ''
				UNION ALL
				SELECT btrim(el.face_id) AS face_id
				FROM emoji_like el
				JOIN message m ON el.message_id = m.message_id
				WHERE m.group_id = ? AND m.time >= ?
				  AND COALESCE(btrim(el.face_id), '') <> ''
			) combined
			GROUP BY face_id
			ORDER BY count DESC,
				CASE WHEN face_id ~ '^\d+$' THEN face_id::bigint END ASC NULLS LAST,
				face_id ASC
			LIMIT ?
		) ranked
		LEFT JOIN face f ON f.face_id = ranked.face_id
		ORDER BY ranked.count DESC,
			CASE WHEN ranked.face_id ~ '^\d+$' THEN ranked.face_id::bigint END ASC NULLS LAST,
			ranked.face_id ASC
	`, groupID, start, groupID, start, limit).Scan(&topFaces).Error; err != nil {
		return nil, err
	}

	var nailongUsers []ReportNailongUser
	if err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(u.nickname, '') AS nickname, m.sender_id AS user_id, COUNT(el.id) AS count
		FROM emoji_like el
		JOIN message m ON el.message_id = m.message_id
		LEFT JOIN "user" u ON m.sender_id = u.user_id
		WHERE m.group_id = ? AND m.time >= ?
		  AND el.face_id = '38'
		  AND m.sender_id IS NOT NULL AND m.sender_id <> ''
		GROUP BY m.sender_id, u.nickname
		ORDER BY count DESC, m.sender_id ASC
	`, groupID, start).Scan(&nailongUsers).Error; err != nil {
		return nil, err
	}

	var nailongFinders []ReportNailongUser
	if err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(u.nickname, '') AS nickname, el.user_id AS user_id, COUNT(el.id) AS count
		FROM emoji_like el
		JOIN message m ON el.message_id = m.message_id
		LEFT JOIN "user" u ON el.user_id = u.user_id
		WHERE m.group_id = ? AND m.time >= ?
		  AND el.face_id = '38'
		  AND el.user_id IS NOT NULL AND el.user_id <> ''
		GROUP BY el.user_id, u.nickname
		ORDER BY count DESC, el.user_id ASC
	`, groupID, start).Scan(&nailongFinders).Error; err != nil {
		return nil, err
	}

	var topSenders []ReportUserCount
	if err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(u.nickname, '') AS nickname, m.sender_id AS user_id, COUNT(*) AS count
		FROM message m
		LEFT JOIN "user" u ON m.sender_id = u.user_id
		WHERE m.group_id = ? AND m.time >= ?
		  AND m.sender_id IS NOT NULL AND m.sender_id <> ''
		GROUP BY m.sender_id, u.nickname
		ORDER BY count DESC, m.sender_id ASC
		LIMIT ?
	`, groupID, start, limit).Scan(&topSenders).Error; err != nil {
		return nil, err
	}

	var topActiveDaysUsers []ReportUserCount
	if err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(u.nickname, '') AS nickname, m.sender_id AS user_id, COUNT(DISTINCT DATE(m.time - interval '5 hours')) AS count
		FROM message m
		LEFT JOIN "user" u ON m.sender_id = u.user_id
		WHERE m.group_id = ? AND m.time >= ?
		  AND m.sender_id IS NOT NULL AND m.sender_id <> ''
		GROUP BY m.sender_id, u.nickname
		ORDER BY count DESC, m.sender_id ASC
		LIMIT ?
	`, groupID, start, limit).Scan(&topActiveDaysUsers).Error; err != nil {
		return nil, err
	}

	var topImageSenders []ReportUserCount
	if err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(u.nickname, '') AS nickname, m.sender_id AS user_id, COUNT(i.id) AS count
		FROM image i
		JOIN message m ON i.message_id = m.message_id
		LEFT JOIN "user" u ON m.sender_id = u.user_id
		WHERE m.group_id = ? AND m.time >= ?
		  AND m.sender_id IS NOT NULL AND m.sender_id <> ''
		GROUP BY m.sender_id, u.nickname
		ORDER BY count DESC, m.sender_id ASC
		LIMIT ?
	`, groupID, start, limit).Scan(&topImageSenders).Error; err != nil {
		return nil, err
	}

	var topEmojiLikers []ReportUserCount
	if err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(u.nickname, '') AS nickname, el.user_id AS user_id, COUNT(el.id) AS count
		FROM emoji_like el
		JOIN message m ON el.message_id = m.message_id
		LEFT JOIN "user" u ON el.user_id = u.user_id
		WHERE m.group_id = ? AND m.time >= ?
		  AND el.user_id IS NOT NULL AND el.user_id <> ''
		GROUP BY el.user_id, u.nickname
		ORDER BY count DESC, el.user_id ASC
		LIMIT ?
	`, groupID, start, limit).Scan(&topEmojiLikers).Error; err != nil {
		return nil, err
	}

	var topEmojiLikedUsers []ReportUserCount
	if err := s.db.WithContext(ctx).Raw(`
		SELECT COALESCE(u.nickname, '') AS nickname, m.sender_id AS user_id, COUNT(el.id) AS count
		FROM emoji_like el
		JOIN message m ON el.message_id = m.message_id
		LEFT JOIN "user" u ON m.sender_id = u.user_id
		WHERE m.group_id = ? AND m.time >= ?
		  AND m.sender_id IS NOT NULL AND m.sender_id <> ''
		GROUP BY m.sender_id, u.nickname
		ORDER BY count DESC, m.sender_id ASC
		LIMIT ?
	`, groupID, start, limit).Scan(&topEmojiLikedUsers).Error; err != nil {
		return nil, err
	}

	var dupImages []ReportDuplicateImage
	if err := s.db.WithContext(ctx).Raw(`
		SELECT
			ranked.image_hash,
			ranked.count,
			first_msg.time AS first_sent_at,
			COALESCE(NULLIF(first_msg.card, ''), NULLIF(u.nickname, ''), COALESCE(first_msg.sender_id, '')) AS sender_name
		FROM (
			SELECT i.image_hash, COUNT(*) AS count, MIN(m.time) AS first_time
			FROM image i
			JOIN message m ON i.message_id = m.message_id
			WHERE m.group_id = ? AND m.time >= ?
			  AND i.image_hash IS NOT NULL AND i.image_hash <> ''
			  AND NOT EXISTS (
				  SELECT 1 FROM img_whitelist w WHERE w.image_hash = i.image_hash
			  )
			GROUP BY i.image_hash
			HAVING COUNT(*) > 1
			ORDER BY count DESC, first_time ASC
			LIMIT 1
		) ranked
		JOIN LATERAL (
			SELECT m.time, m.card, m.sender_id
			FROM image i
			JOIN message m ON i.message_id = m.message_id
			WHERE m.group_id = ? AND m.time >= ?
			  AND i.image_hash = ranked.image_hash
			ORDER BY m.time ASC, i.id ASC
			LIMIT 1
		) first_msg ON TRUE
		LEFT JOIN "user" u ON first_msg.sender_id = u.user_id
	`, groupID, start, groupID, start).Scan(&dupImages).Error; err != nil {
		return nil, err
	}
	var topDuplicateImage *ReportDuplicateImage
	if len(dupImages) > 0 {
		topDuplicateImage = &dupImages[0]
	}

	return &ReportStats{
		GroupName:          group.GroupName,
		MessageCount:       total,
		TopChattedDates:    days,
		LatestChatted:      nightRank,
		TopAttedUsers:      atted,
		TopSenders:         topSenders,
		TopActiveDaysUsers: topActiveDaysUsers,
		TopImageSenders:    topImageSenders,
		TopEmojiLikers:     topEmojiLikers,
		TopEmojiLikedUsers: topEmojiLikedUsers,
		TopDuplicateImage:  topDuplicateImage,
		TopFaces:           topFaces,
		TopNailongUsers:    nailongUsers,
		TopNailongFinders:  nailongFinders,
		StartDate:          start,
		EndDate:            time.Now(),
	}, nil
}

type StoredMessage struct {
	MessageID  string    `gorm:"column:message_id"`
	Time       time.Time `gorm:"column:time"`
	SenderID   string    `gorm:"column:sender_id"`
	Nickname   string    `gorm:"column:nickname"`
	Card       string    `gorm:"column:card"`
	Text       string    `gorm:"column:text"`
	ReplyID    string    `gorm:"column:reply_id"`
	RawMessage string    `gorm:"column:raw_message"`
	RawJSON    string    `gorm:"column:raw_json"`
}

func (m StoredMessage) Format() string {
	name := m.Card
	if name == "" {
		name = m.Nickname
	}
	if name == "" {
		name = "Unknown User"
	}
	return fmt.Sprintf("[%s,消息%s] %s (qq号%s): %s", utime.FormatDisplayTime(m.Time), m.MessageID, name, m.SenderID, m.Text)
}

type StoredImage struct {
	ID        int32     `gorm:"column:id"`
	MessageID string    `gorm:"column:message_id"`
	ImageHash string    `gorm:"column:image_hash"`
	URL       *string   `gorm:"column:url"`
	Time      time.Time `gorm:"column:time"`
	SenderID  string    `gorm:"column:sender_id"`
	Nickname  string    `gorm:"column:nickname"`
	Card      string    `gorm:"column:card"`
}

type MessageWithImages struct {
	Message StoredMessage
	Images  []StoredImage
}

type ReportStats struct {
	GroupName          string
	MessageCount       int64
	TopChattedDates    []ReportDay
	LatestChatted      []ReportNight
	TopAttedUsers      []ReportAtUser
	TopSenders         []ReportUserCount
	TopActiveDaysUsers []ReportUserCount
	TopImageSenders    []ReportUserCount
	TopEmojiLikers     []ReportUserCount
	TopEmojiLikedUsers []ReportUserCount
	TopDuplicateImage  *ReportDuplicateImage
	TopFaces           []ReportFace
	TopNailongUsers    []ReportNailongUser
	TopNailongFinders  []ReportNailongUser
	StartDate          time.Time
	EndDate            time.Time
}

type ReportDay struct {
	Date  time.Time `gorm:"column:date"`
	Count int64     `gorm:"column:count"`
}

type ReportNight struct {
	FullTime string
	Sender   string
}

type ReportAtUser struct {
	Nickname string `gorm:"column:nickname"`
	UserID   string `gorm:"column:user_id"`
	Count    int64  `gorm:"column:count"`
}

type ReportFace struct {
	FaceID    string `gorm:"column:face_id"`
	EmojiChar string `gorm:"column:emoji_char"`
	Count     int64  `gorm:"column:count"`
}

type ReportNailongUser struct {
	Nickname string `gorm:"column:nickname"`
	UserID   string `gorm:"column:user_id"`
	Count    int64  `gorm:"column:count"`
}

type ReportUserCount struct {
	Nickname string `gorm:"column:nickname"`
	UserID   string `gorm:"column:user_id"`
	Count    int64  `gorm:"column:count"`
}

type ReportDuplicateImage struct {
	ImageHash   string    `gorm:"column:image_hash"`
	Count       int64     `gorm:"column:count"`
	FirstSentAt time.Time `gorm:"column:first_sent_at"`
	SenderName  string    `gorm:"column:sender_name"`
}

type nightRow struct {
	Time     time.Time `gorm:"column:time"`
	Card     string    `gorm:"column:card"`
	SenderID string    `gorm:"column:sender_id"`
	Nickname string    `gorm:"column:nickname"`
}

func nullableString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func reverseStoredMessages(items []StoredMessage) {
	for left, right := 0, len(items)-1; left < right; left, right = left+1, right-1 {
		items[left], items[right] = items[right], items[left]
	}
}

func rankNightRows(rows []nightRow, limit int) []ReportNight {
	type rankedNight struct {
		row        nightRow
		offsetTime time.Duration
	}

	ranked := make([]rankedNight, 0, len(rows))
	for _, row := range rows {
		offset := row.Time.Add(-5 * time.Hour)
		offsetTime := time.Duration(offset.Hour())*time.Hour + time.Duration(offset.Minute())*time.Minute + time.Duration(offset.Second())*time.Second
		ranked = append(ranked, rankedNight{row: row, offsetTime: offsetTime})
	}

	sort.Slice(ranked, func(i, j int) bool {
		return ranked[i].offsetTime > ranked[j].offsetTime
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	result := make([]ReportNight, 0, len(ranked))
	for _, item := range ranked {
		sender := item.row.Card
		if sender == "" {
			sender = item.row.Nickname
		}
		if sender == "" {
			sender = "Unknown"
		}
		result = append(result, ReportNight{
			FullTime: utime.FormatDisplayTime(item.row.Time),
			Sender:   sender,
		})
	}
	return result
}
