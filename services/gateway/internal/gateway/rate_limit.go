package gateway

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

var rateWindowScript = redis.NewScript(`
local now = tonumber(ARGV[1])
local denied = 0
local denied_retry = -1
local currents = {}
local resets = {}
for i = 1, #KEYS do
  local offset = 2 + ((i - 1) * 3)
  local amount = tonumber(ARGV[offset])
  local capacity = tonumber(ARGV[offset + 1])
  local window = tonumber(ARGV[offset + 2])
  local current = tonumber(redis.call('HGET', KEYS[i], 'count') or '0')
  local reset = tonumber(redis.call('HGET', KEYS[i], 'reset_at') or '0')
  if reset <= now then
    current = 0
    reset = now + window
  end
  currents[i] = current
  resets[i] = reset
  if current + amount > capacity then
    local retry = reset - now
    if retry > denied_retry then
      denied = i
      denied_retry = retry
    end
  end
end
if denied > 0 then
  return {'DENIED', tostring(denied), tostring(currents[denied]), tostring(resets[denied])}
end
for i = 1, #KEYS do
  local offset = 2 + ((i - 1) * 3)
  local amount = tonumber(ARGV[offset])
  local window = tonumber(ARGV[offset + 2])
  redis.call('HSET', KEYS[i], 'count', currents[i] + amount, 'reset_at', resets[i])
  redis.call('PEXPIRE', KEYS[i], window * 2)
end
return {'OK'}
`)

var acquireConcurrencyScript = redis.NewScript(`
local lease = ARGV[1]
local now = tonumber(ARGV[2])
local expires = tonumber(ARGV[3])
local denied = 0
local denied_retry = -1
for i = 1, #KEYS do
  redis.call('ZREMRANGEBYSCORE', KEYS[i], '-inf', now)
  local limit = tonumber(ARGV[3 + i])
  if redis.call('ZCARD', KEYS[i]) >= limit then
    local first = redis.call('ZRANGE', KEYS[i], 0, 0, 'WITHSCORES')
    local retry = 1000
    if #first >= 2 then retry = math.max(1, tonumber(first[2]) - now) end
    if retry > denied_retry then
      denied = i
      denied_retry = retry
    end
  end
end
if denied > 0 then return {'DENIED', tostring(denied), tostring(denied_retry)} end
for i = 1, #KEYS do
  redis.call('ZADD', KEYS[i], expires, lease)
  redis.call('PEXPIRE', KEYS[i], math.max(1000, expires - now + 30000))
end
return {'OK'}
`)

var renewConcurrencyScript = redis.NewScript(`
local lease = ARGV[1]
local expires = tonumber(ARGV[2])
local ttl = tonumber(ARGV[3])
for i = 1, #KEYS do
  if redis.call('ZSCORE', KEYS[i], lease) == false then return {'MISSING', tostring(i)} end
end
for i = 1, #KEYS do
  redis.call('ZADD', KEYS[i], expires, lease)
  redis.call('PEXPIRE', KEYS[i], ttl)
end
return {'OK'}
`)

var releaseConcurrencyScript = redis.NewScript(`
for i = 1, #KEYS do redis.call('ZREM', KEYS[i], ARGV[1]) end
return {'OK'}
`)

type admissionLimiter interface {
	Health(context.Context) error
	Check(context.Context, limitSubject, map[string]bool) (*limitDecision, error)
	Acquire(context.Context, limitSubject, map[string]bool, bool) (admissionLease, *limitDecision, error)
	Close() error
}

type admissionLease interface {
	Context() context.Context
	Release(context.Context) error
}

type redisLimiter struct {
	client           *redis.Client
	environment      string
	digestKey        []byte
	policies         []RateLimitPolicy
	operationTimeout time.Duration
	leaseDuration    time.Duration
	globalLimit      int64
}

func newRedisLimiter(cfg Config) *redisLimiter {
	client := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddress, Password: cfg.RedisPassword,
		DialTimeout: 2 * time.Second, ReadTimeout: cfg.RedisOperationTimeout,
		WriteTimeout: cfg.RedisOperationTimeout, PoolTimeout: 2 * time.Second,
	})
	return &redisLimiter{
		client: client, environment: cfg.Environment, digestKey: append([]byte(nil), cfg.RateLimitDigestKey...),
		policies: append([]RateLimitPolicy(nil), cfg.RateLimitPolicies...), operationTimeout: cfg.RedisOperationTimeout,
		leaseDuration: cfg.ConcurrencyLeaseDuration, globalLimit: cfg.GlobalConcurrencyLimit,
	}
}

func (l *redisLimiter) Close() error { return l.client.Close() }

func (l *redisLimiter) Health(ctx context.Context) error {
	opCtx, cancel := l.operationContext(ctx)
	defer cancel()
	return l.client.Ping(opCtx).Err()
}

func (l *redisLimiter) Check(ctx context.Context, subject limitSubject, scopes map[string]bool) (*limitDecision, error) {
	policies := l.matching(subject, scopes, map[string]bool{"requests": true, "request_bytes": true})
	if len(policies) == 0 {
		return &limitDecision{Allowed: true}, nil
	}
	keys := make([]string, len(policies))
	args := make([]any, 1, 1+len(policies)*3)
	args[0] = time.Now().UnixMilli()
	evaluated := make([]string, len(policies))
	for index, policy := range policies {
		keys[index] = policy.Key
		args = append(args, policy.Amount, policy.Policy.Limit+policy.Policy.Burst, policy.Policy.WindowSeconds*1000)
		evaluated[index] = policy.Policy.ID
	}
	opCtx, cancel := l.operationContext(ctx)
	defer cancel()
	result, err := rateWindowScript.Run(opCtx, l.client, keys, args...).Slice()
	if err != nil {
		return nil, err
	}
	if stringResult(result, 0) == "OK" {
		return &limitDecision{Allowed: true, Evaluated: evaluated}, nil
	}
	index, err := intResult(result, 1)
	if err != nil || index < 1 || index > int64(len(policies)) {
		return nil, fmt.Errorf("invalid Redis rate limit result")
	}
	selected := policies[index-1]
	current, _ := intResult(result, 2)
	resetAt, _ := intResult(result, 3)
	retry := resetAt - time.Now().UnixMilli()
	if retry < 1 {
		retry = 1
	}
	return &limitDecision{
		Allowed: false, Policy: selected.Policy, Current: current,
		Remaining: 0, RetryAfterMS: retry, Reason: "rate_limit_exceeded", Evaluated: evaluated,
	}, nil
}

func (l *redisLimiter) Acquire(ctx context.Context, subject limitSubject, scopes map[string]bool, includeGlobal bool) (admissionLease, *limitDecision, error) {
	metrics := map[string]bool{"concurrent": true}
	if subject.Stream {
		metrics["sse_concurrent"] = true
	}
	matched := l.matching(subject, scopes, metrics)
	effective := make(map[string]keyedPolicy)
	for _, candidate := range matched {
		scopeValue := subject.scopeValue(candidate.Policy.Scope)
		candidate.Key = l.concurrencyKey(subject.TenantID, candidate.Policy.Scope, scopeValue)
		if current, ok := effective[candidate.Key]; !ok || stricterPolicy(candidate.Policy, current.Policy) {
			effective[candidate.Key] = candidate
		}
	}
	if includeGlobal && l.globalLimit > 0 {
		policy := RateLimitPolicy{ID: "gateway-global-concurrency", TenantID: "*", Scope: "tenant", Metric: "concurrent", Limit: l.globalLimit, WindowSeconds: 60, Enabled: true, Version: 1}
		key := l.concurrencyKey("_global", "global", "all")
		effective[key] = keyedPolicy{Policy: policy, Key: key, Amount: 1}
	}
	policies := make([]keyedPolicy, 0, len(effective))
	for _, policy := range effective {
		policies = append(policies, policy)
	}
	if len(policies) == 0 {
		return noopLease{ctx: ctx}, &limitDecision{Allowed: true}, nil
	}
	sortKeyedPolicies(policies)
	leaseID := newRequestID()
	now := time.Now()
	expires := now.Add(l.leaseDuration)
	keys := make([]string, len(policies))
	args := make([]any, 0, 3+len(policies))
	args = append(args, leaseID, now.UnixMilli(), expires.UnixMilli())
	evaluated := make([]string, len(policies))
	for index, policy := range policies {
		keys[index] = policy.Key
		args = append(args, policy.Policy.Limit+policy.Policy.Burst)
		evaluated[index] = policy.Policy.ID
	}
	opCtx, cancel := l.operationContext(ctx)
	result, err := acquireConcurrencyScript.Run(opCtx, l.client, keys, args...).Slice()
	cancel()
	if err != nil {
		return nil, nil, err
	}
	if stringResult(result, 0) != "OK" {
		index, parseErr := intResult(result, 1)
		if parseErr != nil || index < 1 || index > int64(len(policies)) {
			return nil, nil, fmt.Errorf("invalid Redis concurrency result")
		}
		retry, _ := intResult(result, 2)
		return nil, &limitDecision{Allowed: false, Policy: policies[index-1].Policy, RetryAfterMS: retry, Reason: "concurrency_limit_exceeded", Evaluated: evaluated}, nil
	}
	leaseCtx, leaseCancel := context.WithCancel(ctx)
	lease := &redisAdmissionLease{
		limiter: l, keys: keys, id: leaseID, ctx: leaseCtx, cancel: leaseCancel,
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	go lease.renew()
	return lease, &limitDecision{Allowed: true, Evaluated: evaluated}, nil
}

func sortKeyedPolicies(policies []keyedPolicy) {
	for i := 1; i < len(policies); i++ {
		for j := i; j > 0 && policies[j].Policy.ID < policies[j-1].Policy.ID; j-- {
			policies[j], policies[j-1] = policies[j-1], policies[j]
		}
	}
}

func (l *redisLimiter) operationContext(parent context.Context) (context.Context, context.CancelFunc) {
	timeout := l.operationTimeout
	if timeout <= 0 {
		timeout = 750 * time.Millisecond
	}
	return context.WithTimeout(parent, timeout)
}

type noopLease struct{ ctx context.Context }

func (l noopLease) Context() context.Context    { return l.ctx }
func (noopLease) Release(context.Context) error { return nil }

type redisAdmissionLease struct {
	limiter *redisLimiter
	keys    []string
	id      string
	ctx     context.Context
	cancel  context.CancelFunc
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	err     error
}

func (l *redisAdmissionLease) Context() context.Context { return l.ctx }

func (l *redisAdmissionLease) renew() {
	defer close(l.done)
	interval := l.limiter.leaseDuration / 3
	if interval < time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-l.stop:
			return
		case <-ticker.C:
			expires := time.Now().Add(l.limiter.leaseDuration)
			opCtx, cancel := l.limiter.operationContext(context.Background())
			result, err := renewConcurrencyScript.Run(opCtx, l.limiter.client, l.keys, l.id, expires.UnixMilli(), (l.limiter.leaseDuration + 30*time.Second).Milliseconds()).Slice()
			cancel()
			if err != nil || stringResult(result, 0) != "OK" {
				l.err = errors.New("concurrency lease renewal failed")
				l.cancel()
				return
			}
		}
	}
}

func (l *redisAdmissionLease) Release(ctx context.Context) error {
	l.once.Do(func() {
		close(l.stop)
		<-l.done
		l.cancel()
		opCtx, cancel := l.limiter.operationContext(ctx)
		defer cancel()
		if err := releaseConcurrencyScript.Run(opCtx, l.limiter.client, l.keys, l.id).Err(); err != nil {
			l.err = err
		}
	})
	return l.err
}

func stringResult(values []any, index int) string {
	if index >= len(values) || values[index] == nil {
		return ""
	}
	switch value := values[index].(type) {
	case string:
		return value
	case []byte:
		return string(value)
	default:
		return fmt.Sprint(value)
	}
}

func intResult(values []any, index int) (int64, error) {
	return strconv.ParseInt(stringResult(values, index), 10, 64)
}
