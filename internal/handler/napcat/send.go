package napcathandler

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	napcatproto "njk_go/internal/napcat"
	"njk_go/internal/service"
	"njk_go/internal/util/uimage"
	"njk_go/internal/util/urand"
)

func (h *Handler) multiSendGroupImages(ctx context.Context, conn outboundWriter, action service.OutboundAction, segmentType napcatproto.SegmentType) error {
	segments := []napcatproto.MessageSegment{}
	sentURLs := make([]string, 0, len(action.ImageURLs))
	pendingImages := make([]service.PendingImage, 0, len(action.ImageURLs))
	cqParts := make([]string, 0, len(action.ImageURLs))
	for idx, imgURL := range action.ImageURLs {
		url := strings.TrimSpace(imgURL)
		if url == "" {
			continue
		}
		sentURLs = append(sentURLs, url)
		data := napcatproto.MessageSegmentData{File: url}
		if segmentType == napcatproto.SegmentTypeFile {
			data.Name = h.fileSegmentName(ctx, idx, url)
		} else {
			phash := ""
			if idx < len(action.ImagePHashes) {
				phash = action.ImagePHashes[idx]
			}
			pendingImages = append(pendingImages, service.PendingImage{URL: url, PHash: phash})
			cqParts = append(cqParts, fmt.Sprintf("[CQ:image,file=%s]", url))
		}
		segments = append(segments, napcatproto.MessageSegment{
			Type: segmentType,
			Data: data,
		})
	}
	if len(segments) == 0 {
		return nil
	}
	req := napcatproto.SendGroupMsgRequest{
		Action: "send_group_msg",
		Params: napcatproto.SendGroupMsgParams{
			GroupID: napcatproto.ID(action.GroupID),
			Message: napcatproto.NewSegmentMessage(segments...),
		},
	}
	shouldSave := action.ShouldSave && segmentType == napcatproto.SegmentTypeImage
	echo := h.service.RegisterPendingWithImages(ctx, action.GroupID, strings.Join(cqParts, ""), pendingImages, time.Now(), shouldSave)
	req.Echo = echo
	data, err := json.Marshal(req)
	if err != nil {
		h.service.CancelPending(ctx, echo)
		return err
	}
	if err := conn.WriteText(data); err != nil {
		h.service.CancelPending(ctx, echo)
		return err
	}
	log.Printf("【发送群图片】echo=%s group=%s should_save=%t img_url=%s", req.Echo, action.GroupID, shouldSave, strings.Join(sentURLs, ","))
	return nil
}

func (h *Handler) multiSendSegments(ctx context.Context, conn outboundWriter, groupID string, segments []napcatproto.MessageSegment) error {
	if len(segments) == 0 {
		return nil
	}
	req := napcatproto.SendGroupMsgRequest{
		Action: "send_group_msg",
		Params: napcatproto.SendGroupMsgParams{
			GroupID: napcatproto.ID(groupID),
			Message: napcatproto.NewSegmentMessage(segments...),
		},
	}
	req.Echo = service.NewActionEcho()
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if err := conn.WriteText(data); err != nil {
		return err
	}
	log.Printf("【发送群消息段】echo=%s group=%s should_save=%t segment_count=%d", req.Echo, groupID, false, len(segments))
	return nil
}

func (h *Handler) sendGroupRawSegments(conn outboundWriter, groupID string, segments []json.RawMessage) error {
	req := napcatproto.ActionRequest[struct {
		GroupID napcatproto.ID    `json:"group_id"`
		Message []json.RawMessage `json:"message"`
	}]{
		Action: "send_group_msg",
		Params: struct {
			GroupID napcatproto.ID    `json:"group_id"`
			Message []json.RawMessage `json:"message"`
		}{
			GroupID: napcatproto.ID(groupID),
			Message: segments,
		},
	}
	req.Echo = service.NewActionEcho()
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if err := conn.WriteText(data); err != nil {
		return err
	}
	log.Printf("【发送JSON消息段】echo=%s group=%s should_save=false segment_count=%d", req.Echo, groupID, len(segments))
	return nil
}

func (h *Handler) setMsgEmojiLike(ctx context.Context, conn outboundWriter, messageID string, emojiID string) error {
	if err := urand.SleepMillis(ctx, 1000, 2000); err != nil {
		return err
	}

	req := napcatproto.SetMsgEmojiLikeRequest{
		Action: "set_msg_emoji_like",
		Params: napcatproto.SetMsgEmojiLikeParams{
			MessageID: napcatproto.ID(messageID),
			EmojiID:   emojiID,
		},
	}
	req.Echo = service.NewActionEcho()
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if err := conn.WriteText(data); err != nil {
		return err
	}
	log.Printf("【发送表情回复】echo=%s message_id=%s emoji_id=%s", req.Echo, messageID, emojiID)
	return nil
}

func (h *Handler) fileSegmentName(ctx context.Context, index int, sourceURL string) string {
	data, err := h.service.DownloadImageBytes(ctx, sourceURL)
	if err != nil {
		log.Printf("【识别文件类型失败】url=%s err=%v", sourceURL, err)
		return uimage.FallbackFileSegmentName(index, sourceURL)
	}
	return uimage.FileSegmentNameFromData(index, sourceURL, data)
}
