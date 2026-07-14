package main

import (
	"encoding/json"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

func TestInterceptBeforeAddsInternalHeaderForResponsesStream(t *testing.T) {
	currentConfig.Store(normalizeConfig(pluginConfig{TimeoutSeconds: 20}))
	raw, _ := json.Marshal(pluginapi.RequestInterceptRequest{SourceFormat: "openai-response", RequestedModel: "gpt-5.6-sol", Stream: true})
	responseRaw, err := interceptBefore(raw)
	if err != nil {
		t.Fatal(err)
	}
	var outer envelope
	if err := json.Unmarshal(responseRaw, &outer); err != nil {
		t.Fatal(err)
	}
	var response pluginapi.RequestInterceptResponse
	if err := json.Unmarshal(outer.Result, &response); err != nil {
		t.Fatal(err)
	}
	if got := response.Headers.Get(internalHeader); got != "20000" {
		t.Fatalf("header=%q", got)
	}
}

func TestInterceptBeforeSkipsNonStreamAndOtherFormats(t *testing.T) {
	currentConfig.Store(normalizeConfig(pluginConfig{TimeoutSeconds: 20}))
	for _, req := range []pluginapi.RequestInterceptRequest{
		{SourceFormat: "openai-response", Stream: false},
		{SourceFormat: "claude", Stream: true},
	} {
		raw, _ := json.Marshal(req)
		responseRaw, err := interceptBefore(raw)
		if err != nil {
			t.Fatal(err)
		}
		var outer envelope
		_ = json.Unmarshal(responseRaw, &outer)
		var response pluginapi.RequestInterceptResponse
		_ = json.Unmarshal(outer.Result, &response)
		if response.Headers != nil && response.Headers.Get(internalHeader) != "" {
			t.Fatalf("unexpected header: %v", response.Headers)
		}
	}
}

func TestNormalizeConfigBoundsTimeout(t *testing.T) {
	if got := normalizeConfig(pluginConfig{}).TimeoutSeconds; got != 20 {
		t.Fatalf("default=%d", got)
	}
	if got := normalizeConfig(pluginConfig{TimeoutSeconds: 9999}).TimeoutSeconds; got != 600 {
		t.Fatalf("max=%d", got)
	}
}
