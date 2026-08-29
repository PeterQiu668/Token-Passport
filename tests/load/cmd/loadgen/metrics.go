package main

import (
	"math"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const maxLatencyMilliseconds = 60000

type requestMetrics struct {
	total       atomic.Uint64
	succeeded   atomic.Uint64
	failed      atomic.Uint64
	bytes       atomic.Uint64
	inFlight    atomic.Int64
	maxInFlight atomic.Int64
	latency     [maxLatencyMilliseconds + 1]atomic.Uint64
	mu          sync.Mutex
	status      map[string]uint64
	errors      map[string]uint64
}

func newRequestMetrics() *requestMetrics {
	return &requestMetrics{status: make(map[string]uint64), errors: make(map[string]uint64)}
}

func (m *requestMetrics) begin() {
	current := m.inFlight.Add(1)
	for {
		maximum := m.maxInFlight.Load()
		if current <= maximum || m.maxInFlight.CompareAndSwap(maximum, current) {
			break
		}
	}
}

func (m *requestMetrics) finish(started time.Time, status int, size int64, kind string) {
	m.inFlight.Add(-1)
	m.total.Add(1)
	if size > 0 {
		m.bytes.Add(uint64(size))
	}
	milliseconds := time.Since(started).Milliseconds()
	if milliseconds < 0 {
		milliseconds = 0
	}
	if milliseconds > maxLatencyMilliseconds {
		milliseconds = maxLatencyMilliseconds
	}
	m.latency[milliseconds].Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if status > 0 {
		m.status[strconv.Itoa(status)]++
	}
	if kind == "" && status >= 200 && status < 300 {
		m.succeeded.Add(1)
		return
	}
	m.failed.Add(1)
	if kind == "" {
		kind = "http_status_" + strconv.Itoa(status)
	}
	m.errors[kind]++
}

func (m *requestMetrics) percentile(percent float64) int64 {
	total := m.total.Load()
	if total == 0 {
		return 0
	}
	target := uint64(math.Ceil(float64(total) * percent))
	var seen uint64
	for i := range m.latency {
		seen += m.latency[i].Load()
		if seen >= target {
			return int64(i)
		}
	}
	return maxLatencyMilliseconds
}

func (m *requestMetrics) maxLatency() int64 {
	for i := len(m.latency) - 1; i >= 0; i-- {
		if m.latency[i].Load() > 0 {
			return int64(i)
		}
	}
	return 0
}

func (m *requestMetrics) snapshot() requestSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := make(map[string]uint64, len(m.status))
	for key, value := range m.status {
		status[key] = value
	}
	errors := make(map[string]uint64, len(m.errors))
	for key, value := range m.errors {
		errors[key] = value
	}
	total := m.total.Load()
	failed := m.failed.Load()
	errorRate := 0.0
	if total > 0 {
		errorRate = float64(failed) / float64(total)
	}
	return requestSummary{
		Total: total, Succeeded: m.succeeded.Load(), Failed: failed, ErrorRate: errorRate,
		BytesRead: m.bytes.Load(), MaxInFlight: m.maxInFlight.Load(), StatusCodes: status,
		Errors: errors, Latency: latencySummary{P50Milliseconds: m.percentile(.50), P95Milliseconds: m.percentile(.95), P99Milliseconds: m.percentile(.99), MaxMilliseconds: m.maxLatency()},
	}
}

type latencySummary struct {
	P50Milliseconds int64 `json:"p50_ms"`
	P95Milliseconds int64 `json:"p95_ms"`
	P99Milliseconds int64 `json:"p99_ms"`
	MaxMilliseconds int64 `json:"max_ms"`
}

type requestSummary struct {
	Total       uint64            `json:"total"`
	Succeeded   uint64            `json:"succeeded"`
	Failed      uint64            `json:"failed"`
	ErrorRate   float64           `json:"error_rate"`
	BytesRead   uint64            `json:"bytes_read"`
	MaxInFlight int64             `json:"max_in_flight"`
	StatusCodes map[string]uint64 `json:"status_codes"`
	Errors      map[string]uint64 `json:"errors"`
	Latency     latencySummary    `json:"latency"`
}

func sortedViolations(values []string) []string {
	sort.Strings(values)
	return values
}
