package service

import (
	"context"
)

func (s *Service) handleSendAllFaceCommand(ctx context.Context, groupID string) (*OutboundAction, error) {
	faces, err := s.store.AllFaces(ctx)
	if err != nil {
		return nil, err
	}
	if len(faces) == 0 {
		return simpleOutbound(groupID, "暂无系统表情"), nil
	}
	return simpleOutbound(groupID, formatFacesWithTagsCQ(faces)), nil
}
