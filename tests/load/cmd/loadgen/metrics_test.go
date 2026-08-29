package main

import (
	"testing"
	"time"
)

func TestRequestMetricsPercentilesAndErrors(t *testing.T) {
	metrics := newRequestMetrics()
	for i := 1; i <= 100; i++ {
		metrics.begin()
		metrics.latency[i].Add(1)
		metrics.total.Add(1)
		metrics.succeeded.Add(1)
		metrics.inFlight.Add(-1)
	}
	metrics.begin()
	metrics.finish(time.Now(), 500, 10, "")
	summary := metrics.snapshot()
	if summary.Total != 101 || summary.Failed != 1 {
		t.Fatalf("unexpected summary: %#v", summary)
	}
	if summary.Latency.P50Milliseconds < 50 || summary.Latency.P95Milliseconds < 95 {
		t.Fatalf("unexpected percentiles: %#v", summary.Latency)
	}
	if summary.Errors["http_status_500"] != 1 {
		t.Fatalf("status error was not classified: %#v", summary.Errors)
	}
}

func TestParseMemoryUsage(t *testing.T) {
	value, err := parseMemoryUsage("12.5MiB / 8GiB")
	if err != nil || value != 13107200 {
		t.Fatalf("parseMemoryUsage() = %d, %v", value, err)
	}
}

func TestValidateReportFailsClosed(t *testing.T) {
	cfg := config{Mode: "nonstream", Duration: 10 * time.Second, RPS: 500, MaxErrorRate: .01, MaxP95Milliseconds: 2000, MinimumRateRatio: .9, MinimumMemoryGrowthBytes: 64 << 20, MinimumGoroutineGrowth: 8, MinimumFDGrowth: 16}
	report := loadReport{ElapsedSeconds: 10, AchievedRPS: 100, Requests: requestSummary{Total: 1000, Failed: 20, ErrorRate: .02, Latency: latencySummary{P95Milliseconds: 2500}}}
	violations := validateReport(cfg, report)
	if len(violations) < 3 {
		t.Fatalf("expected error, latency, and rate violations, got %#v", violations)
	}
}
