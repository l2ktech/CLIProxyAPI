package handlers

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"golang.org/x/net/context"
)

type watchdogInterceptorHost struct{ timeout time.Duration }

func (h watchdogInterceptorHost) InterceptRequestBeforeAuth(_ context.Context, req pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	if !req.Stream || h.timeout <= 0 {
		return pluginapi.RequestInterceptResponse{}
	}
	headers := make(http.Header)
	headers.Set(streamTTFTTimeoutHeader, durationMilliseconds(h.timeout))
	return pluginapi.RequestInterceptResponse{Headers: headers}
}
func (watchdogInterceptorHost) InterceptRequestAfterAuth(context.Context, pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	return pluginapi.RequestInterceptResponse{}
}
func (watchdogInterceptorHost) InterceptResponse(context.Context, pluginapi.ResponseInterceptRequest) pluginapi.ResponseInterceptResponse {
	return pluginapi.ResponseInterceptResponse{}
}
func (watchdogInterceptorHost) InterceptStreamChunk(context.Context, pluginapi.StreamChunkInterceptRequest) pluginapi.StreamChunkInterceptResponse {
	return pluginapi.StreamChunkInterceptResponse{}
}
func (watchdogInterceptorHost) HasRequestInterceptors() bool { return true }
func (watchdogInterceptorHost) HasStreamInterceptors() bool  { return false }

func durationMilliseconds(value time.Duration) string {
	return fmtInt64(value.Milliseconds())
}

func fmtInt64(value int64) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	var buf [24]byte
	i := len(buf)
	for value > 0 {
		i--
		buf[i] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

type watchdogExecutor struct {
	mu             sync.Mutex
	authIDs        []string
	canceledAuth1  chan struct{}
	auth1Prelude   []byte
	auth2Delay     time.Duration
	betweenPayload time.Duration
	auth2Payloads  [][]byte
	leakedInternal bool
}

func (e *watchdogExecutor) Identifier() string { return "codex" }
func (e *watchdogExecutor) Execute(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}
func (e *watchdogExecutor) ExecuteStream(ctx context.Context, auth *coreauth.Auth, _ coreexecutor.Request, opts coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	authID := ""
	if auth != nil {
		authID = auth.ID
	}
	e.mu.Lock()
	e.authIDs = append(e.authIDs, authID)
	if opts.Headers.Get(streamTTFTTimeoutHeader) != "" {
		e.leakedInternal = true
	}
	e.mu.Unlock()
	chunks := make(chan coreexecutor.StreamChunk, 4)
	if authID == "auth1" {
		go func() {
			if len(e.auth1Prelude) > 0 {
				chunks <- coreexecutor.StreamChunk{Payload: append([]byte(nil), e.auth1Prelude...)}
			}
			<-ctx.Done()
			close(chunks)
			if e.canceledAuth1 != nil {
				close(e.canceledAuth1)
			}
		}()
		return &coreexecutor.StreamResult{Chunks: chunks}, nil
	}
	go func() {
		if e.auth2Delay > 0 {
			select {
			case <-ctx.Done():
				close(chunks)
				return
			case <-time.After(e.auth2Delay):
			}
		}
		for index, payload := range e.auth2Payloads {
			if index > 0 && e.betweenPayload > 0 {
				select {
				case <-ctx.Done():
					close(chunks)
					return
				case <-time.After(e.betweenPayload):
				}
			}
			select {
			case <-ctx.Done():
				close(chunks)
				return
			case chunks <- coreexecutor.StreamChunk{Payload: append([]byte(nil), payload...)}:
			}
		}
		close(chunks)
	}()
	return &coreexecutor.StreamResult{Chunks: chunks}, nil
}
func (e *watchdogExecutor) Refresh(_ context.Context, auth *coreauth.Auth) (*coreauth.Auth, error) {
	return auth, nil
}
func (e *watchdogExecutor) CountTokens(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}
func (e *watchdogExecutor) HttpRequest(context.Context, *coreauth.Auth, *http.Request) (*http.Response, error) {
	return nil, nil
}
func (e *watchdogExecutor) snapshot() ([]string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.authIDs...), e.leakedInternal
}

func newWatchdogHandler(t *testing.T, executor *watchdogExecutor, retries int, timeout time.Duration, authIDs ...string) *BaseAPIHandler {
	t.Helper()
	manager := coreauth.NewManager(nil, nil, nil)
	manager.RegisterExecutor(executor)
	for _, authID := range authIDs {
		auth := &coreauth.Auth{ID: authID, Provider: "codex", Status: coreauth.StatusActive}
		if _, err := manager.Register(context.Background(), auth); err != nil {
			t.Fatal(err)
		}
		registry.GetGlobalRegistry().RegisterClient(authID, auth.Provider, []*registry.ModelInfo{{ID: "test-model"}})
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(authID) })
	}
	handler := NewBaseAPIHandlers(&sdkconfig.SDKConfig{Streaming: sdkconfig.StreamingConfig{BootstrapRetries: retries}}, manager)
	if timeout > 0 {
		handler.SetPluginHost(watchdogInterceptorHost{timeout: timeout})
	}
	return handler
}

func collectWatchdogResult(t *testing.T, handler *BaseAPIHandler, ctx context.Context) ([]byte, int) {
	t.Helper()
	data, _, errs := handler.ExecuteStreamWithAuthManager(ctx, "openai-response", "test-model", []byte(`{"model":"test-model"}`), "")
	var body []byte
	for chunk := range data {
		body = append(body, chunk...)
	}
	status := 0
	for msg := range errs {
		if msg != nil {
			status = msg.StatusCode
		}
	}
	return body, status
}

func TestTTFTWatchdogTimeoutCancelsAndRetriesNextAuthWithoutDuplicateData(t *testing.T) {
	executor := &watchdogExecutor{canceledAuth1: make(chan struct{}), auth1Prelude: []byte(": keep-alive\n\n"), auth2Payloads: [][]byte{[]byte("data: {\"ok\":true}\n\n")}}
	handler := newWatchdogHandler(t, executor, 1, 60*time.Millisecond, "auth1", "auth2")
	body, status := collectWatchdogResult(t, handler, context.Background())
	if status != 0 {
		t.Fatalf("status=%d", status)
	}
	if string(body) != "data: {\"ok\":true}\n\n" {
		t.Fatalf("body=%q", body)
	}
	select {
	case <-executor.canceledAuth1:
	case <-time.After(time.Second):
		t.Fatal("first attempt was not canceled")
	}
	authIDs, leaked := executor.snapshot()
	if len(authIDs) != 2 || authIDs[0] != "auth1" || authIDs[1] != "auth2" {
		t.Fatalf("auth sequence=%v", authIDs)
	}
	if leaked {
		t.Fatal("internal watchdog header leaked upstream")
	}
}

func TestTTFTWatchdogPayloadBeforeDeadlineDoesNotTimeout(t *testing.T) {
	executor := &watchdogExecutor{auth2Delay: 90 * time.Millisecond, auth2Payloads: [][]byte{[]byte("data: {\"ok\":true}\n\n")}}
	handler := newWatchdogHandler(t, executor, 1, 100*time.Millisecond, "auth2")
	body, status := collectWatchdogResult(t, handler, context.Background())
	if status != 0 || len(body) == 0 {
		t.Fatalf("status=%d body=%q", status, body)
	}
	if authIDs, _ := executor.snapshot(); len(authIDs) != 1 {
		t.Fatalf("calls=%v", authIDs)
	}
}

func TestTTFTWatchdogDoesNotRetryAfterFirstEffectivePayload(t *testing.T) {
	executor := &watchdogExecutor{betweenPayload: 80 * time.Millisecond, auth2Payloads: [][]byte{[]byte("data: {\"part\":1}\n\n"), []byte("data: {\"part\":2}\n\n")}}
	handler := newWatchdogHandler(t, executor, 1, 40*time.Millisecond, "auth2")
	body, status := collectWatchdogResult(t, handler, context.Background())
	if status != 0 || string(body) != "data: {\"part\":1}\n\ndata: {\"part\":2}\n\n" {
		t.Fatalf("status=%d body=%q", status, body)
	}
	if authIDs, _ := executor.snapshot(); len(authIDs) != 1 {
		t.Fatalf("calls=%v", authIDs)
	}
}

func TestTTFTWatchdogClientCancelEndsAttempt(t *testing.T) {
	executor := &watchdogExecutor{canceledAuth1: make(chan struct{})}
	handler := newWatchdogHandler(t, executor, 1, time.Second, "auth1")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _, _ = collectWatchdogResult(t, handler, ctx); close(done) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not stop after client cancel")
	}
	select {
	case <-executor.canceledAuth1:
	case <-time.After(time.Second):
		t.Fatal("upstream attempt was not canceled")
	}
}

func TestTTFTWatchdogPluginDisabledPreservesOriginalBehavior(t *testing.T) {
	executor := &watchdogExecutor{auth2Delay: 80 * time.Millisecond, auth2Payloads: [][]byte{[]byte("data: {\"ok\":true}\n\n")}}
	handler := newWatchdogHandler(t, executor, 1, 0, "auth2")
	started := time.Now()
	body, status := collectWatchdogResult(t, handler, context.Background())
	if status != 0 || len(body) == 0 {
		t.Fatalf("status=%d body=%q", status, body)
	}
	if time.Since(started) < 70*time.Millisecond {
		t.Fatal("plugin-disabled path unexpectedly applied a watchdog")
	}
}

func TestTTFTWatchdogTimeoutWithoutRetryReturnsGatewayTimeout(t *testing.T) {
	executor := &watchdogExecutor{canceledAuth1: make(chan struct{})}
	handler := newWatchdogHandler(t, executor, 0, 40*time.Millisecond, "auth1")
	body, status := collectWatchdogResult(t, handler, context.Background())
	if len(body) != 0 || status != http.StatusGatewayTimeout {
		t.Fatalf("status=%d body=%q", status, body)
	}
}

func TestTTFTWatchdogIntegrationTwentySecondTimeoutRetriesDifferentAuth(t *testing.T) {
	executor := &watchdogExecutor{canceledAuth1: make(chan struct{}), auth1Prelude: []byte(": keep-alive\n\n"), auth2Payloads: [][]byte{[]byte("data: {\"ok\":true}\n\n")}}
	handler := newWatchdogHandler(t, executor, 1, 20*time.Second, "auth1", "auth2")
	started := time.Now()
	body, status := collectWatchdogResult(t, handler, context.Background())
	elapsed := time.Since(started)
	if status != 0 || string(body) != "data: {\"ok\":true}\n\n" {
		t.Fatalf("status=%d body=%q", status, body)
	}
	if elapsed < 19500*time.Millisecond || elapsed > 23*time.Second {
		t.Fatalf("elapsed=%s, want approximately 20s", elapsed)
	}
	authIDs, _ := executor.snapshot()
	if len(authIDs) != 2 || authIDs[0] != "auth1" || authIDs[1] != "auth2" {
		t.Fatalf("auth sequence=%v, want auth1 then auth2", authIDs)
	}
}

func TestTTFTWatchdogIntegrationNineteenSecondPayloadDoesNotTimeout(t *testing.T) {
	executor := &watchdogExecutor{auth2Delay: 19 * time.Second, auth2Payloads: [][]byte{[]byte("data: {\"ok\":true}\n\n")}}
	handler := newWatchdogHandler(t, executor, 1, 20*time.Second, "auth2")
	started := time.Now()
	body, status := collectWatchdogResult(t, handler, context.Background())
	elapsed := time.Since(started)
	if status != 0 || len(body) == 0 {
		t.Fatalf("status=%d body=%q", status, body)
	}
	if elapsed < 18500*time.Millisecond || elapsed >= 20*time.Second {
		t.Fatalf("elapsed=%s, want payload before 20s deadline", elapsed)
	}
	if authIDs, _ := executor.snapshot(); len(authIDs) != 1 {
		t.Fatalf("auth sequence=%v, want no retry", authIDs)
	}
}
