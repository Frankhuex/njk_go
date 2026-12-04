package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"njk_go/internal/config"
)

func TestMatchServerCommandAndAlias(t *testing.T) {
	svc := NewService(config.Config{}, nil, nil, nil, nil, nil)

	for _, input := range []string{".服务器", " .服务器 ", ".内存", " .内存 "} {
		match := svc.MatchCommand(input)
		if match == nil {
			t.Fatalf("expected %q to match commandServer, got nil", input)
		}
		if match.Command.Key != commandServer {
			t.Fatalf("expected %q to match %q, got %q", input, commandServer, match.Command.Key)
		}
	}

	for _, input := range []string{".服务器 1", ".内存 2", "服务器"} {
		match := svc.MatchCommand(input)
		if match != nil && match.Command.Key == commandServer {
			t.Fatalf("expected %q not to match commandServer", input)
		}
	}
}

func TestAggregateTopProcesses(t *testing.T) {
	samples := []serverProcessUsage{
		{Name: "postgres", Count: 1, MemPercent: 6.2},
		{Name: "postgres", Count: 1, MemPercent: 4.3},
		{Name: "napcat", Count: 1, MemPercent: 8.1},
		{Name: "njk_go", Count: 1, MemPercent: 3.5},
	}
	for i := 0; i < 10; i++ {
		samples = append(samples, serverProcessUsage{
			Name:       fmt.Sprintf("worker-%02d", i),
			Count:      1,
			MemPercent: float64(i) * 0.2,
		})
	}

	top := aggregateTopProcesses(samples, serverTopProcessNum)
	if len(top) != 10 {
		t.Fatalf("expected 10 processes, got %d", len(top))
	}
	if top[0].Name != "postgres" || top[0].Count != 2 || fmt.Sprintf("%.1f", top[0].MemPercent) != "10.5" {
		t.Fatalf("unexpected top[0]: %+v", top[0])
	}
	if top[1].Name != "napcat" || top[1].Count != 1 {
		t.Fatalf("unexpected top[1]: %+v", top[1])
	}
	if top[2].Name != "njk_go" || top[2].Count != 1 {
		t.Fatalf("unexpected top[2]: %+v", top[2])
	}
}

func TestHandleServerCommand(t *testing.T) {
	origCollector := serverStatusCollector
	t.Cleanup(func() {
		serverStatusCollector = origCollector
	})

	serverStatusCollector = func(ctx context.Context) (serverStatus, error) {
		return serverStatus{
			CPUPercent:  23.44,
			MemPercent:  61.82,
			MemUsed:     10 * 1024 * 1024 * 1024,
			MemTotal:    16 * 1024 * 1024 * 1024,
			DiskPercent: 48.21,
			DiskUsed:    48 * 1024 * 1024 * 1024,
			DiskTotal:   100 * 1024 * 1024 * 1024,
			TopProcesses: []serverProcessUsage{
				{Name: "postgres", Count: 4, MemPercent: 18.5, MemBytes: 3 * 1024 * 1024 * 1024},
				{Name: "njk_go", Count: 1, MemPercent: 6.4, MemBytes: 512 * 1024 * 1024},
			},
		}, nil
	}

	svc := NewService(config.Config{}, nil, nil, nil, nil, nil)
	match := svc.MatchCommand(".内存")
	action, err := svc.ExecuteCommand(context.Background(), CommandContext{GroupID: "12345"}, match)
	if err != nil {
		t.Fatalf("ExecuteCommand returned error: %v", err)
	}
	if action == nil {
		t.Fatalf("expected outbound action, got nil")
	}

	want := strings.Join([]string{
		"服务器状态",
		"CPU占用率：23.4%",
		"内存占用率：61.8% (10.0G / 16.0G)",
		"磁盘占用率：48.2% (48.0G / 100.0G)",
		"",
		"内存占用前十进程：",
		"1. postgres (4)  18.5% (3.0G)",
		"2. njk_go  6.4% (512.0M)",
	}, "\n")
	if action.Message != want {
		t.Fatalf("unexpected output:\ngot:\n%s\nwant:\n%s", action.Message, want)
	}
}

func TestHandleServerCommandError(t *testing.T) {
	origCollector := serverStatusCollector
	t.Cleanup(func() {
		serverStatusCollector = origCollector
	})

	serverStatusCollector = func(ctx context.Context) (serverStatus, error) {
		return serverStatus{}, errors.New("boom")
	}

	svc := NewService(config.Config{}, nil, nil, nil, nil, nil)
	match := svc.MatchCommand(".服务器")
	action, err := svc.ExecuteCommand(context.Background(), CommandContext{GroupID: "12345"}, match)
	if err != nil {
		t.Fatalf("ExecuteCommand returned error: %v", err)
	}
	if action == nil || !strings.Contains(action.Message, "获取服务器状态失败：boom") {
		t.Fatalf("unexpected error output: %+v", action)
	}
}

func TestResolveProcessLabel(t *testing.T) {
	tests := []struct {
		name          string
		procName      string
		cmdline       []string
		containerName string
		want          string
	}{
		{
			name:          "java jar in docker",
			procName:      "java",
			cmdline:       []string{"java", "-Xmx2G", "-jar", "/srv/mc/paper-1.21.jar", "nogui"},
			containerName: "mc-server",
			want:          "java:paper-1.21.jar [mc-server]",
		},
		{
			name:     "java main class",
			procName: "java",
			cmdline:  []string{"java", "-cp", "/app/lib/*", "org.apache.catalina.startup.Bootstrap", "start"},
			want:     "java:Bootstrap",
		},
		{
			name:          "python script",
			procName:      "python3",
			cmdline:       []string{"python3", "-u", "/opt/bot/main.py"},
			containerName: "worker",
			want:          "python3:main.py [worker]",
		},
		{
			name:          "postgres in docker",
			procName:      "postgres",
			cmdline:       []string{"postgres", "-D", "/var/lib/postgresql/data"},
			containerName: "njk-postgres",
			want:          "postgres [njk-postgres]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveProcessLabel(tc.procName, tc.cmdline, tc.containerName)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseContainerIDAndDockerPS(t *testing.T) {
	cgroupV2 := "0::/system.slice/docker-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.scope\n"
	cid := parseContainerIDFromCgroup(cgroupV2)
	wantID := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if cid != wantID {
		t.Fatalf("got container id %q, want %q", cid, wantID)
	}

	names := parseDockerPSOutput(wantID + "\tnapcat\n")
	if names[wantID] != "napcat" || names[wantID[:12]] != "napcat" {
		t.Fatalf("unexpected docker ps map: %+v", names)
	}
}
