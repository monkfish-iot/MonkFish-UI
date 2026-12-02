package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"monkfish-ui/internal/frpsclient"
)

// statusCardView 是设备「当前状态」卡片视图：温度/内存/磁盘/负载/客户端/运行时长。
// 温度与容量来自 frps_helper 最后上报快照（additional_data），负载/运行时长为 UBUS 实时值。
type statusCardView struct {
	HasData     bool
	Online      bool
	CPUTemp     string // 已格式化数值，空串表示无数据
	MemText     string // 已用 / 总量
	MemUsedPct  int
	DiskText    string
	DiskUsedPct int
	Loads       string // 1/5/15 分钟
	Clients     string // 无线接入客户端数（离线/未知为 —）
	Uptime      string
	ReportedAt  string
}

// snapshotData additional_data 的数值字段（容量单位 KB）。
type snapshotData struct {
	CPUTemp    float64 `json:"cpu_temp"`
	MemTotal   float64 `json:"mem_total"`
	MemFree    float64 `json:"mem_free"`
	DiskTotal  float64 `json:"disk_total"`
	DiskFree   float64 `json:"disk_free"`
	NetRxBytes float64 `json:"net_rx_bytes"`
	NetTxBytes float64 `json:"net_tx_bytes"`
	ReportedAt string  `json:"reported_at"`
}

// buildStatusCard 组合最后上报快照（容量/温度）与 UBUS 实时信息（负载/运行时长/客户端数）。
// info 为 nil 表示设备离线或未取到实时信息；clientCount < 0 表示未知。
func buildStatusCard(dev *frpsclient.Device, info map[string]any, clientCount int) *statusCardView {
	v := &statusCardView{Online: dev != nil && dev.Status == "online"}

	var snap snapshotData
	if dev != nil && len(dev.AdditionalData) > 0 {
		_ = json.Unmarshal(dev.AdditionalData, &snap)
	}

	memTotal, memFree := snap.MemTotal, snap.MemFree
	if memTotal <= 0 && info != nil {
		// 快照缺失时回退 UBUS system.info.memory（字节 → KB）
		if m, ok := info["memory"].(map[string]any); ok {
			if t, ok := numToFloat(m["total"]); ok && t > 0 {
				memTotal = t / 1024
				if f, ok := numToFloat(m["free"]); ok {
					memFree = f / 1024
				}
			}
		}
	}
	var memUsedKB, diskUsedKB uint64
	if memTotal > 0 {
		memUsedKB = uint64(math.Max(0, memTotal-memFree))
		v.MemText = fmt.Sprintf("%s / %s", fmtKB(memUsedKB), fmtKB(uint64(memTotal)))
		v.MemUsedPct = usedPct(memUsedKB, uint64(memTotal))
	}
	if snap.DiskTotal > 0 {
		diskUsedKB = uint64(math.Max(0, snap.DiskTotal-snap.DiskFree))
		v.DiskText = fmt.Sprintf("%s / %s", fmtKB(diskUsedKB), fmtKB(uint64(snap.DiskTotal)))
		v.DiskUsedPct = usedPct(diskUsedKB, uint64(snap.DiskTotal))
	}

	if snap.CPUTemp > 0 {
		v.CPUTemp = fmt.Sprintf("%.1f", snap.CPUTemp)
	}

	if info != nil {
		if load, ok := info["load"].([]any); ok && len(load) >= 3 {
			parts := make([]string, 3)
			for i := 0; i < 3; i++ {
				if f, ok := numToFloat(load[i]); ok {
					parts[i] = fmt.Sprintf("%.2f", f/65536.0)
				} else {
					parts[i] = "?"
				}
			}
			v.Loads = parts[0] + " / " + parts[1] + " / " + parts[2]
		}
		if up, ok := numToFloat(info["uptime"]); ok {
			v.Uptime = fmtUptime(int64(up))
		}
	}

	if clientCount >= 0 {
		v.Clients = fmt.Sprintf("%d", clientCount)
	}
	if snap.ReportedAt != "" {
		if t, err := time.Parse(time.RFC3339, snap.ReportedAt); err == nil {
			v.ReportedAt = t.Local().Format("2006-01-02 15:04:05")
		} else {
			v.ReportedAt = snap.ReportedAt
		}
	}

	v.HasData = v.CPUTemp != "" || v.MemText != "" || v.DiskText != "" ||
		v.Loads != "" || v.Uptime != "" || snap.ReportedAt != ""
	return v
}

// usedPct 计算使用百分比（四舍五入并夹取 0-100）。
func usedPct(used, total uint64) int {
	if total == 0 {
		return 0
	}
	p := int(math.Round(float64(used) * 100 / float64(total)))
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// fetchStatusInfo 拉取 system.info（负载/运行时长/内存）与无线客户端数，供当前状态卡片使用。
// 客户端数取不到时返回 -1（页面显示 —），不影响 system.info 的结果。
func (a *App) fetchStatusInfo(ctx context.Context, sessionID string) (map[string]any, int, error) {
	var info map[string]any
	if err := a.Ubus.CallInto(ctx, sessionID, "system", "info", &info, map[string]any{}); err != nil {
		return nil, -1, err
	}
	count := -1
	if clients, err := fetchClients(ctx, a, sessionID); err == nil {
		count = len(clients)
	}
	return info, count, nil
}

// handleDeviceMetricsAPI 代理查询设备历史指标（浏览器只访问 MonkFish-UI，由后端转发北向）。
func (a *App) handleDeviceMetricsAPI(c *gin.Context) {
	deviceID := c.Param("id")
	rng := c.DefaultQuery("range", "24h")
	m, err := a.Frps.GetDeviceMetrics(c.Request.Context(), deviceID, rng)
	if err != nil {
		a.Log.Warn("device metrics failed", "device_id", deviceID, "range", rng, "err", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "获取历史指标失败"})
		return
	}
	c.JSON(http.StatusOK, m)
}
