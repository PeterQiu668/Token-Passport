package main

import (
	"flag"
	"fmt"
	"strings"
	"time"
)

type config struct {
	Mode                      string
	GatewayURL                string
	ControlURL                string
	RelayKey                  string
	Duration                  time.Duration
	RPS                       int
	Workers                   int
	Concurrency               int
	RequestTimeout            time.Duration
	Output                    string
	Quick                     bool
	MaxErrorRate              float64
	MaxP95Milliseconds        int64
	MinimumRateRatio          float64
	MaxMemoryGrowthPercent    float64
	MaxGoroutineGrowthPercent float64
	MaxFDGrowthPercent        float64
	MinimumMemoryGrowthBytes  int64
	MinimumGoroutineGrowth    int64
	MinimumFDGrowth           int64
	SampleInterval            time.Duration
	DockerProject             string
	DockerServices            []string
	RequireDockerMetrics      bool
}

func parseConfig() (config, error) {
	var cfg config
	var services string
	flag.StringVar(&cfg.Mode, "mode", "nonstream", "load mode: nonstream or sse")
	flag.StringVar(&cfg.GatewayURL, "gateway-url", "http://127.0.0.1:18080", "gateway base URL")
	flag.StringVar(&cfg.ControlURL, "control-url", "http://127.0.0.1:18081", "control API base URL")
	flag.StringVar(&cfg.RelayKey, "relay-key", "", "existing Relay Key; when empty a temporary owner key is created")
	flag.DurationVar(&cfg.Duration, "duration", 10*time.Minute, "load duration")
	flag.IntVar(&cfg.RPS, "rps", 500, "target non-stream requests per second")
	flag.IntVar(&cfg.Workers, "workers", 768, "non-stream worker count")
	flag.IntVar(&cfg.Concurrency, "concurrency", 1000, "target concurrent SSE clients")
	flag.DurationVar(&cfg.RequestTimeout, "request-timeout", 45*time.Second, "per-request timeout")
	flag.StringVar(&cfg.Output, "output", "", "JSON report path; stdout when empty")
	flag.BoolVar(&cfg.Quick, "quick", false, "use a short local preflight profile")
	flag.Float64Var(&cfg.MaxErrorRate, "max-error-rate", 0.01, "maximum request error ratio")
	flag.Int64Var(&cfg.MaxP95Milliseconds, "max-p95-ms", 0, "maximum P95 latency; mode default when zero")
	flag.Float64Var(&cfg.MinimumRateRatio, "min-rate-ratio", 0.90, "minimum achieved/target RPS ratio")
	flag.Float64Var(&cfg.MaxMemoryGrowthPercent, "max-memory-growth-percent", 30, "maximum aggregate container memory growth")
	flag.Float64Var(&cfg.MaxGoroutineGrowthPercent, "max-goroutine-growth-percent", 20, "maximum load-process goroutine growth")
	flag.Float64Var(&cfg.MaxFDGrowthPercent, "max-fd-growth-percent", 20, "maximum load-process FD/handle growth")
	flag.Int64Var(&cfg.MinimumMemoryGrowthBytes, "min-memory-growth-bytes", 64<<20, "absolute memory growth allowance before percent threshold")
	flag.Int64Var(&cfg.MinimumGoroutineGrowth, "min-goroutine-growth", 8, "absolute goroutine growth allowance")
	flag.Int64Var(&cfg.MinimumFDGrowth, "min-fd-growth", 32, "absolute FD/handle growth allowance")
	flag.DurationVar(&cfg.SampleInterval, "sample-interval", 15*time.Second, "resource sample interval")
	flag.StringVar(&cfg.DockerProject, "docker-project", "token-passport", "Docker Compose project label")
	flag.StringVar(&services, "docker-services", "gateway,control-api,policy,transport-adapter", "comma-separated required service metrics")
	flag.BoolVar(&cfg.RequireDockerMetrics, "require-docker-metrics", true, "fail closed when Docker metrics or health are unavailable")
	flag.Parse()

	cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	if cfg.Mode != "nonstream" && cfg.Mode != "sse" {
		return cfg, fmt.Errorf("mode must be nonstream or sse")
	}
	if cfg.Quick {
		cfg.Duration = 5 * time.Second
		cfg.SampleInterval = time.Second
		cfg.MinimumMemoryGrowthBytes = 128 << 20
		cfg.MinimumFDGrowth = 128
		if cfg.Mode == "nonstream" {
			cfg.RPS = 5
			cfg.Workers = 16
		} else {
			cfg.Concurrency = 10
		}
	}
	if cfg.MaxP95Milliseconds == 0 {
		if cfg.Mode == "sse" {
			cfg.MaxP95Milliseconds = 5000
		} else {
			cfg.MaxP95Milliseconds = 2000
		}
	}
	for _, raw := range strings.Split(services, ",") {
		if service := strings.TrimSpace(raw); service != "" {
			cfg.DockerServices = append(cfg.DockerServices, service)
		}
	}
	if cfg.Duration <= 0 || cfg.RequestTimeout <= 0 || cfg.SampleInterval <= 0 {
		return cfg, fmt.Errorf("duration, request-timeout, and sample-interval must be positive")
	}
	if cfg.RPS <= 0 || cfg.Workers <= 0 || cfg.Concurrency <= 0 {
		return cfg, fmt.Errorf("rps, workers, and concurrency must be positive")
	}
	if cfg.MaxErrorRate < 0 || cfg.MaxErrorRate >= 1 || cfg.MinimumRateRatio <= 0 || cfg.MinimumRateRatio > 1 {
		return cfg, fmt.Errorf("invalid error-rate or rate-ratio threshold")
	}
	if len(cfg.DockerServices) == 0 && cfg.RequireDockerMetrics {
		return cfg, fmt.Errorf("at least one docker service is required when Docker metrics are mandatory")
	}
	cfg.GatewayURL = strings.TrimRight(cfg.GatewayURL, "/")
	cfg.ControlURL = strings.TrimRight(cfg.ControlURL, "/")
	return cfg, nil
}
