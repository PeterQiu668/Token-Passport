package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type redisQuota struct {
	client *redis.Client
	prefix string
}

type redisQuotaState struct {
	Remaining int64
	Reserved  int64
	Version   int64
}

var reserveScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then redis.call('HSETNX', KEYS[1], 'version', 0) end
local expired = redis.call('ZRANGEBYSCORE', KEYS[3], '-inf', ARGV[5])
local reaped = 0
for _, id in ipairs(expired) do
  local rkey = ARGV[9] .. id
  local state = redis.call('HGET', rkey, 'state')
  if state == 'reserved' or state == 'dispatched' then
    local amount = tonumber(redis.call('HGET', rkey, 'amount') or '0')
    redis.call('HINCRBY', KEYS[1], 'reserved', -amount)
    redis.call('HSET', rkey, 'state', 'expired')
    reaped = reaped + 1
  end
  redis.call('ZREM', KEYS[3], id)
end
if reaped > 0 then redis.call('HINCRBY', KEYS[1], 'version', reaped) end
if redis.call('EXISTS', KEYS[1]) == 0 then return {'NO_QUOTA'} end
local existing = redis.call('HGET', KEYS[2], ARGV[1])
if existing then
  local existingKey = ARGV[9] .. existing
  if redis.call('EXISTS', existingKey) == 1 then
    local amount = tonumber(redis.call('HGET', existingKey, 'amount') or '0')
    local dimension = redis.call('HGET', existingKey, 'dimension')
    if amount ~= tonumber(ARGV[3]) or dimension ~= ARGV[4] then return {'CONFLICT'} end
    return {'EXISTING', existing, redis.call('HGET', KEYS[1], 'remaining'), redis.call('HGET', KEYS[1], 'reserved'), redis.call('HGET', KEYS[1], 'version')}
  end
  redis.call('HDEL', KEYS[2], ARGV[1])
end
local remaining = tonumber(redis.call('HGET', KEYS[1], 'remaining') or '-1')
local reserved = tonumber(redis.call('HGET', KEYS[1], 'reserved') or '0')
local amount = tonumber(ARGV[3])
if remaining < 0 or remaining - reserved < amount then return {'QUOTA'} end
redis.call('HINCRBY', KEYS[1], 'reserved', amount)
redis.call('HSET', KEYS[4],
  'id', ARGV[2], 'request_id', ARGV[1], 'amount', ARGV[3],
  'dimension', ARGV[4], 'expires_at', ARGV[6], 'tenant_id', ARGV[7],
  'user_id', ARGV[8], 'state', 'reserved')
redis.call('HSET', KEYS[2], ARGV[1], ARGV[2])
redis.call('ZADD', KEYS[3], ARGV[6], ARGV[2])
local version = redis.call('HINCRBY', KEYS[1], 'version', 1)
return {'OK', ARGV[2], tostring(remaining), tostring(reserved + amount), tostring(version)}
`)

var transitionScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 or redis.call('EXISTS', KEYS[2]) == 0 then return {'NOT_FOUND'} end
redis.call('HSETNX', KEYS[1], 'version', 0)
if redis.call('HGET', KEYS[2], 'tenant_id') ~= ARGV[4] or redis.call('HGET', KEYS[2], 'user_id') ~= ARGV[5] then return {'NOT_FOUND'} end
local state = redis.call('HGET', KEYS[2], 'state')
local amount = tonumber(redis.call('HGET', KEYS[2], 'amount') or '0')
local remaining = tonumber(redis.call('HGET', KEYS[1], 'remaining') or '-1')
local reserved = tonumber(redis.call('HGET', KEYS[1], 'reserved') or '0')
local expires = tonumber(redis.call('HGET', KEYS[2], 'expires_at') or '0')
if (state == 'reserved' or state == 'dispatched') and expires <= tonumber(ARGV[1]) then
  reserved = reserved - amount
  redis.call('HINCRBY', KEYS[1], 'reserved', -amount)
  redis.call('HSET', KEYS[2], 'state', 'expired')
  redis.call('ZREM', KEYS[3], redis.call('HGET', KEYS[2], 'id'))
  redis.call('HINCRBY', KEYS[1], 'version', 1)
  state = 'expired'
end
local target = ARGV[2]
if state == target then return {'OK', state, tostring(remaining), tostring(reserved), redis.call('HGET', KEYS[1], 'version')} end
local valid = (state == 'reserved' and (target == 'dispatched' or target == 'settled' or target == 'released' or target == 'expired'))
  or (state == 'dispatched' and (target == 'settled' or target == 'released' or target == 'expired'))
if not valid then return {'CONFLICT', state} end
if target == 'settled' then
  local actual = tonumber(ARGV[3])
  if actual < 0 or actual > amount or remaining < actual then return {'INVALID'} end
  remaining = remaining - actual
  reserved = reserved - amount
  redis.call('HINCRBY', KEYS[1], 'remaining', -actual)
  redis.call('HINCRBY', KEYS[1], 'reserved', -amount)
  redis.call('HSET', KEYS[2], 'settled_at', ARGV[1])
elseif target == 'released' or target == 'expired' then
  reserved = reserved - amount
  redis.call('HINCRBY', KEYS[1], 'reserved', -amount)
end
redis.call('HSET', KEYS[2], 'state', target)
if target ~= 'dispatched' then redis.call('ZREM', KEYS[3], redis.call('HGET', KEYS[2], 'id')) end
local version = redis.call('HINCRBY', KEYS[1], 'version', 1)
return {'OK', target, tostring(remaining), tostring(reserved), tostring(version)}
`)

var readQuotaScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then return {'NOT_FOUND'} end
redis.call('HSETNX', KEYS[1], 'version', 0)
local expired = redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', ARGV[1])
local reaped = 0
for _, id in ipairs(expired) do
  local rkey = ARGV[2] .. id
  local state = redis.call('HGET', rkey, 'state')
  if state == 'reserved' or state == 'dispatched' then
    local amount = tonumber(redis.call('HGET', rkey, 'amount') or '0')
    redis.call('HINCRBY', KEYS[1], 'reserved', -amount)
    redis.call('HSET', rkey, 'state', 'expired')
    reaped = reaped + 1
  end
  redis.call('ZREM', KEYS[2], id)
end
if reaped > 0 then redis.call('HINCRBY', KEYS[1], 'version', reaped) end
return {'OK', redis.call('HGET', KEYS[1], 'remaining'), redis.call('HGET', KEYS[1], 'reserved'), redis.call('HGET', KEYS[1], 'version')}
`)

var setQuotaScript = redis.NewScript(`
local reserved = tonumber(redis.call('HGET', KEYS[1], 'reserved') or ARGV[2])
redis.call('HSETNX', KEYS[1], 'version', 0)
redis.call('HSET', KEYS[1], 'remaining', ARGV[1], 'reserved', reserved)
return redis.call('HINCRBY', KEYS[1], 'version', 1)
`)

func newRedisQuota(client *redis.Client, prefix string) *redisQuota {
	if prefix == "" {
		prefix = "tp:r0"
	}
	return &redisQuota{client: client, prefix: prefix}
}

func (r *redisQuota) quotaKey(connectionID, dimension string) string {
	return r.prefix + ":quota:" + connectionID + ":" + dimension
}

func (r *redisQuota) indexKey(connectionID, dimension string) string {
	return r.prefix + ":reservation-index:" + connectionID + ":" + dimension
}

func (r *redisQuota) expiryKey(connectionID, dimension string) string {
	return r.prefix + ":reservation-expiry:" + connectionID + ":" + dimension
}

func (r *redisQuota) reservationPrefix() string { return r.prefix + ":reservation:" }

func (r *redisQuota) reservationKey(id string) string { return r.reservationPrefix() + id }

func (r *redisQuota) setQuota(ctx context.Context, snapshot QuotaSnapshot) error {
	if snapshot.Remaining == nil {
		return errInvalid
	}
	return setQuotaScript.Run(ctx, r.client, []string{r.quotaKey(snapshot.ConnectionID, snapshot.Dimension)},
		*snapshot.Remaining, snapshot.Reserved).Err()
}

func (r *redisQuota) reserve(ctx context.Context, owner OwnerRef, reservation Reservation) (string, redisQuotaState, error) {
	keys := []string{
		r.quotaKey(reservation.ConnectionID, reservation.Dimension),
		r.indexKey(reservation.ConnectionID, reservation.Dimension),
		r.expiryKey(reservation.ConnectionID, reservation.Dimension),
		r.reservationKey(reservation.ID),
	}
	result, err := reserveScript.Run(ctx, r.client, keys,
		reservation.RequestID, reservation.ID, reservation.Amount, reservation.Dimension,
		time.Now().UTC().UnixMilli(), reservation.ExpiresAt.UnixMilli(), owner.TenantID, owner.UserID,
		r.reservationPrefix()).Slice()
	if err != nil {
		return "", redisQuotaState{}, err
	}
	code := stringValue(result, 0)
	switch code {
	case "OK", "EXISTING":
		remaining, parseErr := int64Value(result, 2)
		if parseErr != nil {
			return "", redisQuotaState{}, parseErr
		}
		reserved, parseErr := int64Value(result, 3)
		if parseErr != nil {
			return "", redisQuotaState{}, parseErr
		}
		version, parseErr := int64Value(result, 4)
		if parseErr != nil {
			return "", redisQuotaState{}, parseErr
		}
		return stringValue(result, 1), redisQuotaState{Remaining: remaining, Reserved: reserved, Version: version}, nil
	case "NO_QUOTA":
		return "", redisQuotaState{}, errNotFound
	case "QUOTA":
		return "", redisQuotaState{}, errQuota
	case "CONFLICT":
		return "", redisQuotaState{}, errConflict
	default:
		return "", redisQuotaState{}, fmt.Errorf("unexpected Redis reserve result %q", code)
	}
}

func (r *redisQuota) transition(ctx context.Context, owner OwnerRef, reservation Reservation, target string, actual int64) (redisQuotaState, string, error) {
	keys := []string{
		r.quotaKey(reservation.ConnectionID, reservation.Dimension),
		r.reservationKey(reservation.ID),
		r.expiryKey(reservation.ConnectionID, reservation.Dimension),
	}
	result, err := transitionScript.Run(ctx, r.client, keys,
		time.Now().UTC().UnixMilli(), target, actual, owner.TenantID, owner.UserID).Slice()
	if err != nil {
		return redisQuotaState{}, "", err
	}
	code := stringValue(result, 0)
	if code != "OK" {
		switch code {
		case "NOT_FOUND":
			return redisQuotaState{}, "", errNotFound
		case "CONFLICT":
			return redisQuotaState{}, stringValue(result, 1), errConflict
		case "INVALID":
			return redisQuotaState{}, "", errInvalid
		default:
			return redisQuotaState{}, "", fmt.Errorf("unexpected Redis transition result %q", code)
		}
	}
	remaining, err := int64Value(result, 2)
	if err != nil {
		return redisQuotaState{}, "", err
	}
	reserved, err := int64Value(result, 3)
	if err != nil {
		return redisQuotaState{}, "", err
	}
	version, err := int64Value(result, 4)
	if err != nil {
		return redisQuotaState{}, "", err
	}
	return redisQuotaState{Remaining: remaining, Reserved: reserved, Version: version}, stringValue(result, 1), nil
}

func (r *redisQuota) read(ctx context.Context, connectionID, dimension string) (redisQuotaState, error) {
	result, err := readQuotaScript.Run(ctx, r.client,
		[]string{r.quotaKey(connectionID, dimension), r.expiryKey(connectionID, dimension)},
		time.Now().UTC().UnixMilli(), r.reservationPrefix()).Slice()
	if err != nil {
		return redisQuotaState{}, err
	}
	if stringValue(result, 0) == "NOT_FOUND" {
		return redisQuotaState{}, errNotFound
	}
	remaining, err := int64Value(result, 1)
	if err != nil {
		return redisQuotaState{}, err
	}
	reserved, err := int64Value(result, 2)
	if err != nil {
		return redisQuotaState{}, err
	}
	version, err := int64Value(result, 3)
	if err != nil {
		return redisQuotaState{}, err
	}
	return redisQuotaState{Remaining: remaining, Reserved: reserved, Version: version}, nil
}

func stringValue(values []any, index int) string {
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

func int64Value(values []any, index int) (int64, error) {
	value := stringValue(values, index)
	if value == "" {
		return 0, errors.New("missing integer in Redis result")
	}
	return strconv.ParseInt(value, 10, 64)
}
