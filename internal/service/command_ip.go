package service

import (
	"context"
	"encoding/json"
	"fmt"
)

type ipStatus struct {
	IP         string `json:"ip"`
	SecondsAgo int    `json:"seconds_ago"`
}

func (s *Service) handleIPCommand(ctx context.Context, groupID string) (*OutboundAction, error) {
	data, err := s.httpClient.DownloadBytes(ctx, s.cfg.IPURL)
	if err != nil {
		return simpleOutbound(groupID, fmt.Sprintf("获取IP失败：%v", err)), nil
	}
	var status ipStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return simpleOutbound(groupID, fmt.Sprintf("解析IP失败：%v", err)), nil
	}
	return simpleOutbound(groupID, fmt.Sprintf("IP：%s\n上次刷新：%d秒前", status.IP, status.SecondsAgo)), nil
}
