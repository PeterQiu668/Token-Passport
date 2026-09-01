package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type relayLease struct {
	secret       string
	recordID     string
	sessionToken string
	owned        bool
}

func acquireRelay(ctx context.Context, client *http.Client, cfg config) (relayLease, error) {
	if strings.TrimSpace(cfg.RelayKey) != "" {
		return relayLease{secret: strings.TrimSpace(cfg.RelayKey)}, nil
	}
	var session struct {
		Token string `json:"token"`
	}
	if err := doJSON(ctx, client, http.MethodPost, cfg.ControlURL+"/api/auth/session", "", map[string]any{"role": "owner"}, &session); err != nil {
		return relayLease{}, fmt.Errorf("create owner session: %w", err)
	}
	var relay struct {
		Secret   string `json:"secret"`
		RelayKey struct {
			ID string `json:"id"`
		} `json:"relay_key"`
	}
	if err := doJSON(ctx, client, http.MethodPost, cfg.ControlURL+"/api/relay-keys", session.Token, map[string]any{"name": "release0-load-test"}, &relay); err != nil {
		return relayLease{}, fmt.Errorf("create temporary Relay Key: %w", err)
	}
	if relay.Secret == "" || relay.RelayKey.ID == "" {
		return relayLease{}, fmt.Errorf("control API returned an incomplete Relay Key lease")
	}
	return relayLease{secret: relay.Secret, recordID: relay.RelayKey.ID, sessionToken: session.Token, owned: true}, nil
}

func (l relayLease) release(ctx context.Context, client *http.Client, controlURL string) error {
	if !l.owned || l.recordID == "" {
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, controlURL+"/api/relay-keys/"+l.recordID, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+l.sessionToken)
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Relay Key cleanup returned HTTP %d", response.StatusCode)
	}
	return nil
}

func doJSON(ctx context.Context, client *http.Client, method, endpoint, bearer string, body any, target any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(target)
}

func runNonStream(cfg config, client *http.Client, relay string, metrics *requestMetrics) {
	jobs := make(chan struct{}, cfg.Workers*2)
	var workers sync.WaitGroup
	for i := 0; i < cfg.Workers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for range jobs {
				executeRequest(cfg, client, relay, false, metrics)
			}
		}()
	}
	interval := time.Second / time.Duration(cfg.RPS)
	ticker := time.NewTicker(interval)
	deadline := time.NewTimer(cfg.Duration)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			close(jobs)
			workers.Wait()
			return
		case <-ticker.C:
			select {
			case jobs <- struct{}{}:
			default:
				started := time.Now()
				metrics.begin()
				metrics.finish(started, 0, 0, "scheduler_overflow")
			}
		}
	}
}

func runSSE(cfg config, client *http.Client, relay string, metrics *requestMetrics) {
	deadline := time.Now().Add(cfg.Duration)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := 0; i < cfg.Concurrency; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			if cfg.Quick {
				executeRequest(cfg, client, relay, true, metrics)
				return
			}
			for time.Now().Before(deadline) {
				executeRequest(cfg, client, relay, true, metrics)
			}
		}()
	}
	close(start)
	workers.Wait()
	if cfg.Quick {
		if remaining := time.Until(deadline); remaining > 0 {
			time.Sleep(remaining)
		}
	}
}

func executeRequest(cfg config, client *http.Client, relay string, stream bool, metrics *requestMetrics) {
	started := time.Now()
	metrics.begin()
	body, _ := json.Marshal(map[string]any{"model": "smart-auto", "input": "release zero load verification", "stream": stream})
	ctx, cancel := context.WithTimeout(context.Background(), cfg.RequestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.GatewayURL+"/v1/responses", bytes.NewReader(body))
	if err != nil {
		metrics.finish(started, 0, 0, "request_build")
		return
	}
	request.Header.Set("Authorization", "Bearer "+relay)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		metrics.finish(started, 0, 0, classifyNetworkError(err))
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		size, _ := io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		metrics.finish(started, response.StatusCode, size, "")
		return
	}
	if stream {
		scanner := bufio.NewScanner(io.LimitReader(response.Body, 16<<20))
		buffer := make([]byte, 64<<10)
		scanner.Buffer(buffer, 1<<20)
		var size int64
		terminal := false
		for scanner.Scan() {
			line := scanner.Text()
			size += int64(len(line) + 1)
			if strings.Contains(line, "response.completed") {
				terminal = true
			}
		}
		if err := scanner.Err(); err != nil {
			metrics.finish(started, response.StatusCode, size, "sse_read")
			return
		}
		if !terminal {
			metrics.finish(started, response.StatusCode, size, "sse_terminal_missing")
			return
		}
		metrics.finish(started, response.StatusCode, size, "")
		return
	}
	var payload struct {
		ID string `json:"id"`
	}
	limited := io.LimitReader(response.Body, 16<<20)
	counting := &countingReader{reader: limited}
	if err := json.NewDecoder(counting).Decode(&payload); err != nil {
		metrics.finish(started, response.StatusCode, counting.bytes, "json_decode")
		return
	}
	if payload.ID == "" {
		metrics.finish(started, response.StatusCode, counting.bytes, "response_id_missing")
		return
	}
	metrics.finish(started, response.StatusCode, counting.bytes, "")
}

type countingReader struct {
	reader io.Reader
	bytes  int64
}

func (r *countingReader) Read(buffer []byte) (int, error) {
	read, err := r.reader.Read(buffer)
	r.bytes += int64(read)
	return read, err
}

func classifyNetworkError(err error) string {
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "deadline exceeded") || strings.Contains(message, "timeout"):
		return "request_timeout"
	case strings.Contains(message, "connection refused"):
		return "connection_refused"
	case strings.Contains(message, "connection reset"):
		return "connection_reset"
	default:
		return "network_error"
	}
}
