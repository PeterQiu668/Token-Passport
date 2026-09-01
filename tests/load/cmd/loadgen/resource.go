package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type containerSample struct {
	Service     string `json:"service"`
	ContainerID string `json:"container_id"`
	MemoryBytes int64  `json:"memory_bytes"`
	PIDs        int64  `json:"pids"`
	Health      string `json:"health"`
}

type resourceSample struct {
	At                   time.Time         `json:"at"`
	ProcessGoroutines    int64             `json:"load_process_goroutines"`
	ProcessFDOrHandles   int64             `json:"load_process_fd_or_handles"`
	ProcessFDMetric      string            `json:"load_process_fd_metric"`
	ContainerMemoryBytes int64             `json:"container_memory_bytes"`
	Containers           []containerSample `json:"containers"`
	ProbeErrors          []string          `json:"probe_errors,omitempty"`
}

type resourceTrend struct {
	MemoryStartBytes       int64   `json:"container_memory_start_bytes"`
	MemoryEndBytes         int64   `json:"container_memory_end_bytes"`
	MemoryGrowthBytes      int64   `json:"container_memory_growth_bytes"`
	MemoryGrowthPercent    float64 `json:"container_memory_growth_percent"`
	GoroutinesStart        int64   `json:"load_process_goroutines_start"`
	GoroutinesEnd          int64   `json:"load_process_goroutines_end"`
	GoroutineGrowth        int64   `json:"load_process_goroutine_growth"`
	GoroutineGrowthPercent float64 `json:"load_process_goroutine_growth_percent"`
	FDStart                int64   `json:"load_process_fd_or_handles_start"`
	FDEnd                  int64   `json:"load_process_fd_or_handles_end"`
	FDGrowth               int64   `json:"load_process_fd_or_handles_growth"`
	FDGrowthPercent        float64 `json:"load_process_fd_or_handles_growth_percent"`
}

type containerTarget struct {
	service string
	id      string
}

type resourceSampler struct {
	project  string
	services []string
	required bool
	mu       sync.Mutex
	wg       sync.WaitGroup
	targets  []containerTarget
	samples  []resourceSample
}

func newResourceSampler(cfg config) *resourceSampler {
	return &resourceSampler{project: cfg.DockerProject, services: cfg.DockerServices, required: cfg.RequireDockerMetrics}
}

func (s *resourceSampler) start(ctx context.Context, interval time.Duration) error {
	if s.required {
		targets, err := discoverContainers(ctx, s.project, s.services)
		if err != nil {
			return err
		}
		s.targets = targets
	}
	s.capture(ctx)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.capture(context.Background())
			}
		}
	}()
	return nil
}

func (s *resourceSampler) capture(ctx context.Context) {
	sample := resourceSample{At: time.Now().UTC(), ProcessGoroutines: int64(runtime.NumGoroutine())}
	count, metric, err := processFDOrHandleCount()
	sample.ProcessFDMetric = metric
	if err != nil {
		sample.ProbeErrors = append(sample.ProbeErrors, "process FD/handle probe: "+err.Error())
	} else {
		sample.ProcessFDOrHandles = count
	}
	for _, target := range s.targets {
		container, probeErr := inspectContainer(ctx, target)
		if probeErr != nil {
			sample.ProbeErrors = append(sample.ProbeErrors, probeErr.Error())
			continue
		}
		sample.ContainerMemoryBytes += container.MemoryBytes
		sample.Containers = append(sample.Containers, container)
	}
	s.mu.Lock()
	s.samples = append(s.samples, sample)
	s.mu.Unlock()
}

func (s *resourceSampler) finish() ([]resourceSample, resourceTrend, []string) {
	s.wg.Wait()
	s.capture(context.Background())
	s.mu.Lock()
	samples := append([]resourceSample(nil), s.samples...)
	s.mu.Unlock()
	violations := make([]string, 0)
	if len(samples) < 2 {
		return samples, resourceTrend{}, []string{"resource sampler produced fewer than two samples"}
	}
	for _, sample := range samples {
		if len(sample.ProbeErrors) > 0 && s.required {
			violations = append(violations, sample.ProbeErrors...)
		}
		if s.required {
			if len(sample.Containers) != len(s.services) {
				violations = append(violations, fmt.Sprintf("Docker metrics covered %d/%d required services at %s", len(sample.Containers), len(s.services), sample.At.Format(time.RFC3339)))
			}
			for _, container := range sample.Containers {
				if container.Health != "healthy" && container.Health != "running" {
					violations = append(violations, fmt.Sprintf("service %s health is %s", container.Service, container.Health))
				}
			}
		}
	}
	first, last := samples[0], samples[len(samples)-1]
	trend := resourceTrend{
		MemoryStartBytes: first.ContainerMemoryBytes, MemoryEndBytes: last.ContainerMemoryBytes,
		GoroutinesStart: first.ProcessGoroutines, GoroutinesEnd: last.ProcessGoroutines,
		FDStart: first.ProcessFDOrHandles, FDEnd: last.ProcessFDOrHandles,
	}
	trend.MemoryGrowthBytes = trend.MemoryEndBytes - trend.MemoryStartBytes
	trend.MemoryGrowthPercent = growthPercent(trend.MemoryStartBytes, trend.MemoryEndBytes)
	trend.GoroutineGrowth = trend.GoroutinesEnd - trend.GoroutinesStart
	trend.GoroutineGrowthPercent = growthPercent(trend.GoroutinesStart, trend.GoroutinesEnd)
	trend.FDGrowth = trend.FDEnd - trend.FDStart
	trend.FDGrowthPercent = growthPercent(trend.FDStart, trend.FDEnd)
	return samples, trend, violations
}

func growthPercent(start, end int64) float64 {
	if start <= 0 {
		if end > start {
			return 100
		}
		return 0
	}
	return float64(end-start) / float64(start) * 100
}

func discoverContainers(ctx context.Context, project string, required []string) ([]containerTarget, error) {
	command := exec.CommandContext(ctx, "docker", "ps", "--filter", "label=com.docker.compose.project="+project, "--format", `{{.ID}}|{{.Label "com.docker.compose.service"}}`)
	output, err := command.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("Docker container discovery failed: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	found := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "|", 2)
		if len(parts) == 2 {
			found[parts[1]] = parts[0]
		}
	}
	targets := make([]containerTarget, 0, len(required))
	missing := make([]string, 0)
	for _, service := range required {
		id := found[service]
		if id == "" {
			missing = append(missing, service)
			continue
		}
		targets = append(targets, containerTarget{service: service, id: id})
	}
	if len(missing) > 0 {
		return targets, fmt.Errorf("required Docker services are not running: %s", strings.Join(missing, ", "))
	}
	return targets, nil
}

func inspectContainer(ctx context.Context, target containerTarget) (containerSample, error) {
	statsCommand := exec.CommandContext(ctx, "docker", "stats", "--no-stream", "--format", "{{json .}}", target.id)
	statsOutput, err := statsCommand.CombinedOutput()
	if err != nil {
		return containerSample{}, fmt.Errorf("docker stats failed for %s: %w (%s)", target.service, err, strings.TrimSpace(string(statsOutput)))
	}
	var stats map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(statsOutput))), &stats); err != nil {
		return containerSample{}, fmt.Errorf("docker stats returned invalid JSON for %s: %w", target.service, err)
	}
	memory, err := parseMemoryUsage(fmt.Sprint(stats["MemUsage"]))
	if err != nil {
		return containerSample{}, fmt.Errorf("docker memory parse failed for %s: %w", target.service, err)
	}
	pids, _ := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(stats["PIDs"])), 10, 64)
	healthCommand := exec.CommandContext(ctx, "docker", "inspect", "--format", `{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}`, target.id)
	healthOutput, err := healthCommand.CombinedOutput()
	if err != nil {
		return containerSample{}, fmt.Errorf("docker health inspect failed for %s: %w", target.service, err)
	}
	return containerSample{Service: target.service, ContainerID: target.id[:min(12, len(target.id))], MemoryBytes: memory, PIDs: pids, Health: strings.TrimSpace(string(healthOutput))}, nil
}

func parseMemoryUsage(raw string) (int64, error) {
	value := strings.TrimSpace(strings.SplitN(raw, "/", 2)[0])
	value = strings.ReplaceAll(value, " ", "")
	units := []struct {
		suffix string
		factor float64
	}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"GB", 1e9}, {"MB", 1e6}, {"kB", 1e3}, {"B", 1}}
	for _, unit := range units {
		if strings.HasSuffix(value, unit.suffix) {
			number, err := strconv.ParseFloat(strings.TrimSuffix(value, unit.suffix), 64)
			if err != nil {
				return 0, err
			}
			return int64(number * unit.factor), nil
		}
	}
	return 0, fmt.Errorf("unsupported memory value %q", raw)
}
