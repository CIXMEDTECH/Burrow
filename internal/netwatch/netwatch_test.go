package netwatch

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestReportAndDailyWarning(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	gw := net.ParseIP("172.18.0.1")
	var warned []Report
	w := &Watch{now: func() time.Time { return now }, Gateway: func() net.IP { return gw }, OnHidden: func(r Report) { warned = append(warned, r) }}

	w.Seen(net.ParseIP("127.0.0.1")) // loopback is ignored
	w.Seen(net.ParseIP("203.0.113.5"))
	w.Seen(gw)
	w.Seen(gw)
	if r := w.Report(); r != nil {
		t.Fatalf("report after 2 private connections: %+v", r)
	}
	w.Seen(gw)
	r := w.Report()
	if r == nil || r.Private != 3 || r.Public != 1 || r.LastIP != "172.18.0.1" || !r.Gateway {
		t.Fatalf("report = %+v", r)
	}
	if len(warned) != 1 {
		t.Fatalf("warned %d times, want 1", len(warned))
	}
	// More hidden connections the same day don't warn again.
	now = now.Add(time.Hour)
	w.Seen(gw)
	if len(warned) != 1 {
		t.Fatalf("warned %d times, want 1", len(warned))
	}
	// A day later the old connections have expired.
	now = now.Add(Window)
	if r := w.Report(); r != nil {
		t.Fatalf("report after a quiet day: %+v", r)
	}
	for range Threshold {
		w.Seen(net.ParseIP("10.0.0.7"))
	}
	if r := w.Report(); r == nil || r.Gateway || r.LastIP != "10.0.0.7" {
		t.Fatalf("report = %+v", r)
	}
	if len(warned) != 2 {
		t.Fatalf("warned %d times, want 2", len(warned))
	}
}

func TestPauseIgnoresSelfTests(t *testing.T) {
	now := time.Now()
	w := &Watch{now: func() time.Time { return now }}
	w.Pause(30 * time.Second)
	for range 5 {
		w.Seen(net.ParseIP("172.17.0.1"))
	}
	if r := w.Report(); r != nil {
		t.Fatalf("report while paused: %+v", r)
	}
	now = now.Add(31 * time.Second)
	for range 3 {
		w.Seen(net.ParseIP("fd00::1"))
	}
	if r := w.Report(); r == nil || r.Private != 3 {
		t.Fatalf("report = %+v", r)
	}
}

func TestNilWatch(t *testing.T) {
	var w *Watch
	w.Seen(net.ParseIP("10.0.0.1"))
	w.Pause(time.Second)
	if w.Report() != nil {
		t.Fatal("nil watch reported")
	}
}

func TestParseRoute(t *testing.T) {
	const route = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t010012AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
		"eth0\t000012AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
	if ip := parseRoute(strings.NewReader(route)); !ip.Equal(net.ParseIP("172.18.0.1")) {
		t.Fatalf("gateway = %v", ip)
	}
}
