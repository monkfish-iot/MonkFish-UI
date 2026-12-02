// Package metrics 提供 MonkFish-UI 的 Prometheus 指标采集层。
// 所有业务指标以 monkfish_ 前缀命名，注册到独立 Registry，
// 由 /metrics 端点暴露（默认仅 127.0.0.1 可访问）。
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Registry MonkFish-UI 专用指标注册表
var Registry = prometheus.NewRegistry()

func init() {
	Registry.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	Registry.MustRegister(collectors.NewGoCollector())
}
