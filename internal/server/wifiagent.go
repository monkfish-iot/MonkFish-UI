package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"monkfish-ui/internal/auth"
	"monkfish-ui/internal/frpsclient"
)

// waLevelOf 告警级别 → 三色显示（critical=red / warning=yellow / info=green）。
func waLevelOf(severity string) string {
	switch severity {
	case "critical":
		return "red"
	case "info":
		return "green"
	default:
		return "yellow"
	}
}

// waFilters 是 wifiagent 各标签页共用的过滤参数。
type waFilters struct {
	DeviceID       string
	BatchType      string
	IncludePayload bool
	Window         string
	EventKey       string
	Critical       string
	CommandKind    string
	CommandState   string
	Resolved       string
	AlertState     string
	AlertSeverity  string
}

type waDeviceView struct {
	DeviceID    string
	BootID      string
	LastSeq     uint64
	LastBatchID string
	HealthColor string
	LastSeen    time.Time
	UpdatedAt   time.Time
}

type waBatchView struct {
	ID         uint64
	BatchID    string
	DeviceID   string
	BatchType  string
	SeqFrom    uint64
	SeqTo      uint64
	Size       int
	TSDevice   time.Time
	TSQuality  string
	Payload    string
	ReceivedAt time.Time
}

type waEventView struct {
	DeviceID   string
	BootID     string
	Seq        uint64
	Key        string
	Critical   bool
	Payload    string
	TSDevice   time.Time
	ReceivedAt time.Time
}

type waGapView struct {
	ID         uint64
	DeviceID   string
	BootID     string
	FromSeq    uint64
	ToSeq      uint64
	DetectedAt time.Time
	ResolvedAt *time.Time
}

type waCommandView struct {
	ID         uint64
	DeviceID   string
	Kind       string
	State      string
	IssuedBy   string
	Result     string
	CreatedAt  time.Time
	SentAt     *time.Time
	FinishedAt *time.Time
}

type waConfigView struct {
	TenantOrgID string
	DeviceID    string
	Version     string
	PublishedBy string
	PublishedAt time.Time
	Content     string
}

type waAlertView struct {
	AlertID     string
	RuleID      string
	DeviceID    string
	Severity    string
	Level       string
	MetricID    string
	MetricValue string
	Threshold   string
	State       string
	FiredAt     time.Time
	ResolvedAt  *time.Time
	ResolvedBy  string
	NotifiedAt  *time.Time
	NotifyError string
	Context     string
	// LLM 分析（P2）
	LLMAnalysis string
	LLMStatus   string
	LLMAt       *time.Time
}

// wifiagentPage 是 wifiagent 管理页视图（单页多标签）。
type wifiagentPage struct {
	pageBase
	Tab           string
	Filters       waFilters
	NeedDevice    bool
	DeviceOptions []frpsclient.WADeviceState
	Devices       []waDeviceView
	Batches       []waBatchView
	Events        []waEventView
	Gaps          []waGapView
	Commands      []waCommandView
	Config        *waConfigView
	ConfigContent string
	Alerts        []waAlertView
	Rules         []frpsclient.WAAlertRule
	WebhookResult []string
	Total         int64
	Page          int
	PageSize      int
	TotalPages    int
	Pages         []pageLink
	FlashOK       string
	FlashErr      string
}

func waTimeFromMS(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).Local()
}

func waFiltersFromQuery(c *gin.Context) waFilters {
	return waFilters{
		DeviceID:       c.Query("device_id"),
		BatchType:      c.Query("batch_type"),
		IncludePayload: c.Query("include_payload") == "1",
		Window:         c.DefaultQuery("window", "24h"),
		EventKey:       c.Query("key"),
		Critical:       c.Query("critical"),
		CommandKind:    c.Query("kind"),
		CommandState:   c.Query("state"),
		Resolved:       c.Query("resolved"),
		AlertState:     c.Query("alert_state"),
		AlertSeverity:  c.Query("severity"),
	}
}

// waWindowRange 将时间窗转换为 Unix 秒范围；all 表示不限制。
func waWindowRange(window string) (since, until int64) {
	now := time.Now().Unix()
	switch window {
	case "1h":
		return now - 3600, now
	case "7d":
		return now - 7*86400, now
	case "all":
		return 0, 0
	default: // 24h
		return now - 86400, now
	}
}

func waQueryValues(tab string, f waFilters) url.Values {
	q := url.Values{}
	q.Set("tab", tab)
	if f.DeviceID != "" {
		q.Set("device_id", f.DeviceID)
	}
	if tab == "batches" && f.BatchType != "" {
		q.Set("batch_type", f.BatchType)
	}
	if tab == "batches" && f.IncludePayload {
		q.Set("include_payload", "1")
	}
	if (tab == "batches" || tab == "events") && f.Window != "" {
		q.Set("window", f.Window)
	}
	if tab == "events" {
		if f.EventKey != "" {
			q.Set("key", f.EventKey)
		}
		if f.Critical == "true" || f.Critical == "false" {
			q.Set("critical", f.Critical)
		}
	}
	if tab == "gaps" && (f.Resolved == "true" || f.Resolved == "false") {
		q.Set("resolved", f.Resolved)
	}
	if tab == "commands" {
		if f.CommandKind != "" {
			q.Set("kind", f.CommandKind)
		}
		if f.CommandState != "" {
			q.Set("state", f.CommandState)
		}
	}
	if tab == "alerts" {
		if f.AlertState != "" {
			q.Set("alert_state", f.AlertState)
		}
		if f.AlertSeverity != "" {
			q.Set("severity", f.AlertSeverity)
		}
	}
	return q
}

func waPageLinks(tab string, f waFilters, page, totalPages int) []pageLink {
	q := waQueryValues(tab, f)
	link := func(p int, label string, active, disabled bool) pageLink {
		qq := cloneValues(q)
		qq.Set("page", strconv.Itoa(p))
		return pageLink{Label: label, URL: "/wifiagent?" + qq.Encode(), Active: active, Disabled: disabled}
	}
	out := []pageLink{link(page-1, "上一页", false, page <= 1)}
	start := page - 2
	if start < 1 {
		start = 1
	}
	end := start + 4
	if end > totalPages {
		end = totalPages
	}
	for p := start; p <= end; p++ {
		out = append(out, link(p, strconv.Itoa(p), p == page, false))
	}
	out = append(out, link(page+1, "下一页", false, page >= totalPages))
	return out
}

func cloneValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

// handleWifiagentPage 渲染 wifiagent 管理页（设备状态/批次/事件/缺口/配置/命令）。
func (a *App) handleWifiagentPage(c *gin.Context) {
	ctx := c.Request.Context()
	tab := c.DefaultQuery("tab", "devices")
	switch tab {
	case "devices", "batches", "events", "gaps", "config", "commands", "alerts":
	default:
		tab = "devices"
	}
	page := atoiDefault(c.Query("page"), 1)
	if page < 1 {
		page = 1
	}
	pageSize := atoiDefault(c.Query("page_size"), 20)
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	filters := waFiltersFromQuery(c)
	u, _ := auth.CurrentUser(c)
	pg := wifiagentPage{
		pageBase:   pageBase{ActiveMenu: "wifiagent", CurrentUser: u, Config: a.Cfg},
		Tab:        tab,
		Filters:    filters,
		Page:       page,
		PageSize:   pageSize,
		FlashOK:    c.Query("ok"),
		FlashErr:   c.Query("err"),
		TotalPages: 1,
	}

	// 设备数量可能上千，页面不再预加载设备列表：
	// 设备页只在当前页提供联想候选项；其他标签页通过 /wifiagent/devices/lookup 按需模糊搜索。
	pg.DeviceOptions = nil

	var total int64
	var err error
	switch tab {
	case "devices":
		var res *frpsclient.WAPage[frpsclient.WADeviceState]
		res, err = a.Frps.ListWADevices(ctx, page, pageSize, filters.DeviceID)
		if err == nil && res != nil {
			total = res.Total
			for _, it := range res.Items {
				pg.Devices = append(pg.Devices, waDeviceView{
					DeviceID: it.DeviceID, BootID: it.BootID, LastSeq: it.LastSeq,
					LastBatchID: it.LastBatchID, HealthColor: it.HealthColor,
					LastSeen: it.LastSeen, UpdatedAt: it.UpdatedAt,
				})
			}
			// 仅把当前页设备作为输入联想候选，避免全量加载
			pg.DeviceOptions = res.Items
		}
	case "batches":
		if filters.DeviceID == "" {
			pg.NeedDevice = true
			break
		}
		var res *frpsclient.WAPage[frpsclient.WABatch]
		since, until := waWindowRange(filters.Window)
		res, err = a.Frps.ListWABatches(ctx, page, pageSize, filters.DeviceID, filters.BatchType, filters.IncludePayload, since, until)
		if err == nil && res != nil {
			total = res.Total
			for _, it := range res.Items {
				pg.Batches = append(pg.Batches, waBatchView{
					ID: it.ID, BatchID: it.BatchID, DeviceID: it.DeviceID, BatchType: it.BatchType,
					SeqFrom: it.SeqFrom, SeqTo: it.SeqTo, Size: it.Size,
					TSDevice: waTimeFromMS(it.TSDevice), TSQuality: it.TSQuality,
					Payload: prettyJSON(it.Payload), ReceivedAt: it.ReceivedAt,
				})
			}
		}
	case "events":
		if filters.DeviceID == "" {
			pg.NeedDevice = true
			break
		}
		var res *frpsclient.WAPage[frpsclient.WAEvent]
		since, until := waWindowRange(filters.Window)
		res, err = a.Frps.ListWAEvents(ctx, page, pageSize, filters.DeviceID, filters.EventKey, filters.Critical, since, until)
		if err == nil && res != nil {
			total = res.Total
			for _, it := range res.Items {
				pg.Events = append(pg.Events, waEventView{
					DeviceID: it.DeviceID, BootID: it.BootID, Seq: it.Seq, Key: it.Key,
					Critical: it.Critical, Payload: prettyJSON(it.Payload),
					TSDevice: waTimeFromMS(it.TSDevice), ReceivedAt: it.ReceivedAt,
				})
			}
		}
	case "gaps":
		if filters.DeviceID == "" {
			pg.NeedDevice = true
			break
		}
		var res *frpsclient.WAPage[frpsclient.WAGap]
		res, err = a.Frps.ListWAGaps(ctx, page, pageSize, filters.DeviceID, filters.Resolved)
		if err == nil && res != nil {
			total = res.Total
			for _, it := range res.Items {
				pg.Gaps = append(pg.Gaps, waGapView{
					ID: it.ID, DeviceID: it.DeviceID, BootID: it.BootID, FromSeq: it.FromSeq,
					ToSeq: it.ToSeq, DetectedAt: it.DetectedAt, ResolvedAt: it.ResolvedAt,
				})
			}
		}
	case "config":
		cfg, cerr := a.Frps.GetWAConfig(ctx, "default", filters.DeviceID)
		if cerr == nil && cfg != nil {
			content := prettyJSON(cfg.Content)
			pg.Config = &waConfigView{
				TenantOrgID: cfg.TenantOrgID, DeviceID: cfg.DeviceID, Version: cfg.Version,
				PublishedBy: cfg.PublishedBy, PublishedAt: cfg.PublishedAt, Content: content,
			}
			pg.ConfigContent = content
		}
	case "alerts":
		var res *frpsclient.WAPage[frpsclient.WAAlert]
		res, err = a.Frps.ListWAAlerts(ctx, page, pageSize, filters.DeviceID, filters.AlertState, filters.AlertSeverity)
		if err == nil && res != nil {
			total = res.Total
			for _, it := range res.Items {
				pg.Alerts = append(pg.Alerts, waAlertView{
					AlertID: it.AlertID, RuleID: it.RuleID, DeviceID: it.DeviceID,
					Severity: it.Severity, Level: waLevelOf(it.Severity),
					MetricID:    it.MetricID,
					MetricValue: strconv.FormatFloat(it.MetricValue, 'f', -1, 64),
					Threshold:   fmt.Sprintf("%s %.4g", it.Op, it.Threshold),
					State:       it.State, FiredAt: it.FiredAt,
					ResolvedAt: it.ResolvedAt, ResolvedBy: it.ResolvedBy,
					NotifiedAt: it.NotifiedAt, NotifyError: it.NotifyError,
					Context:     prettyJSON(it.Context),
					LLMAnalysis: it.LLMAnalysis, LLMStatus: it.LLMStatus, LLMAt: it.LLMAnalyzedAt,
				})
			}
		}
		if rules, rerr := a.Frps.ListWARules(ctx); rerr == nil {
			pg.Rules = rules
		}
	case "commands":
		if filters.DeviceID == "" {
			pg.NeedDevice = true
			break
		}
		var res *frpsclient.WAPage[frpsclient.WACommand]
		res, err = a.Frps.ListWACommands(ctx, page, pageSize, filters.DeviceID, filters.CommandKind, filters.CommandState)
		if err == nil && res != nil {
			total = res.Total
			for _, it := range res.Items {
				result := ""
				if len(it.Result) > 0 {
					result = string(it.Result)
				}
				pg.Commands = append(pg.Commands, waCommandView{
					ID: it.ID, DeviceID: it.DeviceID, Kind: it.Kind, State: it.State,
					IssuedBy: it.IssuedBy, Result: result, CreatedAt: it.CreatedAt,
					SentAt: it.SentAt, FinishedAt: it.FinishedAt,
				})
			}
		}
	}
	if err != nil {
		a.Log.Error("wifiagent page query failed", "tab", tab, "err", err)
		pg.FlashErr = "查询失败：" + err.Error()
	}

	pg.Total = total
	pg.TotalPages = int((total + int64(pageSize) - 1) / int64(pageSize))
	if pg.TotalPages < 1 {
		pg.TotalPages = 1
	}
	// 首页设备下拉与分页链接复用当前过滤条件
	pg.Pages = waPageLinks(tab, filters, page, pg.TotalPages)

	c.Status(http.StatusOK)
	if rerr := a.Render.Render(c.Writer, "pages/wifiagent/index", pg); rerr != nil {
		a.Log.Error("render wifiagent page failed", "err", rerr)
	}
}

func prettyJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return string(raw)
	}
	return buf.String()
}

// handleWADeviceLookup 设备 ID 模糊搜索（输入联想），最多返回 20 条，避免全量拉取。
func (a *App) handleWADeviceLookup(c *gin.Context) {
	keyword := strings.TrimSpace(c.Query("q"))
	if len(keyword) < 2 {
		c.JSON(http.StatusOK, []gin.H{})
		return
	}
	items, err := a.Frps.SearchWADevices(c.Request.Context(), keyword, 20)
	if err != nil {
		a.Log.Error("wifiagent device lookup failed", "q", keyword, "err", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "查询设备失败"})
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, it := range items {
		out = append(out, gin.H{
			"device_id": it.DeviceID,
			"last_seen": it.LastSeen.Format("2006-01-02 15:04:05"),
		})
	}
	c.JSON(http.StatusOK, out)
}

func waBack(tab, ok, errMsg string) string {
	v := url.Values{}
	v.Set("tab", tab)
	if ok != "" {
		v.Set("ok", ok)
	}
	if errMsg != "" {
		v.Set("err", errMsg)
	}
	return "/wifiagent?" + v.Encode()
}

func (a *App) currentUsername(c *gin.Context) string {
	if name, ok := auth.CurrentUsername(c); ok {
		return name
	}
	return ""
}

// handleWACommandIssue 下发 scan/probe 命令（POST /wifiagent/commands）。
func (a *App) handleWACommandIssue(c *gin.Context) {
	deviceID := c.PostForm("device_id")
	kind := c.PostForm("kind")
	if deviceID == "" {
		c.Redirect(http.StatusFound, waBack("commands", "", "设备 ID 不能为空"))
		return
	}
	if kind != "scan" && kind != "probe" {
		c.Redirect(http.StatusFound, waBack("commands", "", "命令类型仅支持 scan/probe"))
		return
	}
	ttl := atoiDefault(c.PostForm("ttl_s"), 120)
	if ttl < 10 {
		ttl = 10
	}
	if ttl > 900 {
		ttl = 900
	}
	req := frpsclient.WACommandIssueRequest{
		DeviceID: deviceID, Kind: kind, TTLSeconds: ttl, IssuedBy: a.currentUsername(c),
	}
	if params := c.PostForm("params"); params != "" {
		if !json.Valid([]byte(params)) {
			c.Redirect(http.StatusFound, waBack("commands", "", "params 不是合法 JSON"))
			return
		}
		req.Params = json.RawMessage(params)
	}
	res, err := a.Frps.IssueWACommand(c.Request.Context(), req)
	if err != nil {
		a.Log.Error("issue wifiagent command failed", "device_id", deviceID, "kind", kind, "err", err)
		c.Redirect(http.StatusFound, waBack("commands", "", "下发失败："+err.Error()))
		return
	}
	id := ""
	if v, ok := res["id"]; ok {
		id = " #" + toString(v)
	}
	c.Redirect(http.StatusFound, waBack("commands", "命令"+id+"已下发（"+kind+"）", ""))
}

// handleWAConfigPublish 发布配置（POST /wifiagent/config）。
func (a *App) handleWAConfigPublish(c *gin.Context) {
	content := c.PostForm("content")
	if content == "" || !json.Valid([]byte(content)) {
		c.Redirect(http.StatusFound, waBack("config", "", "配置内容必须是合法 JSON"))
		return
	}
	tenant := c.PostForm("tenant_org_id")
	if tenant == "" {
		tenant = "default"
	}
	req := frpsclient.WAConfigPublishRequest{
		TenantOrgID: tenant,
		DeviceID:    c.PostForm("device_id"),
		PublishedBy: a.currentUsername(c),
		Content:     json.RawMessage(content),
	}
	res, err := a.Frps.PublishWAConfig(c.Request.Context(), req)
	if err != nil {
		a.Log.Error("publish wifiagent config failed", "err", err)
		c.Redirect(http.StatusFound, waBack("config", "", "发布失败："+err.Error()))
		return
	}
	ver := ""
	if v, ok := res["version"]; ok {
		ver = " " + toString(v)
	}
	c.Redirect(http.StatusFound, waBack("config", "配置已发布"+ver, ""))
}

// handleWAGapResolve 将缺口标记为已解决（POST /wifiagent/gaps/resolve）。
func (a *App) handleWAGapResolve(c *gin.Context) {
	id := atoiDefault(c.PostForm("id"), 0)
	if id <= 0 {
		c.Redirect(http.StatusFound, waBack("gaps", "", "缺口 ID 无效"))
		return
	}
	if err := a.Frps.ResolveWAGap(c.Request.Context(), uint64(id)); err != nil {
		a.Log.Error("resolve wifiagent gap failed", "id", id, "err", err)
		c.Redirect(http.StatusFound, waBack("gaps", "", "标记失败："+err.Error()))
		return
	}
	c.Redirect(http.StatusFound, waBack("gaps", "缺口已标记为已解决", ""))
}

// handleWAAlertResolve 标记告警已解决（POST /wifiagent/alerts/resolve）。
func (a *App) handleWAAlertResolve(c *gin.Context) {
	alertID := strings.TrimSpace(c.PostForm("alert_id"))
	if alertID == "" {
		c.Redirect(http.StatusFound, waBack("alerts", "", "告警 ID 无效"))
		return
	}
	if err := a.Frps.ResolveWAAlert(c.Request.Context(), alertID, a.currentUsername(c)); err != nil {
		a.Log.Error("resolve wifiagent alert failed", "alert_id", alertID, "err", err)
		c.Redirect(http.StatusFound, waBack("alerts", "", "标记失败："+err.Error()))
		return
	}
	c.Redirect(http.StatusFound, waBack("alerts", "告警已标记为已解决", ""))
}

// handleWAWebhookTest 发送测试告警到 webhook 渠道（POST /wifiagent/alerts/webhook-test）。
func (a *App) handleWAWebhookTest(c *gin.Context) {
	results, err := a.Frps.TestWAWebhook(c.Request.Context())
	msg := "已发送测试告警"
	if err == nil {
		for _, r := range results {
			if u, ok := r["url"].(string); ok {
				if okB, _ := r["ok"].(bool); okB {
					msg += "；" + u + " 发送成功"
				} else {
					msg += "；" + u + " 发送失败"
				}
			}
		}
		if len(results) == 0 {
			msg += "（服务器未配置 alert_webhooks，仅站内告警中心生效）"
		}
	}
	v := url.Values{}
	v.Set("tab", "alerts")
	if err != nil {
		a.Log.Error("wifiagent webhook test failed", "err", err)
		v.Set("err", "测试发送失败："+err.Error())
	} else {
		v.Set("ok", msg)
	}
	c.Redirect(http.StatusFound, "/wifiagent?"+v.Encode())
}

// handleWARuleUpdate 更新告警规则（POST /wifiagent/rules/update，代理 7443 PUT rules）。
func (a *App) handleWARuleUpdate(c *gin.Context) {
	ruleID := strings.TrimSpace(c.PostForm("rule_id"))
	if ruleID == "" {
		c.Redirect(http.StatusFound, waBack("alerts", "", "规则 ID 无效"))
		return
	}
	req := map[string]any{"rule_id": ruleID}
	if v := strings.TrimSpace(c.PostForm("threshold")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			req["threshold"] = f
		} else {
			c.Redirect(http.StatusFound, waBack("alerts", "", "阈值必须是数字"))
			return
		}
	}
	if v := c.PostForm("op"); v != "" {
		req["op"] = v
	}
	if v := c.PostForm("for_cycles"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 {
			req["for_cycles"] = n
		}
	}
	if v := c.PostForm("severity"); v != "" {
		req["severity"] = v
	}
	if v := c.PostForm("cooldown_sec"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			req["cooldown_sec"] = n
		}
	}
	req["enabled"] = c.PostForm("enabled") == "on"
	if _, err := a.Frps.UpdateWARule(c.Request.Context(), req); err != nil {
		a.Log.Error("update wifiagent rule failed", "rule_id", ruleID, "err", err)
		c.Redirect(http.StatusFound, waBack("alerts", "", "规则更新失败："+err.Error()))
		return
	}
	c.Redirect(http.StatusFound, waBack("alerts", "规则 "+ruleID+" 已更新", ""))
}

// handleWALLMTest 验证 LLM 分析配置连通性（POST /wifiagent/alerts/llm-test）。
func (a *App) handleWALLMTest(c *gin.Context) {
	answer, err := a.Frps.TestWALLM(c.Request.Context())
	v := url.Values{}
	v.Set("tab", "alerts")
	if err != nil {
		a.Log.Error("wifiagent llm test failed", "err", err)
		v.Set("err", "LLM 连通性测试失败："+err.Error())
	} else {
		v.Set("ok", "LLM 连通性正常，示例分析："+truncRunes(answer, 80))
	}
	c.Redirect(http.StatusFound, "/wifiagent?"+v.Encode())
}

// truncRunes 按 rune 截断字符串。
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func toString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatInt(int64(t), 10)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

// waUciState 是设备侧 wifiagent 的 UCI 开关状态。
type waUciState struct {
	Enabled      string // "1"|"0"|""（选项缺失时为空）
	PushEndpoint string
	Running      bool // wifiagent 进程是否在运行（rc list）
	HasConfig    bool // 设备是否存在 wifiagent UCI 配置
}

// waBackTo 返回保留 tab/device_id 的回跳地址（写操作统一 302 回显）。
func waBackTo(tab, deviceID, ok, errMsg string) string {
	v := url.Values{}
	v.Set("tab", tab)
	if deviceID != "" {
		v.Set("device_id", deviceID)
	}
	if ok != "" {
		v.Set("ok", ok)
	}
	if errMsg != "" {
		v.Set("err", errMsg)
	}
	return "/wifiagent?" + v.Encode()
}

// waGetDeviceOnline 取设备并校验在线可下发；不满足时返回回跳错误。
func (a *App) waGetDeviceOnline(c *gin.Context, deviceID string) (*frpsclient.Device, string) {
	dev, err := a.Frps.GetDevice(c.Request.Context(), deviceID)
	if err != nil {
		return nil, "设备不存在：" + deviceID
	}
	if dev.SessionID == "" || dev.Status != "online" {
		return nil, "设备离线，无法下发开关（可稍后重试或上设备本地操作）"
	}
	return dev, ""
}

// waFetchUciState 读取设备 wifiagent UCI 开关状态（uci.get + rc list）。
func (a *App) waFetchUciState(ctx context.Context, sessionID string) (*waUciState, error) {
	st := &waUciState{}
	var resp struct {
		Values map[string]struct {
			Enabled      string `json:"enabled"`
			PushEndpoint string `json:"push_endpoint"`
		} `json:"values"`
	}
	if err := a.Ubus.CallInto(ctx, sessionID, "uci", "get", &resp, map[string]any{"config": "wifiagent"}); err != nil {
		return nil, fmt.Errorf("读取 wifiagent 配置失败（设备可能未安装）： %w", err)
	}
	if sec, ok := resp.Values["settings"]; ok {
		st.HasConfig = true
		st.Enabled = sec.Enabled
		st.PushEndpoint = sec.PushEndpoint
	}
	var rcList map[string]struct {
		Enabled bool `json:"enabled"`
		Running bool `json:"running"`
	}
	if err := a.Ubus.CallInto(ctx, sessionID, "rc", "list", &rcList, map[string]any{"name": "wifiagent"}); err == nil {
		if s, ok := rcList["wifiagent"]; ok {
			st.Running = s.Running
		}
	}
	return st, nil
}

// handleWAUciStatus 查看设备遥测开关状态（GET /wifiagent/uci-status）。
func (a *App) handleWAUciStatus(c *gin.Context) {
	deviceID := strings.TrimSpace(c.Query("device_id"))
	if deviceID == "" {
		c.Redirect(http.StatusFound, waBackTo("config", "", "", "设备 ID 不能为空"))
		return
	}
	dev, errMsg := a.waGetDeviceOnline(c, deviceID)
	if errMsg != "" {
		c.Redirect(http.StatusFound, waBackTo("config", deviceID, "", errMsg))
		return
	}
	st, err := a.waFetchUciState(c.Request.Context(), dev.SessionID)
	if err != nil {
		a.Log.Warn("wifiagent uci status failed", "device_id", deviceID, "err", err)
		c.Redirect(http.StatusFound, waBackTo("config", deviceID, "", err.Error()))
		return
	}
	switch {
	case !st.HasConfig:
		errMsg = "设备存在 wifiagent UCI 配置缺失（未安装或未初始化）"
	case st.Enabled == "1" && st.Running:
		c.Redirect(http.StatusFound, waBackTo("config", deviceID,
			fmt.Sprintf("设备 %s 遥测已启用，进程运行中；上报地址 %s", deviceID, st.PushEndpoint), ""))
		return
	case st.Enabled == "1" && !st.Running:
		errMsg = fmt.Sprintf("设备 %s UCI 已启用但进程未运行；上报地址 %s（可点「启用遥测」重新拉起）", deviceID, st.PushEndpoint)
	default:
		errMsg = fmt.Sprintf("设备 %s 遥测未启用（UCI enabled=%s，进程未运行）；上报地址 %q", deviceID, st.Enabled, st.PushEndpoint)
	}
	c.Redirect(http.StatusFound, waBackTo("config", deviceID, "", errMsg))
}

// handleWAUciSwitch 下发设备遥测 UCI 开关（POST /wifiagent/uci-switch）。
// enable：uci.set enabled=1（push_endpoint 为空时补平台默认值）→ uci.commit → rc init start；
// disable：rc init stop → uci.set enabled=0 → uci.commit。结果经 302 ok=/err= 回显。
func (a *App) handleWAUciSwitch(c *gin.Context) {
	deviceID := strings.TrimSpace(c.PostForm("device_id"))
	action := c.PostForm("action")
	if deviceID == "" {
		c.Redirect(http.StatusFound, waBackTo("config", "", "", "设备 ID 不能为空"))
		return
	}
	if action != "enable" && action != "disable" {
		c.Redirect(http.StatusFound, waBackTo("config", deviceID, "", "无效的开关动作"))
		return
	}
	dev, errMsg := a.waGetDeviceOnline(c, deviceID)
	if errMsg != "" {
		c.Redirect(http.StatusFound, waBackTo("config", deviceID, "", errMsg))
		return
	}
	ctx := c.Request.Context()
	sessionID := dev.SessionID

	st, err := a.waFetchUciState(ctx, sessionID)
	if err != nil {
		a.Log.Warn("wifiagent uci switch: read state failed", "device_id", deviceID, "err", err)
		c.Redirect(http.StatusFound, waBackTo("config", deviceID, "", err.Error()))
		return
	}

	if action == "enable" {
		values := map[string]any{"enabled": "1"}
		if st.PushEndpoint == "" {
			ep := strings.TrimSpace(a.Cfg.WifiAgent.PushEndpoint)
			if ep == "" {
				c.Redirect(http.StatusFound, waBackTo("config", deviceID, "",
					"设备未配置上报地址，且平台未配置 wifiagent.push_endpoint 默认值，无法启用"))
				return
			}
			values["push_endpoint"] = ep
		}
		if err := a.waUciWrite(ctx, sessionID, values); err != nil {
			c.Redirect(http.StatusFound, waBackTo("config", deviceID, "", "启用失败："+err.Error()))
			return
		}
		// rc init start：幂等，重复调用无害；init.d 内部先 gencfg 再由 procd 托管
		if err := a.Ubus.CallWriteInto(ctx, sessionID, "rc", "init", &map[string]any{},
			map[string]any{"name": "wifiagent", "action": "start"}); err != nil {
			c.Redirect(http.StatusFound, waBackTo("config", deviceID, "",
				"UCI 已写入并持久化，但服务启动失败（"+err.Error()+"）"))
			return
		}
		a.Log.Info("wifiagent telemetry enabled", "device_id", deviceID, "push_endpoint_filled", st.PushEndpoint == "")
		c.Redirect(http.StatusFound, waBackTo("config", deviceID,
			"设备 "+deviceID+" 遥测已启用，服务已启动；约一个采集周期后可在「设备状态」看到上报", ""))
		return
	}

	// disable：先停服务再写 UCI（uci.apply 不涉及 wireless，直接 commit 即可持久化）
	if err := a.Ubus.CallWriteInto(ctx, sessionID, "rc", "init", &map[string]any{},
		map[string]any{"name": "wifiagent", "action": "stop"}); err != nil {
		c.Redirect(http.StatusFound, waBackTo("config", deviceID, "",
			"服务停止失败（"+err.Error()+"），未修改 UCI"))
		return
	}
	if err := a.waUciWrite(ctx, sessionID, map[string]any{"enabled": "0"}); err != nil {
		c.Redirect(http.StatusFound, waBackTo("config", deviceID, "", "禁用失败："+err.Error()))
		return
	}
	a.Log.Info("wifiagent telemetry disabled", "device_id", deviceID)
	c.Redirect(http.StatusFound, waBackTo("config", deviceID,
		"设备 "+deviceID+" 遥测已禁用，服务已停止", ""))
}

// waUciWrite 写入 wifiagent UCI 选项并 commit 持久化到 /etc/config/wifiagent。
func (a *App) waUciWrite(ctx context.Context, sessionID string, values map[string]any) error {
	if err := a.Ubus.CallWriteInto(ctx, sessionID, "uci", "set", &map[string]any{},
		map[string]any{"config": "wifiagent", "section": "settings", "values": values}); err != nil {
		return fmt.Errorf("uci.set 失败: %w", err)
	}
	if err := a.Ubus.CallWriteInto(ctx, sessionID, "uci", "commit", &map[string]any{},
		map[string]any{"config": "wifiagent"}); err != nil {
		return fmt.Errorf("uci.commit 失败（修改仅暂存，重启丢失）: %w", err)
	}
	return nil
}
