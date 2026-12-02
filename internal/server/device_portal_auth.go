package server

import (
	"context"
	"fmt"
	"strings"
)

// portalAuthView 是设备配置页「PORTAL认证」TAB 的视图：
// 上半部分为 webauthd control_status 的实时运行状态（控制通道 + 生效参数），
// 下半部分为设备 UCI 中已保存的 Portal / 认证参数（按分组展示，只读）。
type portalAuthView struct {
	Control   []kvRow            // 控制通道状态（来源/托管/版本/租约/错误）
	Effective []kvRow            // 当前生效参数（内存值，含云端控制面 overlay）
	Groups    []portalParamGroup // 设备 UCI 已保存参数（分组）
	StatusErr string             // 运行状态读取失败提示（不影响参数配置展示）
}

// portalParamGroup 是参数配置中的一个分组卡片。
type portalParamGroup struct {
	Title  string
	Fields []kvRow
}

// portalControlStatus 对应 ubus webauthd.session/control_status 的响应结构。
// 字段缺失时为零值，按 "—" 展示。
type portalControlStatus struct {
	Code    int    `json:"code"`
	Msg     string `json:"msg"`
	Control struct {
		Schema              string `json:"schema"`
		Source              string `json:"source"`
		Profile             string `json:"profile"`
		Managed             int    `json:"managed"`
		Generation          uint64 `json:"generation"`
		EffectiveGeneration uint64 `json:"effective_generation"`
		PendingRestart      int    `json:"pending_restart"`
		LastErrorCode       int    `json:"last_error_code"`
		LastErrorMsg        string `json:"last_error_msg"`
		LeaseRemainingSec   uint64 `json:"lease_remaining_sec"`
	} `json:"control"`
	Effective struct {
		PortalType        int    `json:"portal_type"`
		PortalURL         string `json:"portal_url"`
		PortalServer      string `json:"portal_server"`
		PortalPort        int    `json:"portal_port"`
		AuthSource        string `json:"auth_source"`
		LocalRadiusClient int    `json:"local_radius_client"`
		PrimaryAuthServer string `json:"primary_auth_server"`
		PrimaryAuthPort   int    `json:"primary_auth_port"`
		PrimaryAcctServer string `json:"primary_acct_server"`
		PrimaryAcctPort   int    `json:"primary_acct_port"`
		NasIP             string `json:"nas_ip"`
		TenantOrgID       string `json:"tenant_org_id"`
		RadiusSource      string `json:"radius_source"`
	} `json:"effective"`
}

// fetchPortalAuth 拉取 PORTAL认证 TAB 数据：先读 UCI webauthd 保存值，再读 control_status 运行态。
// UCI 读取失败按整体错误返回（供调用方判断隧道不可达）；control_status 失败仅记录到 StatusErr。
func fetchPortalAuth(ctx context.Context, a *App, sessionID string) (*portalAuthView, error) {
	secs, err := fetchUciSections(ctx, a, sessionID, "webauthd")
	if err != nil {
		return nil, err
	}
	v := &portalAuthView{Groups: buildPortalParamGroups(secs)}

	var st portalControlStatus
	if err := a.Ubus.CallInto(ctx, sessionID, "webauthd.session", "control_status", &st, map[string]any{}); err != nil {
		v.StatusErr = friendlyDeviceErr(err)
		return v, nil
	}
	if st.Code != 0 {
		v.StatusErr = fmt.Sprintf("设备返回错误：%s（code %d）", orDash(st.Msg), st.Code)
		return v, nil
	}
	v.Control = portalControlRows(st)
	v.Effective = portalEffectiveRows(st)
	return v, nil
}

// portalControlRows 将控制通道状态转为面向用户的键值行。
func portalControlRows(st portalControlStatus) []kvRow {
	c := st.Control
	lease := "—"
	if c.LeaseRemainingSec > 0 {
		lease = fmt.Sprintf("%d 秒", c.LeaseRemainingSec)
	}
	lastErr := "无"
	if c.LastErrorCode != 0 || strings.TrimSpace(c.LastErrorMsg) != "" {
		lastErr = fmt.Sprintf("%s（code %d）", orDash(c.LastErrorMsg), c.LastErrorCode)
	}
	return []kvRow{
		{Key: "控制来源", Value: controlSourceText(c.Source)},
		{Key: "配置档案", Value: controlProfileText(c.Profile)},
		{Key: "云端托管", Value: yesNoText(c.Managed == 1)},
		{Key: "已应用版本", Value: fmt.Sprintf("%d", c.Generation)},
		{Key: "生效版本", Value: fmt.Sprintf("%d", c.EffectiveGeneration)},
		{Key: "待重启生效", Value: yesNoText(c.PendingRestart == 1)},
		{Key: "剩余租约", Value: lease},
		{Key: "最近错误", Value: lastErr},
	}
}

// portalEffectiveRows 将当前生效参数转为面向用户的键值行。
func portalEffectiveRows(st portalControlStatus) []kvRow {
	e := st.Effective
	return []kvRow{
		{Key: "Portal 类型", Value: portalTypeText(e.PortalType)},
		{Key: "Portal 地址", Value: orDash(e.PortalURL)},
		{Key: "Portal 服务地址", Value: orDash(e.PortalServer)},
		{Key: "Portal 服务端口", Value: portText(e.PortalPort)},
		{Key: "认证源", Value: authSourceText(e.AuthSource)},
		{Key: "RADIUS 参数来源", Value: radiusSourceText(e.RadiusSource, e.LocalRadiusClient)},
		{Key: "主认证服务器", Value: endpointText(e.PrimaryAuthServer, e.PrimaryAuthPort)},
		{Key: "主记账服务器", Value: endpointText(e.PrimaryAcctServer, e.PrimaryAcctPort)},
		{Key: "NAS IP", Value: orDash(e.NasIP)},
		{Key: "租户组织 ID", Value: orDash(e.TenantOrgID)},
	}
}

// buildPortalParamGroups 从 UCI webauthd 配置构建四个参数分组。
func buildPortalParamGroups(secs []uciSection) []portalParamGroup {
	gen := pickSection(secs, "generic")
	portal := pickSection(secs, "portal")
	rad := pickSection(secs, "radius")

	return []portalParamGroup{
		{Title: "Portal 接入参数", Fields: []kvRow{
			{Key: "Portal 类型", Value: portalTypeText(atoiDefault(secValue(portal, "portal_type"), 0))},
			{Key: "Portal 地址", Value: orDash(secValue(portal, "portal_url"))},
			{Key: "Portal 服务地址", Value: orDash(secValue(portal, "portal_server"))},
			{Key: "Portal 服务端口", Value: orDash(secValue(portal, "portal_port"))},
		}},
		{Title: "认证与租户", Fields: []kvRow{
			{Key: "认证源", Value: authSourceText(secValue(gen, "auth_source"))},
			{Key: "租户组织 ID", Value: orDash(secValue(rad, "tenant_org_id"))},
			{Key: "RADIUS 参数来源", Value: radiusSourceText("", atoiDefault(secValue(rad, "local_radius_client"), 0))},
		}},
		{Title: "Portal 页面文案", Fields: []kvRow{
			{Key: "登录页标题", Value: orDash(secValue(portal, "login_title"))},
			{Key: "登录页主题", Value: orDash(secValue(portal, "login_topic"))},
			{Key: "登录页页脚", Value: orDash(secValue(portal, "login_footer"))},
			{Key: "成功页标题", Value: orDash(secValue(portal, "success_title"))},
			{Key: "成功页主题", Value: orDash(secValue(portal, "success_topic"))},
			{Key: "成功页页脚", Value: orDash(secValue(portal, "success_footer"))},
			{Key: "失败页标题", Value: orDash(secValue(portal, "failed_title"))},
			{Key: "失败页主题", Value: orDash(secValue(portal, "failed_topic"))},
		}},
		{Title: "接入控制参数", Fields: []kvRow{
			{Key: "服务启用", Value: enabledText(secValue(gen, "enabled"))},
			{Key: "认证层级", Value: layerText(secValue(gen, "layer"))},
			{Key: "Portal 接口", Value: orDash(secValue(gen, "portal_interface"))},
			{Key: "Portal IP", Value: orDash(secValue(gen, "portal_ip"))},
			{Key: "空闲超时", Value: secondsText(secValue(gen, "idle_timeout"))},
			{Key: "MAC 认证", Value: enabledText(secValue(gen, "mac_auth"))},
			{Key: "DNS 捕获", Value: enabledText(secValue(gen, "capture_dns"))},
		}},
	}
}

// secValue 从 UCI section 取字段值（section 不存在返回空串）。
func secValue(sec *uciSection, key string) string {
	if sec == nil {
		return ""
	}
	return secField(*sec, key)
}

// orDash 空值统一显示为 "—"。
func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// portalTypeText 将 portal_type 枚举转为中文（1 本地 / 2 外置 / 3 云端）。
func portalTypeText(v int) string {
	switch v {
	case 1:
		return "本地 Portal（设备内置）"
	case 2:
		return "外置 Portal"
	case 3:
		return "云端 Portal"
	case 0:
		return "—"
	default:
		return fmt.Sprintf("未知（%d）", v)
	}
}

// authSourceText 将认证源原始值转为中文（兼容字符串与数字枚举）。
func authSourceText(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "—"
	case "0", "local":
		return "本地认证"
	case "1", "radius":
		return "RADIUS"
	case "2", "http", "https":
		return "HTTP(S)"
	case "3", "ldap":
		return "LDAP"
	default:
		return raw
	}
}

// radiusSourceText 展示 RADIUS 参数来源：优先用 radius_source，其次 local_radius_client。
func radiusSourceText(radiusSource string, localRadiusClient int) string {
	switch strings.ToLower(strings.TrimSpace(radiusSource)) {
	case "local":
		return "本地 UCI 配置"
	case "cloud":
		return "云端下发"
	}
	if localRadiusClient == 1 {
		return "本地 UCI 配置"
	}
	return "云端下发"
}

// controlSourceText 将控制面 source 转为中文。
func controlSourceText(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "baseline":
		return "本地基线配置"
	case "control":
		return "云端控制面"
	case "pending_restart":
		return "待重启生效"
	default:
		return s
	}
}

// controlProfileText 将控制面 profile 转为中文。
func controlProfileText(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "standalone":
		return "独立运行"
	case "cloud":
		return "云端托管"
	default:
		return s
	}
}

// yesNoText 布尔值转 是/否。
func yesNoText(v bool) string {
	if v {
		return "是"
	}
	return "否"
}

// enabledText 将 0/1 类开关值转为 启用/禁用。
func enabledText(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "—"
	case "1", "true", "on", "yes":
		return "启用"
	case "0", "false", "off", "no":
		return "禁用"
	default:
		return raw
	}
}

// layerText 将认证层级转为中文（2 二层 / 3 三层）。
func layerText(raw string) string {
	switch strings.TrimSpace(raw) {
	case "":
		return "—"
	case "2":
		return "二层认证（L2）"
	case "3":
		return "三层认证（L3）"
	default:
		return raw
	}
}

// secondsText 为秒数补充单位（空值显示 "—"）。
func secondsText(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "—"
	}
	return raw + " 秒"
}

// portText 端口为空/0 时显示 "—"。
func portText(port int) string {
	if port <= 0 {
		return "—"
	}
	return fmt.Sprintf("%d", port)
}

// endpointText 拼接 host:port（两者皆空显示 "—"）。
func endpointText(host string, port int) string {
	if strings.TrimSpace(host) == "" {
		if port > 0 {
			return fmt.Sprintf(":%d", port)
		}
		return "—"
	}
	if port > 0 {
		return fmt.Sprintf("%s:%d", host, port)
	}
	return host
}
