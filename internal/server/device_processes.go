package server

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"monkfish-ui/internal/lucirpc"
)

// processRowLimit 单次展示的进程/服务条数上限，避免极端情况下页面过大。
const processRowLimit = 500

// processRow 是「系统进程」TAB 的表格行。
// process 数据源（mk.procs / luci-rpc）填充 PID/PPID/User/State/Mem/Command；
// service 数据源（procd service list）填充 Service/Instance/Running/Respawn。
type processRow struct {
	PID      int
	PPID     int
	User     string
	State    string
	Mem      string
	Command  string
	Service  string
	Instance string
	Running  bool
	Respawn  string
}

// serviceInstanceRaw 对应 procd service list 响应中的单个实例。
type serviceInstanceRaw struct {
	Running bool     `json:"running"`
	PID     int      `json:"pid"`
	Command []string `json:"command"`
	Respawn *struct {
		Threshold int `json:"threshold"`
		Timeout   int `json:"timeout"`
		Retry     int `json:"retry"`
	} `json:"respawn"`
}

// serviceListRaw 对应 ubus service list 的顶层响应：服务名 → 实例集合。
type serviceListRaw map[string]struct {
	Instances map[string]serviceInstanceRaw `json:"instances"`
}

// fetchProcesses 按优先级拉取设备进程/服务列表：
//  1. mk.procs list（AP 固件自定义对象，完整进程列表，含 PID）
//  2. luci-rpc getProcessList（标准 OpenWrt + LuCI）
//  3. service list（procd 系统服务，仅包含 procd 托管的服务）
//
// 返回 rows、数据源标识（mk.procs / luci-rpc / service）与页面提示文案。
// 隧道不可达时返回 lucirpc.ErrUnreachable，由调用方统一提示。
func fetchProcesses(ctx context.Context, a *App, sessionID string) ([]processRow, string, string, error) {
	// 1. mk.procs
	var procs struct {
		Total     int    `json:"total"`
		Truncated bool   `json:"truncated"`
		Error     string `json:"error"`
		Processes []struct {
			PID   int    `json:"pid"`
			PPID  int    `json:"ppid"`
			User  string `json:"user"`
			State string `json:"state"`
			VszKB int64  `json:"vsz_kb"`
			RssKB int64  `json:"rss_kb"`
			Cmd   string `json:"cmd"`
		} `json:"processes"`
	}
	mkErr := a.Ubus.CallInto(ctx, sessionID, "mk.procs", "list", &procs, map[string]any{})
	if mkErr == nil && procs.Error != "" {
		mkErr = fmt.Errorf("mk.procs: %s", procs.Error)
	}
	if mkErr == nil {
		rows := make([]processRow, 0, len(procs.Processes))
		for _, p := range procs.Processes {
			rows = append(rows, processRow{
				PID:     p.PID,
				PPID:    p.PPID,
				User:    p.User,
				State:   p.State,
				Mem:     fmt.Sprintf("%d / %d KB", p.VszKB, p.RssKB),
				Command: p.Cmd,
			})
			if len(rows) >= processRowLimit {
				break
			}
		}
		note := fmt.Sprintf("数据源：mk.procs（完整进程列表，共 %d 个）", procs.Total)
		if procs.Truncated {
			note += "，已截断"
		}
		return rows, "mk.procs", note, nil
	}
	if errors.Is(mkErr, lucirpc.ErrUnreachable) {
		return nil, "", "", mkErr
	}

	// 2. luci-rpc（标准 OpenWrt 带 LuCI 时可用）
	var luci struct {
		Processes [][]any `json:"processes"`
	}
	luciErr := a.Ubus.CallInto(ctx, sessionID, "luci-rpc", "getProcessList", &luci, map[string]any{})
	if luciErr == nil && len(luci.Processes) > 0 {
		rows := parseLuciProcesses(luci.Processes)
		if len(rows) > 0 {
			return rows, "luci-rpc",
				fmt.Sprintf("数据源：luci-rpc（共 %d 个进程）", len(rows)), nil
		}
	}
	if errors.Is(luciErr, lucirpc.ErrUnreachable) {
		return nil, "", "", luciErr
	}

	// 3. procd service list（当前 MonkFish 固件可用）
	var services serviceListRaw
	svcErr := a.Ubus.CallInto(ctx, sessionID, "service", "list", &services, map[string]any{})
	if svcErr != nil {
		if errors.Is(svcErr, lucirpc.ErrUnreachable) {
			return nil, "", "", svcErr
		}
		return nil, "", "", fmt.Errorf("mk.procs、luci-rpc、service 均不可用：%w", svcErr)
	}

	rows := parseServiceList(services)
	return rows, "service",
		fmt.Sprintf("数据源：procd service list（系统服务视图，共 %d 项；固件升级后可显示完整进程列表）", len(rows)), nil
}

// parseLuciProcesses 解析 luci-rpc getProcessList 的数组行：
// [pid, user, vsz, stat, command]。
func parseLuciProcesses(raw [][]any) []processRow {
	rows := make([]processRow, 0, len(raw))
	for _, item := range raw {
		if len(item) < 5 {
			continue
		}
		cmd, _ := item[4].(string)
		rows = append(rows, processRow{
			PID:     anyInt(item[0]),
			User:    anyStr(item[1]),
			State:   anyStr(item[3]),
			Mem:     fmt.Sprintf("VSZ %d", anyInt(item[2])),
			Command: truncateText(cmd, 300),
		})
		if len(rows) >= processRowLimit {
			break
		}
	}
	return rows
}

// parseServiceList 把 procd service list 响应展开为服务行（服务名 → 实例）。
// 未运行的实例保留展示（PID 为 0），便于发现已配置但停止的服务。
func parseServiceList(services serviceListRaw) []processRow {
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)

	rows := make([]processRow, 0, len(names))
	for _, name := range names {
		instances := services[name].Instances
		if len(instances) == 0 {
			rows = append(rows, processRow{Service: name})
			continue
		}
		instNames := make([]string, 0, len(instances))
		for inst := range instances {
			instNames = append(instNames, inst)
		}
		sort.Strings(instNames)
		for _, inst := range instNames {
			it := instances[inst]
			row := processRow{
				Service:  name,
				Instance: inst,
				PID:      it.PID,
				Running:  it.Running,
				Command:  truncateText(strings.Join(it.Command, " "), 300),
			}
			if it.Respawn != nil {
				row.Respawn = fmt.Sprintf("%ds / %ds / %d 次",
					it.Respawn.Threshold, it.Respawn.Timeout, it.Respawn.Retry)
			}
			rows = append(rows, row)
			if len(rows) >= processRowLimit {
				return rows
			}
		}
	}
	return rows
}

func anyInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	}
	return 0
}

func anyStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
