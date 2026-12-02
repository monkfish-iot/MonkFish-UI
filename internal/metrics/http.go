package metrics

import (
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
)

// API 请求监控（Gin 全局中间件）。
var (
	HTTPRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "monkfish_ui_http_requests_total",
			Help: "MonkFish-UI HTTP requests by method, route and code",
		},
		[]string{"method", "route", "code"},
	)
	HTTPDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "monkfish_ui_http_request_duration_seconds",
			Help:    "MonkFish-UI HTTP request duration",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method", "route"},
	)
)

func init() {
	Registry.MustRegister(HTTPRequests, HTTPDuration)
}

// GinMiddleware 全局请求计数与耗时直方图。
// route 用 c.FullPath() 路由模板；未匹配路由时 fallback 到
// 归一化后的 URL.Path（超过 4 段截断为前 4 段 + "/*"），避免高基数。
func GinMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = NormalizePath(c.Request.URL.Path)
		}
		code := strconv.Itoa(c.Writer.Status())
		HTTPRequests.WithLabelValues(c.Request.Method, route, code).Inc()
		HTTPDuration.WithLabelValues(c.Request.Method, route).Observe(time.Since(start).Seconds())
	}
}

// NormalizePath 将 URL 路径归一化为路由模板。
func NormalizePath(path string) string {
	if path == "" {
		path = "/"
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) > 4 {
		return "/" + strings.Join(parts[:4], "/") + "/*"
	}
	return path
}
