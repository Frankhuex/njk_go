package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

const (
	serverStatusTimeout  = 3 * time.Second
	serverCPUSampleDelay = 500 * time.Millisecond
	serverTopProcessNum  = 10
)

type serverProcessUsage struct {
	Name       string
	Count      int
	MemPercent float64
}

type serverStatus struct {
	CPUPercent   float64
	MemPercent   float64
	DiskPercent  float64
	TopProcesses []serverProcessUsage
}

var serverStatusCollector = collectServerStatus

func (s *Service) handleServerCommand(ctx context.Context, groupID string) (*OutboundAction, error) {
	status, err := serverStatusCollector(ctx)
	if err != nil {
		return simpleOutbound(groupID, fmt.Sprintf("获取服务器状态失败：%v", err)), nil
	}
	return simpleOutbound(groupID, formatServerStatus(status)), nil
}

func collectServerStatus(ctx context.Context) (serverStatus, error) {
	queryCtx, cancel := context.WithTimeout(ctx, serverStatusTimeout)
	defer cancel()

	cpuPercents, err := cpu.PercentWithContext(queryCtx, serverCPUSampleDelay, false)
	if err != nil {
		return serverStatus{}, fmt.Errorf("读取CPU占用失败: %w", err)
	}
	cpuPercent := 0.0
	if len(cpuPercents) > 0 {
		cpuPercent = cpuPercents[0]
	}

	vmStat, err := mem.VirtualMemoryWithContext(queryCtx)
	if err != nil {
		return serverStatus{}, fmt.Errorf("读取内存占用失败: %w", err)
	}

	diskStat, err := disk.UsageWithContext(queryCtx, "/")
	if err != nil {
		return serverStatus{}, fmt.Errorf("读取磁盘占用失败: %w", err)
	}

	procs, err := process.ProcessesWithContext(queryCtx)
	if err != nil {
		return serverStatus{}, fmt.Errorf("读取进程列表失败: %w", err)
	}

	samples := make([]serverProcessUsage, 0, len(procs))
	for _, p := range procs {
		name, err := p.NameWithContext(queryCtx)
		if err != nil {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		memPercent, err := p.MemoryPercentWithContext(queryCtx)
		if err != nil {
			continue
		}
		samples = append(samples, serverProcessUsage{
			Name:       name,
			Count:      1,
			MemPercent: float64(memPercent),
		})
	}

	return serverStatus{
		CPUPercent:   cpuPercent,
		MemPercent:   vmStat.UsedPercent,
		DiskPercent:  diskStat.UsedPercent,
		TopProcesses: aggregateTopProcesses(samples, serverTopProcessNum),
	}, nil
}

func aggregateTopProcesses(samples []serverProcessUsage, limit int) []serverProcessUsage {
	if limit <= 0 || len(samples) == 0 {
		return nil
	}

	merged := make(map[string]*serverProcessUsage, len(samples))
	for _, sample := range samples {
		name := strings.TrimSpace(sample.Name)
		if name == "" {
			continue
		}
		count := sample.Count
		if count <= 0 {
			count = 1
		}
		item, ok := merged[name]
		if !ok {
			merged[name] = &serverProcessUsage{
				Name:       name,
				Count:      count,
				MemPercent: sample.MemPercent,
			}
			continue
		}
		item.Count += count
		item.MemPercent += sample.MemPercent
	}

	result := make([]serverProcessUsage, 0, len(merged))
	for _, item := range merged {
		result = append(result, *item)
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].MemPercent != result[j].MemPercent {
			return result[i].MemPercent > result[j].MemPercent
		}
		return result[i].Name < result[j].Name
	})

	if len(result) > limit {
		result = result[:limit]
	}
	return result
}

func formatServerStatus(status serverStatus) string {
	var b strings.Builder
	fmt.Fprintf(&b, "服务器状态\n")
	fmt.Fprintf(&b, "CPU占用率：%.1f%%\n", status.CPUPercent)
	fmt.Fprintf(&b, "内存占用率：%.1f%%\n", status.MemPercent)
	fmt.Fprintf(&b, "磁盘占用率：%.1f%%\n", status.DiskPercent)
	fmt.Fprintf(&b, "\n内存占用前十进程：")

	if len(status.TopProcesses) == 0 {
		b.WriteString("\n无")
		return b.String()
	}

	for i, proc := range status.TopProcesses {
		label := proc.Name
		if proc.Count > 1 {
			label = fmt.Sprintf("%s (%d)", proc.Name, proc.Count)
		}
		fmt.Fprintf(&b, "\n%d. %s  %.1f%%", i+1, label, proc.MemPercent)
	}
	return b.String()
}
