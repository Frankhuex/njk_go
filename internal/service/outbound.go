package service

import (
	"encoding/json"
	"fmt"
	"time"

	"njk_go/internal/napcat"
)

type PendingImage struct {
	URL   string
	PHash string
}

type OutboundAction struct {
	GroupID            string
	Message            string
	PreserveText       bool
	Segments           []napcat.MessageSegment
	RawJSONSegments    []json.RawMessage
	ImageURLs          []string
	ImagePHashes       []string
	ImageSegmentType   napcat.SegmentType
	ShouldSave         bool
	EmojiLikeMessageID string
	EmojiLikeIDs       []string
}

type njkHistoryAnchor struct {
	AnchorTime time.Time
	LastUsedAt time.Time
}

func (s *Service) setNJKAnchor(groupID string, anchorTime time.Time, usedAt time.Time) {
	s.njkAnchorMu.Lock()
	defer s.njkAnchorMu.Unlock()
	if s.njkAnchors == nil {
		s.njkAnchors = map[string]njkHistoryAnchor{}
	}
	s.njkAnchors[groupID] = njkHistoryAnchor{
		AnchorTime: anchorTime,
		LastUsedAt: usedAt,
	}
}

func (s *Service) getNJKAnchor(groupID string) (njkHistoryAnchor, bool) {
	s.njkAnchorMu.Lock()
	defer s.njkAnchorMu.Unlock()
	if s.njkAnchors == nil {
		return njkHistoryAnchor{}, false
	}
	anchor, ok := s.njkAnchors[groupID]
	return anchor, ok
}

func (s *Service) setLastAI(groupID string, at time.Time) {
	s.lastAIMu.Lock()
	defer s.lastAIMu.Unlock()
	s.lastAI[groupID] = at
}

func (s *Service) getLastAI(groupID string) (time.Time, bool) {
	s.lastAIMu.Lock()
	defer s.lastAIMu.Unlock()
	at, ok := s.lastAI[groupID]
	return at, ok
}

func (s *Service) aiCommand(key commandKey) (compiledCommand, error) {
	command := s.commandByKey(key)
	if command == nil {
		return compiledCommand{}, fmt.Errorf("%s command not configured", key)
	}
	return command.Command, nil
}

func simpleOutbound(groupID string, message string) *OutboundAction {
	return &OutboundAction{GroupID: groupID, Message: message, ShouldSave: false}
}

func imageOutbound(groupID string, imageURLs []string) *OutboundAction {
	return &OutboundAction{GroupID: groupID, ImageURLs: imageURLs, ImageSegmentType: napcat.SegmentTypeImage, ShouldSave: false}
}

func savedImageOutbound(groupID string, imageURLs []string, imagePHashes []string) *OutboundAction {
	return &OutboundAction{
		GroupID:          groupID,
		ImageURLs:        imageURLs,
		ImagePHashes:     imagePHashes,
		ImageSegmentType: napcat.SegmentTypeImage,
		ShouldSave:       true,
	}
}

func fileOutbound(groupID string, imageURLs []string) *OutboundAction {
	return &OutboundAction{GroupID: groupID, ImageURLs: imageURLs, ImageSegmentType: napcat.SegmentTypeFile, ShouldSave: false}
}

func segmentsOutbound(groupID string, segments []napcat.MessageSegment) *OutboundAction {
	return &OutboundAction{GroupID: groupID, Segments: segments, ShouldSave: false}
}

func insufficientHistory(groupID string) *OutboundAction {
	return simpleOutbound(groupID, "历史消息不足")
}

func savedReplyOutbound(groupID string, replyMessageID string, message string) *OutboundAction {
	return &OutboundAction{
		GroupID:    groupID,
		Message:    fmt.Sprintf("[CQ:reply,id=%s]%s", replyMessageID, message),
		ShouldSave: true,
	}
}
