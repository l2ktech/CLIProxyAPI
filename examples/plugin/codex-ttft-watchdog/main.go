package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct { void* ptr; size_t len; } cliproxy_buffer;
typedef struct { uint32_t abi_version; void* host_ctx; void* call; void* free_buffer; } cliproxy_host_api;
typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);
typedef struct { uint32_t abi_version; cliproxy_plugin_call_fn call; cliproxy_plugin_free_fn free_buffer; cliproxy_plugin_shutdown_fn shutdown; } cliproxy_plugin_api;

extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

const (
	pluginID       = "codex-ttft-watchdog"
	pluginVersion  = "0.1.0"
	internalHeader = "X-CLIProxyAPI-Internal-Stream-TTFT-Timeout-Ms"
	defaultSeconds = 20
)

var currentConfig atomic.Value

type pluginConfig struct {
	TimeoutSeconds int      `yaml:"timeout_seconds"`
	Models         []string `yaml:"models"`
	SourceFormats  []string `yaml:"source_formats"`
}

type lifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *envelopeError  `json:"error,omitempty"`
}

type envelopeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type registration struct {
	SchemaVersion uint32                 `json:"schema_version"`
	Metadata      pluginapi.Metadata     `json:"metadata"`
	Capabilities  registrationCapability `json:"capabilities"`
}

type registrationCapability struct {
	RequestInterceptor bool `json:"request_interceptor"`
	ManagementAPI      bool `json:"management_api"`
}

type managementRegistrationResponse struct {
	Resources []pluginapi.ResourceRoute `json:"resources,omitempty"`
}

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(_ *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil {
		return 1
	}
	currentConfig.Store(normalizeConfig(pluginConfig{}))
	plugin.abi_version = C.uint32_t(pluginabi.ABIVersion)
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil {
		writeResponse(response, errorEnvelope("invalid_method", "method is required"))
		return 1
	}
	var body []byte
	if request != nil && requestLen > 0 {
		body = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}
	raw, err := handleMethod(C.GoString(method), body)
	if err != nil {
		writeResponse(response, errorEnvelope("plugin_error", err.Error()))
		return 1
	}
	writeResponse(response, raw)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, _ C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {}

func handleMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		if err := configure(request); err != nil {
			return nil, err
		}
		return okEnvelope(pluginRegistration())
	case pluginabi.MethodRequestInterceptBefore:
		return interceptBefore(request)
	case pluginabi.MethodRequestInterceptAfter:
		return okEnvelope(pluginapi.RequestInterceptResponse{})
	case pluginabi.MethodManagementRegister:
		return okEnvelope(managementRegistrationResponse{Resources: []pluginapi.ResourceRoute{{Path: "/status", Menu: "首 Token 保护", Description: "Shows the configured first-token watchdog policy."}}})
	case pluginabi.MethodManagementHandle:
		return managementStatus()
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
}

func configure(raw []byte) error {
	var lifecycle lifecycleRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &lifecycle); err != nil {
			return err
		}
	}
	cfg := pluginConfig{}
	if len(lifecycle.ConfigYAML) > 0 {
		if err := yaml.Unmarshal(lifecycle.ConfigYAML, &cfg); err != nil {
			return err
		}
	}
	currentConfig.Store(normalizeConfig(cfg))
	return nil
}

func normalizeConfig(cfg pluginConfig) pluginConfig {
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = defaultSeconds
	}
	if cfg.TimeoutSeconds > 600 {
		cfg.TimeoutSeconds = 600
	}
	if len(cfg.SourceFormats) == 0 {
		cfg.SourceFormats = []string{"openai-response"}
	}
	for i := range cfg.Models {
		cfg.Models[i] = strings.TrimSpace(cfg.Models[i])
	}
	for i := range cfg.SourceFormats {
		cfg.SourceFormats[i] = strings.TrimSpace(cfg.SourceFormats[i])
	}
	return cfg
}

func loadConfig() pluginConfig {
	if cfg, ok := currentConfig.Load().(pluginConfig); ok {
		return cfg
	}
	return normalizeConfig(pluginConfig{})
}

func interceptBefore(raw []byte) ([]byte, error) {
	var req pluginapi.RequestInterceptRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	cfg := loadConfig()
	if !req.Stream || !containsFold(cfg.SourceFormats, req.SourceFormat) || (len(cfg.Models) > 0 && !containsFold(cfg.Models, req.RequestedModel) && !containsFold(cfg.Models, req.Model)) {
		return okEnvelope(pluginapi.RequestInterceptResponse{})
	}
	headers := make(http.Header)
	headers.Set(internalHeader, strconv.Itoa(cfg.TimeoutSeconds*1000))
	return okEnvelope(pluginapi.RequestInterceptResponse{Headers: headers})
}

func containsFold(items []string, target string) bool {
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}

func pluginRegistration() registration {
	return registration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name: pluginID, Version: pluginVersion, Author: "wzy-local",
			GitHubRepository: "https://github.com/router-for-me/CLIProxyAPI",
			ConfigFields: []pluginapi.ConfigField{
				{Name: "timeout_seconds", Type: pluginapi.ConfigFieldTypeInteger, Description: "Cancel a silent upstream attempt when no effective stream payload arrives within this many seconds."},
				{Name: "models", Type: pluginapi.ConfigFieldTypeArray, Description: "Optional model allowlist. Empty applies to all models."},
				{Name: "source_formats", Type: pluginapi.ConfigFieldTypeArray, Description: "Request formats protected by the watchdog."},
			},
		},
		Capabilities: registrationCapability{RequestInterceptor: true, ManagementAPI: true},
	}
}

func managementStatus() ([]byte, error) {
	cfg := loadConfig()
	page := fmt.Sprintf("<!doctype html><meta charset=utf-8><title>首 Token 保护</title><style>body{font:16px system-ui;max-width:760px;margin:40px auto;padding:0 20px;color:#172033}code{background:#eef3f8;padding:2px 6px;border-radius:6px}.ok{color:#087f5b}</style><h1>首 Token 保护</h1><p class=ok>插件已加载</p><p>版本：<code>%s</code></p><p>首个有效数据超时：<code>%d 秒</code></p><p>请求格式：<code>%s</code></p><p>模型范围：<code>%s</code></p><p>超时后由 CPA 的 <code>streaming.bootstrap-retries</code> 决定重试次数。</p>", html.EscapeString(pluginVersion), cfg.TimeoutSeconds, html.EscapeString(strings.Join(cfg.SourceFormats, ", ")), html.EscapeString(displayModels(cfg.Models)))
	return okEnvelope(pluginapi.ManagementResponse{StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": []string{"text/html; charset=utf-8"}, "Cache-Control": []string{"no-store"}}, Body: []byte(page)})
}

func displayModels(models []string) string {
	if len(models) == 0 {
		return "全部"
	}
	return strings.Join(models, ", ")
}

func okEnvelope(value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{OK: true, Result: raw})
}

func errorEnvelope(code, message string) []byte {
	raw, _ := json.Marshal(envelope{OK: false, Error: &envelopeError{Code: code, Message: message}})
	return raw
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}
