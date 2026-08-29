package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

type client struct {
	baseURL string
	token   string
	http    *http.Client
	tenant  string
	user    string
}

type reservation struct {
	ID string `json:"id"`
}

type report struct {
	SchemaVersion string          `json:"schema_version"`
	StartedAt     time.Time       `json:"started_at"`
	FinishedAt    time.Time       `json:"finished_at"`
	Workers       int             `json:"workers"`
	Amount        int64           `json:"amount_per_request"`
	Limit         int64           `json:"quota_limit"`
	ReservedOK    int64           `json:"reservations_succeeded"`
	QuotaBlocked  int64           `json:"quota_blocked"`
	Unexpected    int64           `json:"unexpected_failures"`
	SettledOK     int64           `json:"settlements_succeeded"`
	Remaining     int64           `json:"final_remaining"`
	Reserved      int64           `json:"final_reserved"`
	Passed        bool            `json:"passed"`
	Checks        map[string]bool `json:"checks"`
}

func main() {
	controlURL := flag.String("control-url", "http://127.0.0.1:18081", "control API URL")
	output := flag.String("output", "", "JSON report path")
	workers := flag.Int("workers", 200, "concurrent reservations")
	amount := flag.Int64("amount", 10, "tokens per reservation")
	limit := flag.Int64("limit", 1000, "quota limit")
	flag.Parse()
	internalToken := os.Getenv("TP_INTERNAL_SERVICE_TOKEN")
	if internalToken == "" {
		fatal("TP_INTERNAL_SERVICE_TOKEN is required")
	}
	started := time.Now().UTC()
	c := &client{baseURL: *controlURL, token: internalToken, http: &http.Client{Timeout: 20 * time.Second}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	session, err := c.session(ctx)
	if err != nil {
		fatal(err.Error())
	}
	connectionID, err := c.createConnection(ctx, session)
	if err != nil {
		fatal(err.Error())
	}
	defer c.revokeConnection(context.Background(), session, connectionID)
	if err := c.putQuota(ctx, connectionID, *limit); err != nil {
		fatal(err.Error())
	}

	var succeeded, blocked, unexpected, settled atomic.Int64
	reservations := make(chan string, *workers)
	var wg sync.WaitGroup
	ready := make(chan struct{})
	for i := 0; i < *workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-ready
			id, status, reserveErr := c.reserve(ctx, connectionID, fmt.Sprintf("quota-race-%d-%d", started.UnixNano(), index), *amount)
			if reserveErr == nil {
				succeeded.Add(1)
				reservations <- id
				return
			}
			if status == http.StatusTooManyRequests {
				blocked.Add(1)
				return
			}
			unexpected.Add(1)
		}(i)
	}
	close(ready)
	wg.Wait()
	close(reservations)

	for id := range reservations {
		wg.Add(1)
		go func(reservationID string) {
			defer wg.Done()
			if err := c.settle(ctx, reservationID, *amount); err == nil {
				settled.Add(1)
			} else {
				unexpected.Add(1)
			}
		}(id)
	}
	wg.Wait()
	remaining, reserved, err := c.routeQuota(ctx, connectionID)
	if err != nil {
		fatal(err.Error())
	}
	expectedSuccess := *limit / *amount
	result := report{
		SchemaVersion: "release0-quota-race-v1", StartedAt: started, FinishedAt: time.Now().UTC(),
		Workers: *workers, Amount: *amount, Limit: *limit, ReservedOK: succeeded.Load(),
		QuotaBlocked: blocked.Load(), Unexpected: unexpected.Load(), SettledOK: settled.Load(),
		Remaining: remaining, Reserved: reserved,
		Checks: map[string]bool{
			"exact_success_count": succeeded.Load() == expectedSuccess,
			"all_excess_blocked":  blocked.Load() == int64(*workers)-expectedSuccess,
			"all_success_settled": settled.Load() == expectedSuccess,
			"no_unexpected_error": unexpected.Load() == 0,
			"ledger_consistent":   remaining == 0 && reserved == 0,
		},
	}
	result.Passed = true
	for _, passed := range result.Checks {
		result.Passed = result.Passed && passed
	}
	payload, _ := json.MarshalIndent(result, "", "  ")
	if *output != "" {
		if err := os.MkdirAll(filepath.Dir(*output), 0o755); err != nil {
			fatal(err.Error())
		}
		if err := os.WriteFile(*output, payload, 0o600); err != nil {
			fatal(err.Error())
		}
	}
	fmt.Println(string(payload))
	if !result.Passed {
		os.Exit(1)
	}
}

func (c *client) do(ctx context.Context, method, path, bearer string, body any, output any) (int, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if c.tenant != "" {
		req.Header.Set("X-Internal-Service-Token", c.token)
		req.Header.Set("X-Token-Passport-Tenant-ID", c.tenant)
		req.Header.Set("X-Token-Passport-User-ID", c.user)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("%s %s returned %d", method, path, resp.StatusCode)
	}
	if output != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, output); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func (c *client) session(ctx context.Context) (string, error) {
	var response struct {
		Token    string `json:"token"`
		Identity struct {
			TenantID string `json:"tenant_id"`
			UserID   string `json:"user_id"`
		} `json:"identity"`
	}
	_, err := c.do(ctx, http.MethodPost, "/api/auth/session", "", map[string]any{"role": "owner"}, &response)
	if err == nil {
		c.tenant, c.user = response.Identity.TenantID, response.Identity.UserID
	}
	return response.Token, err
}

func (c *client) createConnection(ctx context.Context, session string) (string, error) {
	var connection struct {
		ID string `json:"id"`
	}
	_, err := c.do(ctx, http.MethodPost, "/api/passport/connections", session, map[string]any{
		"provider_id": "mock-free", "name": "Atomic quota acceptance", "credential": "quota_race_mock_only",
		"authorization_scope": "member_owned", "pooling_allowed": false,
	}, &connection)
	if err != nil {
		return "", err
	}
	_, err = c.do(ctx, http.MethodPost, "/api/passport/connections/"+connection.ID+"/verify", session, nil, &connection)
	return connection.ID, err
}

func (c *client) revokeConnection(ctx context.Context, session, id string) {
	_, _ = c.do(ctx, http.MethodDelete, "/api/passport/connections/"+id, session, nil, nil)
}

func (c *client) putQuota(ctx context.Context, connectionID string, limit int64) error {
	body := map[string]any{"tenant_id": c.tenant, "user_id": c.user, "snapshot": map[string]any{
		"connection_id": connectionID, "quota_type": "always_free", "dimension": "tokens",
		"remaining": limit, "limit_value": limit, "reserved": 0, "confidence": "measured", "source_url": "mock://quota-race",
	}}
	_, err := c.do(ctx, http.MethodPost, "/internal/v1/quota-snapshots", "", body, nil)
	return err
}

func (c *client) reserve(ctx context.Context, connectionID, requestID string, amount int64) (string, int, error) {
	var item reservation
	status, err := c.do(ctx, http.MethodPost, "/internal/v1/reservations", "", map[string]any{
		"tenant_id": c.tenant, "user_id": c.user, "request_id": requestID, "connection_id": connectionID,
		"dimension": "tokens", "amount": amount, "ttl_seconds": 60,
	}, &item)
	return item.ID, status, err
}

func (c *client) settle(ctx context.Context, id string, actual int64) error {
	_, err := c.do(ctx, http.MethodPost, "/internal/v1/reservations/"+id+"/settle", "", map[string]any{
		"tenant_id": c.tenant, "user_id": c.user, "actual_amount": actual,
	}, nil)
	return err
}

func (c *client) routeQuota(ctx context.Context, connectionID string) (int64, int64, error) {
	var response struct {
		Data []struct {
			ConnectionID string `json:"connection_id"`
			Quota        struct {
				Remaining int64 `json:"remaining"`
				Reserved  int64 `json:"reserved"`
			} `json:"quota"`
		} `json:"data"`
	}
	_, err := c.do(ctx, http.MethodGet, "/internal/v1/routes/candidates", "", nil, &response)
	if err != nil {
		return 0, 0, err
	}
	for _, item := range response.Data {
		if item.ConnectionID == connectionID {
			return item.Quota.Remaining, item.Quota.Reserved, nil
		}
	}
	return 0, 0, fmt.Errorf("test connection absent from route candidates")
}

func fatal(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
