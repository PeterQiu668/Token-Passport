package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

const maxProviderErrorBodyBytes = 64 << 10

type providerExecution struct {
	Response *http.Response
	Metadata ProviderMetadata
	Error    *canonical.PassportError
}

func (s *Server) executeProvider(
	ctx context.Context,
	adapter providerAdapter,
	dispatch DispatchRequest,
	target ResolvedTarget,
	credential string,
	scenario string,
) (providerExecution, error) {
	maxAttempts := dispatch.Request.Policy.MaxAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if maxAttempts > 3 {
		maxAttempts = 3
	}
	client := s.Clients.ClientFor(target)
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		upstreamRequest, err := adapter.BuildRequest(
			ctx, target, dispatch.Request, dispatch.Route, credential, scenario, s.Config.MockScenarioToken,
		)
		if err != nil {
			return providerExecution{}, fmt.Errorf("provider request preparation failed")
		}
		response, err := client.Do(upstreamRequest)
		if err != nil {
			providerError := providerNetworkError(dispatch.Request.RequestID, err)
			annotateProviderError(providerError, adapter.Name(), attempt)
			if attempt < maxAttempts && ctx.Err() == nil && isRetryableTimeout(err) && waitProviderRetry(ctx, attempt) {
				continue
			}
			return providerExecution{
				Metadata: ProviderMetadata{Adapter: adapter.Name(), Attempts: attempt},
				Error:    providerError,
			}, nil
		}
		metadata := adapter.Metadata(response.Header, attempt)
		if response.StatusCode >= 200 && response.StatusCode < 300 {
			return providerExecution{Response: response, Metadata: metadata}, nil
		}

		body, readErr := io.ReadAll(io.LimitReader(response.Body, maxProviderErrorBodyBytes))
		_ = response.Body.Close()
		if readErr != nil {
			body = nil
		}
		providerError := providerStatusErrorWithBody(dispatch.Request.RequestID, response, body, adapter.Name())
		annotateProviderError(providerError, adapter.Name(), attempt)
		if response.StatusCode >= 500 && attempt < maxAttempts && ctx.Err() == nil && waitProviderRetry(ctx, attempt) {
			continue
		}
		return providerExecution{Metadata: metadata, Error: providerError}, nil
	}
	return providerExecution{
		Metadata: ProviderMetadata{Adapter: adapter.Name(), Attempts: maxAttempts},
		Error:    passportError(canonical.ErrProviderUnavailable, dispatch.Request.RequestID, true, 0, "provider request failed"),
	}, nil
}

func annotateProviderError(providerError *canonical.PassportError, adapter string, attempts int) {
	if providerError.Details == nil {
		providerError.Details = make(map[string]any)
	}
	providerError.Details["adapter"] = adapter
	providerError.Details["attempts"] = attempts
}

func isRetryableTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var networkError net.Error
	return errors.As(err, &networkError) && networkError.Timeout()
}

func waitProviderRetry(ctx context.Context, attempt int) bool {
	delay := 50 * time.Millisecond
	if attempt > 1 {
		delay *= time.Duration(1 << min(attempt-1, 2))
	}
	if delay > 250*time.Millisecond {
		delay = 250 * time.Millisecond
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func setProviderMetadataHeaders(writer http.ResponseWriter, metadata ProviderMetadata) {
	writer.Header().Set("X-Passport-Provider-Adapter", metadata.Adapter)
	writer.Header().Set("X-Passport-Upstream-Attempts", strconv.Itoa(metadata.Attempts))
	if metadata.RequestIDFingerprint != "" {
		writer.Header().Set("X-Passport-Provider-Request-Fingerprint", metadata.RequestIDFingerprint)
	}
	if metadata.RateLimit == nil {
		return
	}
	rate := metadata.RateLimit
	if rate.RetryAfterMS > 0 {
		writer.Header().Set("X-Passport-RateLimit-Retry-After-Ms", strconv.Itoa(rate.RetryAfterMS))
	}
	setOptionalIntHeader(writer.Header(), "X-Passport-RateLimit-Requests-Remaining", rate.RequestsRemaining)
	setOptionalIntHeader(writer.Header(), "X-Passport-RateLimit-Tokens-Remaining", rate.TokensRemaining)
	setOptionalIntHeader(writer.Header(), "X-Passport-RateLimit-Input-Tokens-Remaining", rate.InputTokensRemaining)
	setOptionalIntHeader(writer.Header(), "X-Passport-RateLimit-Output-Tokens-Remaining", rate.OutputTokensRemaining)
}

func setOptionalIntHeader(headers http.Header, name string, value *int64) {
	if value != nil {
		headers.Set(name, strconv.FormatInt(*value, 10))
	}
}
