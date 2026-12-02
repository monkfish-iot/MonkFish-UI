package frpsclient

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"time"
)

// ---- wifiagent 管理面数据模型（与 frps_helper models 的 JSON 对齐） ----

// WADeviceState 是设备最新批次状态（wa_device_state）。
type WADeviceState struct {
	ID          uint64    `json:"id"`
	DeviceID    string    `json:"device_id"`
	BootID      string    `json:"boot_id"`
	LastSeq     uint64    `json:"last_seq"`
	LastBatchID string    `json:"last_batch_id"`
	HealthColor string    `json:"health_color"`
	LastSeen    time.Time `json:"last_seen"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// WABatch 是一批上报数据（wa_batches）。
type WABatch struct {
	ID         uint64          `json:"id"`
	BatchID    string          `json:"batch_id"`
	DeviceID   string          `json:"device_id"`
	BatchType  string          `json:"batch_type"`
	SeqFrom    uint64          `json:"seq_from"`
	SeqTo      uint64          `json:"seq_to"`
	Size       int             `json:"size"`
	TSDevice   int64           `json:"ts_device"`
	TSQuality  string          `json:"ts_quality"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	ReceivedAt time.Time       `json:"received_at"`
}

// WAEvent 是关键事件（wa_events）。
type WAEvent struct {
	ID         uint64          `json:"id"`
	DeviceID   string          `json:"device_id"`
	BootID     string          `json:"boot_id"`
	Seq        uint64          `json:"seq"`
	Key        string          `json:"event_key"`
	Critical   bool            `json:"critical"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	TSDevice   int64           `json:"ts_device"`
	ReceivedAt time.Time       `json:"received_at"`
}

// WAGap 是序号缺口（wa_gaps）。
type WAGap struct {
	ID         uint64     `json:"id"`
	DeviceID   string     `json:"device_id"`
	BootID     string     `json:"boot_id"`
	FromSeq    uint64     `json:"from_seq"`
	ToSeq      uint64     `json:"to_seq"`
	DetectedAt time.Time  `json:"detected_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	ResolvedBy *string    `json:"resolved_by,omitempty"`
}

// WACommand 是待执行/已执行命令（wa_commands）。
type WACommand struct {
	ID         uint64          `json:"id"`
	DeviceID   string          `json:"device_id"`
	Kind       string          `json:"kind"`
	State      string          `json:"state"`
	Params     json.RawMessage `json:"params,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	IssuedBy   string          `json:"issued_by"`
	CreatedAt  time.Time       `json:"created_at"`
	ExpiresAt  time.Time       `json:"expires_at"`
	SentAt     *time.Time      `json:"sent_at,omitempty"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
}

// WAConfig 是已发布的配置版本（wa_configs）。
type WAConfig struct {
	ID          uint64          `json:"id"`
	TenantOrgID string          `json:"tenant_org_id"`
	DeviceID    string          `json:"device_id"`
	Version     string          `json:"version"`
	Content     json.RawMessage `json:"content"`
	PublishedBy string          `json:"published_by"`
	PublishedAt time.Time       `json:"published_at"`
	CreatedAt   time.Time       `json:"created_at"`
}

// WAPage 是管理面统一分页结构。
type WAPage[T any] struct {
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
	Items    []T   `json:"items"`
}

// WAConfigPublishRequest 是发布配置请求。
type WAConfigPublishRequest struct {
	TenantOrgID string          `json:"tenant_org_id,omitempty"`
	DeviceID    string          `json:"device_id,omitempty"`
	PublishedBy string          `json:"published_by,omitempty"`
	Content     json.RawMessage `json:"content"`
}

// WACommandIssueRequest 是下发命令请求。
type WACommandIssueRequest struct {
	DeviceID   string          `json:"device_id"`
	Kind       string          `json:"kind"`
	Params     json.RawMessage `json:"params,omitempty"`
	TTLSeconds int             `json:"ttl_s,omitempty"`
	IssuedBy   string          `json:"issued_by,omitempty"`
}

// ---- 管理面调用 ----

func (c *Client) waList(ctx context.Context, path string, q url.Values, out any) error {
	data, err := c.get(ctx, path, q)
	if err != nil {
		return err
	}
	body, err := unwrap(data)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

// ListWADevices 查询设备最新状态列表。
func (c *Client) ListWADevices(ctx context.Context, page, pageSize int, deviceID string) (*WAPage[WADeviceState], error) {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if pageSize > 0 {
		q.Set("page_size", strconv.Itoa(pageSize))
	}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	var out WAPage[WADeviceState]
	if err := c.waList(ctx, "/api/v1/wifiagent/devices", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SearchWADevices 按设备 ID 片段搜索（管理面 LIKE 匹配），用于页面输入联想。
// 只取少量结果，避免一次拉取大量设备。
func (c *Client) SearchWADevices(ctx context.Context, keyword string, limit int) ([]WADeviceState, error) {
	page, err := c.ListWADevices(ctx, 1, limit, keyword)
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

// ListWABatches 查询批次列表；includePayload=true 时同时返回 payload（用于页面展开查看具体采集内容）。
// since/until 为 Unix 秒（0 表示不限制），用于限制查询时间范围，避免大表全量 COUNT。
func (c *Client) ListWABatches(ctx context.Context, page, pageSize int, deviceID, batchType string, includePayload bool, since, until int64) (*WAPage[WABatch], error) {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if pageSize > 0 {
		q.Set("page_size", strconv.Itoa(pageSize))
	}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	if batchType != "" {
		q.Set("batch_type", batchType)
	}
	if includePayload {
		q.Set("include_payload", "1")
	}
	if since > 0 {
		q.Set("since", strconv.FormatInt(since, 10))
	}
	if until > 0 {
		q.Set("until", strconv.FormatInt(until, 10))
	}
	var out WAPage[WABatch]
	if err := c.waList(ctx, "/api/v1/wifiagent/batches", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListWAEvents 查询事件列表；critical 为空或 all 时不过滤；since/until 为 Unix 秒。
func (c *Client) ListWAEvents(ctx context.Context, page, pageSize int, deviceID, key, critical string, since, until int64) (*WAPage[WAEvent], error) {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if pageSize > 0 {
		q.Set("page_size", strconv.Itoa(pageSize))
	}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	if key != "" {
		q.Set("key", key)
	}
	if critical == "true" || critical == "false" {
		q.Set("critical", critical)
	}
	if since > 0 {
		q.Set("since", strconv.FormatInt(since, 10))
	}
	if until > 0 {
		q.Set("until", strconv.FormatInt(until, 10))
	}
	var out WAPage[WAEvent]
	if err := c.waList(ctx, "/api/v1/wifiagent/events", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListWAGaps 查询序号缺口列表；resolved 为 true/false 时过滤。
func (c *Client) ListWAGaps(ctx context.Context, page, pageSize int, deviceID, resolved string) (*WAPage[WAGap], error) {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if pageSize > 0 {
		q.Set("page_size", strconv.Itoa(pageSize))
	}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	switch resolved {
	case "true", "false":
		q.Set("resolved", resolved)
	}
	var out WAPage[WAGap]
	if err := c.waList(ctx, "/api/v1/wifiagent/gaps", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ResolveWAGap 将缺口标记为已解决。
func (c *Client) ResolveWAGap(ctx context.Context, id uint64) error {
	_, err := c.post(ctx, "/api/v1/wifiagent/gaps/resolve", map[string]uint64{"id": id})
	return err
}

// ListWACommands 查询命令列表。
func (c *Client) ListWACommands(ctx context.Context, page, pageSize int, deviceID, kind, state string) (*WAPage[WACommand], error) {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if pageSize > 0 {
		q.Set("page_size", strconv.Itoa(pageSize))
	}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	if kind != "" {
		q.Set("kind", kind)
	}
	if state != "" {
		q.Set("state", state)
	}
	var out WAPage[WACommand]
	if err := c.waList(ctx, "/api/v1/wifiagent/commands", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetWAConfig 查询当前生效配置；未发布时返回 *APIError。
func (c *Client) GetWAConfig(ctx context.Context, tenantOrgID, deviceID string) (*WAConfig, error) {
	q := url.Values{}
	if tenantOrgID != "" {
		q.Set("tenant_org_id", tenantOrgID)
	}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	data, err := c.get(ctx, "/api/v1/wifiagent/config", q)
	if err != nil {
		return nil, err
	}
	body, err := unwrap(data)
	if err != nil {
		return nil, err
	}
	var out WAConfig
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PublishWAConfig 发布新配置版本。
func (c *Client) PublishWAConfig(ctx context.Context, req WAConfigPublishRequest) (map[string]any, error) {
	data, err := c.put(ctx, "/api/v1/wifiagent/config", req)
	if err != nil {
		return nil, err
	}
	body, err := unwrap(data)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// IssueWACommand 下发 scan/probe 命令。
func (c *Client) IssueWACommand(ctx context.Context, req WACommandIssueRequest) (map[string]any, error) {
	data, err := c.post(ctx, "/api/v1/wifiagent/commands", req)
	if err != nil {
		return nil, err
	}
	body, err := unwrap(data)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ---- 遥测告警（P1）----

// WAAlert 是告警实例（wa_alerts）。
type WAAlert struct {
	ID          uint64          `json:"id"`
	AlertID     string          `json:"alert_id"`
	RuleID      string          `json:"rule_id"`
	DeviceID    string          `json:"device_id"`
	TenantOrgID string          `json:"tenant_org_id"`
	Severity    string          `json:"severity"`
	MetricID    string          `json:"metric_id"`
	MetricValue float64         `json:"metric_value"`
	Threshold   float64         `json:"threshold"`
	Op          string          `json:"op"`
	Context     json.RawMessage `json:"context"`
	State       string          `json:"state"`
	FiredAt     time.Time       `json:"fired_at"`
	ResolvedAt  *time.Time      `json:"resolved_at,omitempty"`
	ResolvedBy  string          `json:"resolved_by"`
	NotifiedAt  *time.Time      `json:"notified_at,omitempty"`
	NotifyError string          `json:"notify_error"`
	// LLM 分析（P2）
	LLMAnalysis   string     `json:"llm_analysis"`
	LLMStatus     string     `json:"llm_status"`
	LLMAttempts   int        `json:"llm_attempts"`
	LLMAnalyzedAt *time.Time `json:"llm_analyzed_at,omitempty"`
}

// WAAlertRule 是告警规则（wa_alert_rules）。
type WAAlertRule struct {
	ID          uint64    `json:"id"`
	RuleID      string    `json:"rule_id"`
	Name        string    `json:"name"`
	Enabled     bool      `json:"enabled"`
	EvalType    string    `json:"eval_type"`
	MetricID    string    `json:"metric_id"`
	EventKey    string    `json:"event_key"`
	ScopeType   string    `json:"scope_type"`
	ScopeValue  string    `json:"scope_value"`
	Op          string    `json:"op"`
	Threshold   float64   `json:"threshold"`
	ForCycles   int       `json:"for_cycles"`
	Severity    string    `json:"severity"`
	CooldownSec int       `json:"cooldown_sec"`
	CreatedBy   string    `json:"created_by"`
	Notify      json.RawMessage `json:"notify"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ListWAAlerts 查询告警列表。
func (c *Client) ListWAAlerts(ctx context.Context, page, pageSize int, deviceID, state, severity string) (*WAPage[WAAlert], error) {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if pageSize > 0 {
		q.Set("page_size", strconv.Itoa(pageSize))
	}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	if state != "" {
		q.Set("state", state)
	}
	if severity != "" {
		q.Set("severity", severity)
	}
	var out WAPage[WAAlert]
	if err := c.waList(ctx, "/api/v1/wifiagent/alerts", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ResolveWAAlert 标记告警已解决。
func (c *Client) ResolveWAAlert(ctx context.Context, alertID, resolvedBy string) error {
	_, err := c.post(ctx, "/api/v1/wifiagent/alerts/resolve",
		map[string]string{"alert_id": alertID, "resolved_by": resolvedBy})
	return err
}

// ListWARules 查询告警规则列表。
func (c *Client) ListWARules(ctx context.Context) ([]WAAlertRule, error) {
	data, err := c.get(ctx, "/api/v1/wifiagent/rules", nil)
	if err != nil {
		return nil, err
	}
	body, err := unwrap(data)
	if err != nil {
		return nil, err
	}
	var out []WAAlertRule
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// TestWAWebhook 发送测试告警到 webhook 渠道。
func (c *Client) TestWAWebhook(ctx context.Context) ([]map[string]any, error) {
	data, err := c.post(ctx, "/api/v1/wifiagent/alerts/webhook_test", map[string]string{})
	if err != nil {
		return nil, err
	}
	body, err := unwrap(data)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateWARule 更新告警规则（阈值/级别/冷却/启停等，字段按 req 内容提交）。
func (c *Client) UpdateWARule(ctx context.Context, req map[string]any) (WAAlertRule, error) {
	data, err := c.put(ctx, "/api/v1/wifiagent/rules", req)
	if err != nil {
		return WAAlertRule{}, err
	}
	body, err := unwrap(data)
	if err != nil {
		return WAAlertRule{}, err
	}
	var out WAAlertRule
	if err := json.Unmarshal(body, &out); err != nil {
		return WAAlertRule{}, err
	}
	return out, nil
}

// TestWALLM 用合成告警验证 LLM 分析配置连通性，返回分析文本。
func (c *Client) TestWALLM(ctx context.Context) (string, error) {
	data, err := c.post(ctx, "/api/v1/wifiagent/alerts/llm_test", map[string]string{})
	if err != nil {
		return "", err
	}
	body, err := unwrap(data)
	if err != nil {
		return "", err
	}
	var out map[string]string
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	return out["analysis"], nil
}
