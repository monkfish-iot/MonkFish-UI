package metrics

import (
	"net"
	"strings"

	"github.com/gin-gonic/gin"
)

// MetricsACL /metrics 端点来源 IP 白名单中间件。
// whitelist 为空（或 nil）时默认只允许本机（127.0.0.1 / ::1）。
// 条目支持单 IP 与 CIDR。
func MetricsACL(whitelist []string) gin.HandlerFunc {
	if len(whitelist) == 0 {
		whitelist = []string{"127.0.0.1", "::1"}
	}
	var nets []*net.IPNet
	for _, entry := range whitelist {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, n, err := net.ParseCIDR(entry); err == nil {
				nets = append(nets, n)
			}
			continue
		}
		if ip := net.ParseIP(entry); ip != nil {
			mask := net.CIDRMask(128, 128)
			if ip.To4() != nil {
				mask = net.CIDRMask(32, 32)
			}
			nets = append(nets, &net.IPNet{IP: ip, Mask: mask})
		}
	}
	// 全部条目非法时回退仅本机，避免误放开
	if len(nets) == 0 {
		nets = append(nets, &net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(32, 32)})
	}
	return func(c *gin.Context) {
		host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil {
			host = c.Request.RemoteAddr
		}
		ip := net.ParseIP(host)
		if ip != nil {
			for _, n := range nets {
				if n.Contains(ip) {
					c.Next()
					return
				}
			}
		}
		c.AbortWithStatusJSON(403, gin.H{"error": "forbidden"})
	}
}
