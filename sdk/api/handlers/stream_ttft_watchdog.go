package handlers

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/interfaces"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"golang.org/x/net/context"
)

const maxPluginStreamTTFTTimeout = 10 * time.Minute

type streamTTFTTimeoutError struct {
	timeout time.Duration
}

func (e *streamTTFTTimeoutError) Error() string {
	return fmt.Sprintf("upstream stream produced no effective payload within %s", e.timeout)
}

func (e *streamTTFTTimeoutError) StatusCode() int { return http.StatusGatewayTimeout }

type streamEmptyBeforePayloadError struct{}

func (*streamEmptyBeforePayloadError) Error() string {
	return "upstream stream closed before first effective payload"
}

func (*streamEmptyBeforePayloadError) StatusCode() int { return http.StatusBadGateway }

func consumeStreamTTFTTimeout(headers http.Header) time.Duration {
	if headers == nil {
		return 0
	}
	raw := strings.TrimSpace(headers.Get(streamTTFTTimeoutHeader))
	headers.Del(streamTTFTTimeoutHeader)
	if raw == "" {
		return 0
	}
	milliseconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || milliseconds <= 0 {
		return 0
	}
	timeout := time.Duration(milliseconds) * time.Millisecond
	if timeout > maxPluginStreamTTFTTimeout {
		return maxPluginStreamTTFTTimeout
	}
	return timeout
}

func effectiveStreamPayload(payload []byte) bool {
	for _, rawLine := range bytes.Split(payload, []byte("\n")) {
		line := bytes.TrimSpace(rawLine)
		if len(line) == 0 || bytes.HasPrefix(line, []byte(":")) {
			continue
		}
		lower := bytes.ToLower(line)
		if bytes.HasPrefix(lower, []byte("event:")) || bytes.HasPrefix(lower, []byte("id:")) || bytes.HasPrefix(lower, []byte("retry:")) {
			continue
		}
		if bytes.HasPrefix(lower, []byte("data:")) {
			data := bytes.TrimSpace(line[len("data:"):])
			if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
				continue
			}
			return true
		}
		// Non-SSE providers may emit raw JSON or text chunks.
		return true
	}
	return false
}

type watchdogAttempt struct {
	result   *coreexecutor.StreamResult
	cancel   context.CancelFunc
	deadline time.Time
}

func (h *BaseAPIHandler) startWatchdogAttempt(ctx context.Context, providers []string, req coreexecutor.Request, opts coreexecutor.Options, timeout time.Duration) (*watchdogAttempt, error) {
	attemptCtx, cancel := context.WithCancel(ctx)
	type result struct {
		stream *coreexecutor.StreamResult
		err    error
	}
	resultCh := make(chan result, 1)
	started := time.Now()
	go func() {
		stream, err := h.AuthManager.ExecuteStream(attemptCtx, providers, req, opts)
		resultCh <- result{stream: stream, err: err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	case <-timer.C:
		cancel()
		return nil, &streamTTFTTimeoutError{timeout: timeout}
	case completed := <-resultCh:
		if completed.err != nil {
			cancel()
			return nil, completed.err
		}
		return &watchdogAttempt{result: completed.stream, cancel: cancel, deadline: started.Add(timeout)}, nil
	}
}

func readWatchdogBootstrap(ctx context.Context, attempt *watchdogAttempt, timeout time.Duration) ([]coreexecutor.StreamChunk, error) {
	if attempt == nil || attempt.result == nil {
		return nil, &streamEmptyBeforePayloadError{}
	}
	chunks := attempt.result.Chunks
	if chunks == nil {
		return nil, &streamEmptyBeforePayloadError{}
	}
	remaining := time.Until(attempt.deadline)
	if remaining <= 0 {
		attempt.cancel()
		return nil, &streamTTFTTimeoutError{timeout: timeout}
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	buffered := make([]coreexecutor.StreamChunk, 0, 2)
	for {
		select {
		case <-ctx.Done():
			attempt.cancel()
			return nil, ctx.Err()
		case <-timer.C:
			attempt.cancel()
			return nil, &streamTTFTTimeoutError{timeout: timeout}
		case chunk, ok := <-chunks:
			if !ok {
				attempt.cancel()
				return nil, &streamEmptyBeforePayloadError{}
			}
			if chunk.Err != nil {
				attempt.cancel()
				return nil, chunk.Err
			}
			if len(chunk.Payload) == 0 {
				continue
			}
			buffered = append(buffered, chunk)
			if effectiveStreamPayload(chunk.Payload) {
				return buffered, nil
			}
		}
	}
}

func (h *BaseAPIHandler) executeStreamWithTTFTWatchdog(ctx context.Context, providers []string, req coreexecutor.Request, opts coreexecutor.Options, responseProtocol, normalizedModel, originalRequestedModel string, timeout time.Duration, execOptions modelExecutionOptions) (<-chan []byte, http.Header, <-chan *interfaces.ErrorMessage) {
	maxRetries := StreamingBootstrapRetries(h.Cfg)
	var attempt *watchdogAttempt
	var buffered []coreexecutor.StreamChunk
	var bootstrapErr error
	for try := 0; try <= maxRetries; try++ {
		attempt, bootstrapErr = h.startWatchdogAttempt(ctx, providers, req, opts, timeout)
		if bootstrapErr == nil {
			buffered, bootstrapErr = readWatchdogBootstrap(ctx, attempt, timeout)
		}
		if bootstrapErr == nil {
			break
		}
		if attempt != nil && attempt.cancel != nil {
			attempt.cancel()
		}
		if ctx != nil && ctx.Err() != nil {
			return closedStreamResult()
		}
		if try == maxRetries || !bootstrapErrorEligible(bootstrapErr) {
			return streamErrorResult(bootstrapErr)
		}
	}

	streamResult := attempt.result
	passthroughHeadersEnabled := PassthroughHeadersEnabled(h.Cfg)
	interceptorHost := h.interceptorHost()
	streamInterceptorsActive := streamInterceptorsEnabled(interceptorHost)
	rawStreamHeaders := cloneHeader(streamResult.Headers)
	baseStreamHeaders := cloneHeader(streamResult.Headers)
	upstreamHeaders := downstreamHeadersFromExecutor(rawStreamHeaders, passthroughHeadersEnabled)
	if upstreamHeaders == nil && (passthroughHeadersEnabled || streamInterceptorsActive) {
		upstreamHeaders = make(http.Header)
	}
	applyStreamHeaders := func(headers http.Header) {
		rawStreamHeaders = finalInterceptorHeaders(rawStreamHeaders, headers)
		nextHeaders := downstreamHeadersAfterInterceptors(baseStreamHeaders, rawStreamHeaders, passthroughHeadersEnabled)
		replaceHeader(upstreamHeaders, nextHeaders)
	}
	if streamInterceptorsActive {
		intercepted := interceptStreamChunk(ctx, interceptorHost, pluginapi.StreamChunkInterceptRequest{
			SourceFormat: responseProtocol, Model: normalizedModel, RequestedModel: originalRequestedModel,
			RequestHeaders: cloneHeader(opts.Headers), ResponseHeaders: cloneHeader(rawStreamHeaders),
			OriginalRequest: cloneBytes(opts.OriginalRequest), RequestBody: cloneBytes(req.Payload),
			ChunkIndex: pluginapi.StreamChunkHeaderInitIndex, Metadata: opts.Metadata,
		}, execOptions.SkipInterceptorPluginID)
		applyStreamHeaders(intercepted.Headers)
	}

	dataChan := make(chan []byte)
	errChan := make(chan *interfaces.ErrorMessage, 1)
	go func() {
		defer close(dataChan)
		defer close(errChan)
		defer attempt.cancel()
		chunkIndex := 0
		var history [][]byte
		forward := func(chunk coreexecutor.StreamChunk) bool {
			if chunk.Err != nil {
				errChan <- executionErrorMessage(chunk.Err)
				return false
			}
			if len(chunk.Payload) == 0 {
				return true
			}
			payload := cloneBytes(chunk.Payload)
			if streamInterceptorsActive {
				intercepted := interceptStreamChunk(ctx, interceptorHost, pluginapi.StreamChunkInterceptRequest{
					SourceFormat: responseProtocol, Model: normalizedModel, RequestedModel: originalRequestedModel,
					RequestHeaders: cloneHeader(opts.Headers), ResponseHeaders: cloneHeader(rawStreamHeaders),
					OriginalRequest: cloneBytes(opts.OriginalRequest), RequestBody: cloneBytes(req.Payload),
					Body: payload, HistoryChunks: cloneByteSlices(history), ChunkIndex: chunkIndex, Metadata: opts.Metadata,
				}, execOptions.SkipInterceptorPluginID)
				applyStreamHeaders(intercepted.Headers)
				if len(intercepted.Body) > 0 {
					payload = cloneBytes(intercepted.Body)
				}
				chunkIndex++
				if intercepted.DropChunk {
					return true
				}
			} else {
				chunkIndex++
			}
			if responseProtocol == "openai-response" {
				if err := validateSSEDataJSON(payload); err != nil {
					errChan <- executionErrorMessage(err)
					return false
				}
			}
			select {
			case <-ctx.Done():
				return false
			case dataChan <- payload:
				if streamInterceptorsActive {
					history = appendStreamInterceptorHistory(history, payload)
				}
				return true
			}
		}
		for _, chunk := range buffered {
			if !forward(chunk) {
				return
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case chunk, ok := <-streamResult.Chunks:
				if !ok {
					return
				}
				if !forward(chunk) {
					return
				}
			}
		}
	}()
	return dataChan, upstreamHeaders, errChan
}

func bootstrapErrorEligible(err error) bool {
	if err == nil {
		return false
	}
	status := statusFromError(err)
	if status == 0 {
		return true
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusPaymentRequired || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests {
		return true
	}
	return status >= http.StatusInternalServerError
}

func streamErrorResult(err error) (<-chan []byte, http.Header, <-chan *interfaces.ErrorMessage) {
	data := make(chan []byte)
	close(data)
	errs := make(chan *interfaces.ErrorMessage, 1)
	errs <- executionErrorMessage(err)
	close(errs)
	return data, nil, errs
}

func closedStreamResult() (<-chan []byte, http.Header, <-chan *interfaces.ErrorMessage) {
	data := make(chan []byte)
	close(data)
	errs := make(chan *interfaces.ErrorMessage)
	close(errs)
	return data, nil, errs
}
