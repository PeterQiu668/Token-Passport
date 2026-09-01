package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type thresholdReport struct {
	MaxErrorRate              float64 `json:"max_error_rate"`
	MaxP95Milliseconds        int64   `json:"max_p95_ms"`
	MinimumRateRatio          float64 `json:"minimum_rate_ratio"`
	MaxMemoryGrowthPercent    float64 `json:"max_memory_growth_percent"`
	MinimumMemoryGrowthBytes  int64   `json:"minimum_memory_growth_bytes_before_percent_gate"`
	MaxGoroutineGrowthPercent float64 `json:"max_goroutine_growth_percent"`
	MinimumGoroutineGrowth    int64   `json:"minimum_goroutine_growth_before_percent_gate"`
	MaxFDGrowthPercent        float64 `json:"max_fd_growth_percent"`
	MinimumFDGrowth           int64   `json:"minimum_fd_or_handle_growth_before_percent_gate"`
}

type targetReport struct {
	RPS         int `json:"rps,omitempty"`
	Workers     int `json:"workers,omitempty"`
	Concurrency int `json:"concurrency,omitempty"`
	DurationSec int `json:"duration_seconds"`
}

type loadReport struct {
	SchemaVersion     string           `json:"schema_version"`
	Mode              string           `json:"mode"`
	Profile           string           `json:"profile"`
	StartedAt         time.Time        `json:"started_at"`
	FinishedAt        time.Time        `json:"finished_at"`
	ElapsedSeconds    float64          `json:"elapsed_seconds"`
	Target            targetReport     `json:"target"`
	AchievedRPS       float64          `json:"achieved_rps,omitempty"`
	Requests          requestSummary   `json:"requests"`
	Thresholds        thresholdReport  `json:"thresholds"`
	ResourceSamples   []resourceSample `json:"resource_samples"`
	ResourceTrend     resourceTrend    `json:"resource_trend"`
	DockerMetricsMode string           `json:"docker_metrics_mode"`
	Passed            bool             `json:"passed"`
	Violations        []string         `json:"violations"`
}

func main() {
	cfg, err := parseConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:", err)
		os.Exit(2)
	}
	if err := execute(cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func execute(cfg config) error {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          max(2048, cfg.Concurrency*2, cfg.Workers*2),
		MaxIdleConnsPerHost:   max(2048, cfg.Concurrency*2, cfg.Workers*2),
		MaxConnsPerHost:       max(2048, cfg.Concurrency*2, cfg.Workers*2),
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	}
	client := &http.Client{Transport: transport}
	setupCtx, setupCancel := context.WithTimeout(context.Background(), 30*time.Second)
	lease, err := acquireRelay(setupCtx, client, cfg)
	setupCancel()
	if err != nil {
		return fmt.Errorf("load setup failed: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if cleanupErr := lease.release(cleanupCtx, client, cfg.ControlURL); cleanupErr != nil {
			fmt.Fprintln(os.Stderr, "warning: temporary Relay Key cleanup failed:", cleanupErr)
		}
	}()
	if !cfg.Quick {
		warm := cfg
		warm.Mode = "nonstream"
		warm.Duration = 8 * time.Second
		warm.RPS = min(cfg.RPS, 250)
		warm.Workers = min(cfg.Workers, 128)
		runNonStream(warm, client, lease.secret, newRequestMetrics())
		runtime.GC()
		time.Sleep(time.Second)
	}

	samplerCtx, cancelSampler := context.WithCancel(context.Background())
	sampler := newResourceSampler(cfg)
	if err := sampler.start(samplerCtx, cfg.SampleInterval); err != nil {
		cancelSampler()
		if cfg.RequireDockerMetrics {
			return fmt.Errorf("resource sampler failed closed: %w", err)
		}
		fmt.Fprintln(os.Stderr, "warning: Docker resource sampling unavailable:", err)
	}
	metrics := newRequestMetrics()
	started := time.Now().UTC()
	if cfg.Mode == "sse" {
		runSSE(cfg, client, lease.secret, metrics)
	} else {
		runNonStream(cfg, client, lease.secret, metrics)
	}
	finished := time.Now().UTC()
	cancelSampler()
	transport.CloseIdleConnections()
	runtime.GC()
	time.Sleep(time.Second)
	samples, trend, resourceViolations := sampler.finish()
	summary := metrics.snapshot()
	elapsed := finished.Sub(started).Seconds()
	achievedRPS := 0.0
	if elapsed > 0 {
		achievedRPS = float64(summary.Total) / elapsed
	}
	profile := "release0-full"
	if cfg.Quick {
		profile = "quick-preflight"
	}
	report := loadReport{
		SchemaVersion: "release0-load-v1", Mode: cfg.Mode, Profile: profile, StartedAt: started, FinishedAt: finished,
		ElapsedSeconds: elapsed, AchievedRPS: achievedRPS, Requests: summary, ResourceSamples: samples, ResourceTrend: trend,
		Target: targetReport{RPS: cfg.RPS, Workers: cfg.Workers, Concurrency: cfg.Concurrency, DurationSec: int(cfg.Duration.Seconds())},
		Thresholds: thresholdReport{
			MaxErrorRate: cfg.MaxErrorRate, MaxP95Milliseconds: cfg.MaxP95Milliseconds, MinimumRateRatio: cfg.MinimumRateRatio,
			MaxMemoryGrowthPercent: cfg.MaxMemoryGrowthPercent, MinimumMemoryGrowthBytes: cfg.MinimumMemoryGrowthBytes,
			MaxGoroutineGrowthPercent: cfg.MaxGoroutineGrowthPercent, MinimumGoroutineGrowth: cfg.MinimumGoroutineGrowth,
			MaxFDGrowthPercent: cfg.MaxFDGrowthPercent, MinimumFDGrowth: cfg.MinimumFDGrowth,
		},
		DockerMetricsMode: dockerMode(cfg.RequireDockerMetrics), Violations: append([]string(nil), resourceViolations...),
	}
	report.Violations = append(report.Violations, validateReport(cfg, report)...)
	report.Violations = uniqueSorted(report.Violations)
	report.Passed = len(report.Violations) == 0
	if err := writeReport(cfg.Output, report); err != nil {
		return fmt.Errorf("write load report: %w", err)
	}
	if !report.Passed {
		return fmt.Errorf("%s load gate failed with %d violation(s); report=%s", cfg.Mode, len(report.Violations), reportLocation(cfg.Output))
	}
	fmt.Printf("%s load gate passed: requests=%d error_rate=%.4f p95_ms=%d report=%s\n", cfg.Mode, summary.Total, summary.ErrorRate, summary.Latency.P95Milliseconds, reportLocation(cfg.Output))
	return nil
}

func validateReport(cfg config, report loadReport) []string {
	violations := make([]string, 0)
	if report.Requests.Total == 0 {
		violations = append(violations, "no requests completed")
	}
	if report.Requests.ErrorRate > cfg.MaxErrorRate {
		violations = append(violations, fmt.Sprintf("error rate %.6f exceeds %.6f", report.Requests.ErrorRate, cfg.MaxErrorRate))
	}
	if report.Requests.Latency.P95Milliseconds > cfg.MaxP95Milliseconds {
		violations = append(violations, fmt.Sprintf("P95 latency %dms exceeds %dms", report.Requests.Latency.P95Milliseconds, cfg.MaxP95Milliseconds))
	}
	if report.ElapsedSeconds < cfg.Duration.Seconds()*.95 {
		violations = append(violations, fmt.Sprintf("load elapsed %.2fs is shorter than 95%% of target %.2fs", report.ElapsedSeconds, cfg.Duration.Seconds()))
	}
	if cfg.Mode == "nonstream" {
		minimum := float64(cfg.RPS) * cfg.MinimumRateRatio
		if report.AchievedRPS < minimum {
			violations = append(violations, fmt.Sprintf("achieved RPS %.2f is below %.2f", report.AchievedRPS, minimum))
		}
	} else {
		minimum := int64(float64(cfg.Concurrency) * cfg.MinimumRateRatio)
		if report.Requests.MaxInFlight < minimum {
			violations = append(violations, fmt.Sprintf("maximum SSE concurrency %d is below %d", report.Requests.MaxInFlight, minimum))
		}
	}
	trend := report.ResourceTrend
	if trend.MemoryGrowthBytes > cfg.MinimumMemoryGrowthBytes && trend.MemoryGrowthPercent > cfg.MaxMemoryGrowthPercent {
		violations = append(violations, fmt.Sprintf("container memory grew %d bytes (%.2f%%)", trend.MemoryGrowthBytes, trend.MemoryGrowthPercent))
	}
	if trend.GoroutineGrowth > cfg.MinimumGoroutineGrowth && trend.GoroutineGrowthPercent > cfg.MaxGoroutineGrowthPercent {
		violations = append(violations, fmt.Sprintf("load-process goroutines grew %d (%.2f%%)", trend.GoroutineGrowth, trend.GoroutineGrowthPercent))
	}
	if trend.FDGrowth > cfg.MinimumFDGrowth && trend.FDGrowthPercent > cfg.MaxFDGrowthPercent {
		violations = append(violations, fmt.Sprintf("load-process FD/handles grew %d (%.2f%%)", trend.FDGrowth, trend.FDGrowthPercent))
	}
	return violations
}

func dockerMode(required bool) string {
	if required {
		return "required_fail_closed"
	}
	return "disabled_functional_preflight"
}

func writeReport(path string, report loadReport) error {
	payload, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	if strings.TrimSpace(path) == "" {
		_, err = os.Stdout.Write(payload)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, payload, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func reportLocation(path string) string {
	if strings.TrimSpace(path) == "" {
		return "stdout"
	}
	return path
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]struct{})
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return sortedViolations(result)
}
