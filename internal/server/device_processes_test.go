package server

import "testing"

func TestParseServiceList(t *testing.T) {
	services := serviceListRaw{
		"network": {
			Instances: map[string]serviceInstanceRaw{
				"instance1": {
					Running: true,
					PID:     123,
					Command: []string{"/sbin/netifd"},
					Respawn: &struct {
						Threshold int `json:"threshold"`
						Timeout   int `json:"timeout"`
						Retry     int `json:"retry"`
					}{Threshold: 3600, Timeout: 5, Retry: 5},
				},
			},
		},
		"dnsmasq": {
			Instances: map[string]serviceInstanceRaw{
				"instance1": {Running: false},
			},
		},
	}

	rows := parseServiceList(services)
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	// 服务名排序：dnsmasq 在 network 之前
	if rows[0].Service != "dnsmasq" || rows[0].Running {
		t.Fatalf("unexpected first row: %+v", rows[0])
	}
	if rows[1].Service != "network" || rows[1].PID != 123 || !rows[1].Running {
		t.Fatalf("unexpected second row: %+v", rows[1])
	}
	if rows[1].Command != "/sbin/netifd" {
		t.Fatalf("command: %q", rows[1].Command)
	}
	if rows[1].Respawn != "3600s / 5s / 5 次" {
		t.Fatalf("respawn: %q", rows[1].Respawn)
	}
}

func TestParseLuciProcesses(t *testing.T) {
	rows := parseLuciProcesses([][]any{
		{float64(1), "root", float64(2048), "S", "/sbin/procd"},
		{float64(2), "root"},
	})
	if len(rows) != 1 {
		t.Fatalf("want 1 row, got %d", len(rows))
	}
	if rows[0].PID != 1 || rows[0].User != "root" || rows[0].State != "S" {
		t.Fatalf("unexpected row: %+v", rows[0])
	}
	if rows[0].Mem != "VSZ 2048" || rows[0].Command != "/sbin/procd" {
		t.Fatalf("unexpected row: %+v", rows[0])
	}
}

func TestAnyInt(t *testing.T) {
	cases := []struct {
		in   any
		want int
	}{
		{float64(12.9), 12},
		{int(7), 7},
		{int64(9), 9},
		{"x", 0},
	}
	for _, c := range cases {
		if got := anyInt(c.in); got != c.want {
			t.Fatalf("anyInt(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}
