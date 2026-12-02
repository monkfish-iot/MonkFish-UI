package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"gorm.io/gorm"
)

// 业务指标：登录尝试、活跃管理会话、frps_helper 后端可用性、DB 可达性。
var (
	// LoginAttemptsTotal 登录尝试总数（成功/失败不分列，防用户名枚举）
	LoginAttemptsTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "monkfish_ui_login_attempts_total",
			Help: "Login attempts total",
		},
	)
	// LoginFailuresTotal 登录失败总数
	LoginFailuresTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "monkfish_ui_login_failures_total",
			Help: "Login failures total",
		},
	)
	// ActiveSessions 当前活跃的 Web 管理会话数（内存会话追踪，刷新时更新）
	ActiveSessions = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "monkfish_ui_active_sessions",
			Help: "Active web management sessions",
		},
	)
	// FrpsHelperUp frps_helper 后端可用性（后台 30s 探测，1=up 0=down）
	FrpsHelperUp = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "monkfish_ui_frps_helper_up",
			Help: "frps_helper backend reachability (1=up, 0=down)",
		},
	)
	// Info 静态服务信息，恒为 1。version=进程版本
	Info = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "monkfish_ui_info",
			Help: "Static service info (always 1)",
		},
		[]string{"version"},
	)
	// DbPingSuccess 数据库（SQLite/Postgres）是否可达（1=up 0=down）
	DbPingSuccess = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "monkfish_ui_db_ping_success",
			Help: "Database reachability (1=up, 0=down)",
		},
	)
)

func init() {
	Registry.MustRegister(
		LoginAttemptsTotal,
		LoginFailuresTotal,
		ActiveSessions,
		FrpsHelperUp,
		Info,
		DbPingSuccess,
	)
}

// SetInfo 启动时设置静态信息指标。
func SetInfo(version string) {
	Info.WithLabelValues(version).Set(1)
}

// StartFrpsProbe 启动 frps_helper 后台探测 goroutine。
// probe 返回 true 表示 frps_helper 可达；interval 为探测间隔（<=0 时默认 30s）。
func StartFrpsProbe(probe func(ctx context.Context) bool, interval time.Duration, log *slog.Logger) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			ctx, cancel := context.WithTimeout(context.Background(), interval/2)
			if probe(ctx) {
				FrpsHelperUp.Set(1)
			} else {
				FrpsHelperUp.Set(0)
			}
			cancel()
		}
	}()
	if log != nil {
		log.Info("frps_helper probe started", "interval", interval)
	}
}

// MetricsHandler 返回 /metrics 处理器：先刷新运行时状态，再输出全部指标。
// sessionsFn 返回当前活跃会话数。
func MetricsHandler(db *gorm.DB, sessionsFn func() int) http.Handler {
	inner := promhttp.HandlerFor(Registry, promhttp.HandlerOpts{
		ErrorHandling: promhttp.ContinueOnError,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ActiveSessions.Set(float64(sessionsFn()))
		if sqlDB, err := db.DB(); err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			if err := sqlDB.PingContext(ctx); err == nil {
				DbPingSuccess.Set(1)
			} else {
				DbPingSuccess.Set(0)
			}
			cancel()
		} else {
			DbPingSuccess.Set(0)
		}
		inner.ServeHTTP(w, r)
	})
}
