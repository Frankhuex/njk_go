package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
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
	dockerInspectTimeout = 500 * time.Millisecond
	serverTopProcessNum  = 10
)

var dockerContainerIDPattern = regexp.MustCompile(`(?:docker[-/]|containerd[-/]|podman[-/])([0-9a-f]{12,64})`)

type serverProcessUsage struct {
	Name       string
	Count      int
	MemPercent float64
	MemBytes   uint64
}

type serverStatus struct {
	CPUPercent   float64
	MemPercent   float64
	MemUsed      uint64
	MemTotal     uint64
	DiskPercent  float64
	DiskUsed     uint64
	DiskTotal    uint64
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

	containerNames := loadDockerContainerNames(queryCtx)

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
		var memBytes uint64
		if memInfo, err := p.MemoryInfoWithContext(queryCtx); err == nil && memInfo != nil {
			memBytes = memInfo.RSS
		}

		cmdline, _ := p.CmdlineSliceWithContext(queryCtx)
		containerLabel := ""
		if cid := detectDockerContainerID(p.Pid); cid != "" {
			if cname, ok := containerNames[cid]; ok && cname != "" {
				containerLabel = cname
			} else if len(cid) > 12 {
				containerLabel = cid[:12]
			} else {
				containerLabel = cid
			}
		}

		label := resolveProcessLabel(name, cmdline, containerLabel)
		samples = append(samples, serverProcessUsage{
			Name:       label,
			Count:      1,
			MemPercent: float64(memPercent),
			MemBytes:   memBytes,
		})
	}

	return serverStatus{
		CPUPercent:   cpuPercent,
		MemPercent:   vmStat.UsedPercent,
		MemUsed:      vmStat.Used,
		MemTotal:     vmStat.Total,
		DiskPercent:  diskStat.UsedPercent,
		DiskUsed:     diskStat.Used,
		DiskTotal:    diskStat.Total,
		TopProcesses: aggregateTopProcesses(samples, serverTopProcessNum),
	}, nil
}

func loadDockerContainerNames(ctx context.Context) map[string]string {
	if runtime.GOOS != "linux" {
		return nil
	}
	cmdCtx, cancel := context.WithTimeout(ctx, dockerInspectTimeout)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, "docker", "ps", "--no-trunc", "--format", "{{.ID}}\t{{.Names}}").Output()
	if err != nil {
		return nil
	}
	return parseDockerPSOutput(string(out))
}

func parseDockerPSOutput(output string) map[string]string {
	names := make(map[string]string)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		id := strings.TrimSpace(parts[0])
		name := strings.TrimSpace(parts[1])
		if id == "" || name == "" {
			continue
		}
		names[id] = name
		if len(id) > 12 {
			names[id[:12]] = name
		}
	}
	return names
}

func detectDockerContainerID(pid int32) string {
	if runtime.GOOS != "linux" || pid <= 0 {
		return ""
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return ""
	}
	return parseContainerIDFromCgroup(string(data))
}

func parseContainerIDFromCgroup(content string) string {
	matches := dockerContainerIDPattern.FindStringSubmatch(content)
	if len(matches) < 2 {
		return ""
	}
	return matches[1]
}

func resolveProcessLabel(name string, cmdline []string, containerName string) string {
	base := strings.TrimSpace(name)
	if base == "" {
		return ""
	}

	detail := extractProcessDetail(base, cmdline)
	label := base
	if detail != "" {
		label = fmt.Sprintf("%s:%s", base, detail)
	}
	if containerName != "" {
		label = fmt.Sprintf("%s [%s]", label, containerName)
	}
	return label
}

func extractProcessDetail(name string, cmdline []string) string {
	if len(cmdline) < 2 {
		return ""
	}
	lower := strings.ToLower(name)
	switch {
	case lower == "java":
		return extractJavaTarget(cmdline[1:])
	case lower == "node" || lower == "nodejs" || strings.HasPrefix(lower, "python") || lower == "php" || lower == "ruby":
		return extractScriptTarget(cmdline[1:])
	default:
		return ""
	}
}

func extractJavaTarget(args []string) string {
	skipNext := false
	for i, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if arg == "-jar" && i+1 < len(args) {
			return filepath.Base(args[i+1])
		}
		if arg == "-cp" || arg == "-classpath" || arg == "-p" || arg == "--module-path" || arg == "-m" || arg == "--module" {
			skipNext = true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if strings.HasSuffix(strings.ToLower(arg), ".jar") {
			return filepath.Base(arg)
		}
		// Main class name, e.g. org.apache.catalina.startup.Bootstrap -> Bootstrap
		if idx := strings.LastIndex(arg, "."); idx >= 0 && idx+1 < len(arg) {
			return arg[idx+1:]
		}
		return arg
	}
	return ""
}

func extractScriptTarget(args []string) string {
	skipNext := false
	for i, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if arg == "-m" && i+1 < len(args) {
			return args[i+1]
		}
		if arg == "-c" || arg == "-e" || arg == "--eval" {
			return ""
		}
		if arg == "-r" || arg == "--require" {
			skipNext = true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		return filepath.Base(arg)
	}
	return ""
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
				MemBytes:   sample.MemBytes,
			}
			continue
		}
		item.Count += count
		item.MemPercent += sample.MemPercent
		item.MemBytes += sample.MemBytes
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
	if status.MemTotal > 0 {
		fmt.Fprintf(&b, "内存占用率：%.1f%% (%s / %s)\n", status.MemPercent, formatBytes(status.MemUsed), formatBytes(status.MemTotal))
	} else {
		fmt.Fprintf(&b, "内存占用率：%.1f%%\n", status.MemPercent)
	}
	if status.DiskTotal > 0 {
		fmt.Fprintf(&b, "磁盘占用率：%.1f%% (%s / %s)\n", status.DiskPercent, formatBytes(status.DiskUsed), formatBytes(status.DiskTotal))
	} else {
		fmt.Fprintf(&b, "磁盘占用率：%.1f%%\n", status.DiskPercent)
	}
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
		if proc.MemBytes > 0 {
			fmt.Fprintf(&b, "\n%d. %s  %.1f%% (%s)", i+1, label, proc.MemPercent, formatBytes(proc.MemBytes))
		} else {
			fmt.Fprintf(&b, "\n%d. %s  %.1f%%", i+1, label, proc.MemPercent)
		}
	}
	return b.String()
}

func formatBytes(bytes uint64) string {
	const unit = 1024.0
	val := float64(bytes)
	units := []string{"B", "K", "M", "G", "T"}
	idx := 0
	for val >= unit && idx < len(units)-1 {
		val /= unit
		idx++
	}
	if idx == 0 {
		return fmt.Sprintf("%dB", bytes)
	}
	return fmt.Sprintf("%.1f%s", val, units[idx])
}
