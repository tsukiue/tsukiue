package ipc

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type sampleParams struct {
	Name    string    `json:"name" ipc:"required"`
	Count   int       `json:"count" ipc:"required"`
	Enabled bool      `json:"enabled" ipc:"required"`
	Note    string    `json:"note,omitempty"`
	At      time.Time `json:"at,omitempty"`
}

func (p sampleParams) Validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("name must not be empty")
	}
	if p.Count <= 0 {
		return errors.New("count must be positive")
	}
	return nil
}

type ptrValidatedParams struct {
	ID string `json:"id" ipc:"required"`
}

func (p *ptrValidatedParams) Validate() error {
	if len(p.ID) < 3 {
		return errors.New("id too short")
	}
	return nil
}

type baseEmbedded struct {
	User string `json:"user" ipc:"required"`
	Host string `json:"host" ipc:"required"`
}

type embeddedOverrideParams struct {
	baseEmbedded
	Host string `json:"host"` // 覆盖嵌入字段，改为非必填
	Port int    `json:"port" ipc:"required"`
}

type nestedTarget struct {
	Host string `json:"host" ipc:"required"`
	Port int    `json:"port" ipc:"required"`
}

type nestedParams struct {
	ID       string         `json:"id" ipc:"required"`
	Target   nestedTarget   `json:"target" ipc:"required"`
	Optional *nestedTarget  `json:"optional,omitempty"`
	Items    []nestedTarget `json:"items,omitempty"`
}

type customScalarID string

func (id customScalarID) Validate() error {
	if id == "" {
		return errors.New("scalar id must not be empty")
	}
	return nil
}

func TestParseParamsStructAndValidator(t *testing.T) {
	t.Run("valid with optional omitted and zero bool", func(t *testing.T) {
		got, rpcErr := ParseParams[sampleParams](json.RawMessage(`{"name":"demo","count":3,"enabled":false}`))
		if rpcErr != nil {
			t.Fatalf("unexpected error: %+v", rpcErr)
		}
		if got.Name != "demo" || got.Count != 3 || got.Enabled != false {
			t.Fatalf("unexpected result: %+v", got)
		}
	})

	t.Run("valid with custom unmarshaler field time.Time", func(t *testing.T) {
		got, rpcErr := ParseParams[sampleParams](json.RawMessage(`{"name":"demo","count":1,"enabled":true,"at":"2026-12-27T08:00:00Z"}`))
		if rpcErr != nil {
			t.Fatalf("unexpected error: %+v", rpcErr)
		}
		if got.At.IsZero() {
			t.Fatal("expected parsed time.Time")
		}
	})

	t.Run("missing required fields preserve order", func(t *testing.T) {
		_, rpcErr := ParseParams[sampleParams](json.RawMessage(`{}`))
		if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams {
			t.Fatalf("expected INVALID_PARAMS, got %+v", rpcErr)
		}
		if rpcErr.Message != "missing required params: name, count, enabled" {
			t.Fatalf("unexpected message: %q", rpcErr.Message)
		}
	})

	t.Run("case sensitive required json key", func(t *testing.T) {
		_, rpcErr := ParseParams[sampleParams](json.RawMessage(`{"Name":"demo","count":1,"enabled":true}`))
		if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams || !strings.Contains(rpcErr.Message, "missing required params: name") {
			t.Fatalf("expected missing name error, got %+v", rpcErr)
		}
	})

	t.Run("present zero value reaches Validator", func(t *testing.T) {
		_, rpcErr := ParseParams[sampleParams](json.RawMessage(`{"name":"demo","count":0,"enabled":false}`))
		if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams || rpcErr.Message != "count must be positive" {
			t.Fatalf("expected Validator error, got %+v", rpcErr)
		}
	})

	t.Run("pointer receiver Validator", func(t *testing.T) {
		_, rpcErr := ParseParams[ptrValidatedParams](json.RawMessage(`{"id":"ab"}`))
		if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams || rpcErr.Message != "id too short" {
			t.Fatalf("expected pointer Validator error, got %+v", rpcErr)
		}

		got, rpcErr := ParseParams[ptrValidatedParams](json.RawMessage(`{"id":"abc"}`))
		if rpcErr != nil || got.ID != "abc" {
			t.Fatalf("unexpected result: %+v, err: %+v", got, rpcErr)
		}
	})

	t.Run("pointer type parameter", func(t *testing.T) {
		got, rpcErr := ParseParams[*ptrValidatedParams](json.RawMessage(`{"id":"xyz"}`))
		if rpcErr != nil || got == nil || got.ID != "xyz" {
			t.Fatalf("unexpected result: %+v, err: %+v", got, rpcErr)
		}
	})
}

func TestParseParamsEmbeddedAndNested(t *testing.T) {
	t.Run("embedded struct with outer override", func(t *testing.T) {
		got, rpcErr := ParseParams[embeddedOverrideParams](json.RawMessage(`{"user":"root","port":22}`))
		if rpcErr != nil {
			t.Fatalf("unexpected error: %+v", rpcErr)
		}
		if got.User != "root" || got.Port != 22 {
			t.Fatalf("unexpected result: %+v", got)
		}

		_, rpcErr = ParseParams[embeddedOverrideParams](json.RawMessage(`{"port":22}`))
		if rpcErr == nil || rpcErr.Message != "missing required params: user" {
			t.Fatalf("expected missing user, got %+v", rpcErr)
		}
	})

	t.Run("nested required struct missing inner field", func(t *testing.T) {
		_, rpcErr := ParseParams[nestedParams](json.RawMessage(`{"id":"c1","target":{"host":"127.0.0.1"}}`))
		if rpcErr == nil || rpcErr.Message != "missing required params: target.port" {
			t.Fatalf("expected missing target.port, got %+v", rpcErr)
		}
	})

	t.Run("optional nested struct validated when provided", func(t *testing.T) {
		_, rpcErr := ParseParams[nestedParams](json.RawMessage(`{"id":"c1","target":{"host":"127.0.0.1","port":22},"optional":{"host":"127.0.0.1"}}`))
		if rpcErr == nil || rpcErr.Message != "missing required params: optional.port" {
			t.Fatalf("expected missing optional.port, got %+v", rpcErr)
		}
	})

	t.Run("slice of structs validates element required fields", func(t *testing.T) {
		_, rpcErr := ParseParams[nestedParams](json.RawMessage(`{"id":"c1","target":{"host":"127.0.0.1","port":22},"items":[{"host":"a","port":1},{"host":"b"}]}`))
		if rpcErr == nil || rpcErr.Message != "missing required params: items[1].port" {
			t.Fatalf("expected missing items[1].port, got %+v", rpcErr)
		}
	})

	t.Run("slice of value structs rejects null element", func(t *testing.T) {
		_, rpcErr := ParseParams[nestedParams](json.RawMessage(`{"id":"c1","target":{"host":"127.0.0.1","port":22},"items":[null]}`))
		if rpcErr == nil || rpcErr.Message != "missing required params: items[0]" {
			t.Fatalf("expected missing items[0], got %+v", rpcErr)
		}
	})
}

func TestParseParamsNonStructTypes(t *testing.T) {
	t.Run("scalar string with Validator", func(t *testing.T) {
		got, rpcErr := ParseParams[customScalarID](json.RawMessage(`"conn-1"`))
		if rpcErr != nil || got != "conn-1" {
			t.Fatalf("unexpected result: %q, err: %+v", got, rpcErr)
		}

		_, rpcErr = ParseParams[customScalarID](json.RawMessage(`""`))
		if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams || rpcErr.Message != "scalar id must not be empty" {
			t.Fatalf("expected Validator error, got %+v", rpcErr)
		}
	})

	t.Run("slice of strings", func(t *testing.T) {
		got, rpcErr := ParseParams[[]string](json.RawMessage(`["a","b"]`))
		if rpcErr != nil || len(got) != 2 || got[0] != "a" || got[1] != "b" {
			t.Fatalf("unexpected result: %+v, err: %+v", got, rpcErr)
		}
	})

	t.Run("empty or null rejected", func(t *testing.T) {
		for _, raw := range []json.RawMessage{nil, json.RawMessage(""), json.RawMessage("   "), json.RawMessage("null")} {
			_, rpcErr := ParseParams[[]string](raw)
			if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams || rpcErr.Message != "params must not be empty" {
				t.Fatalf("raw=%q: expected empty params error, got %+v", string(raw), rpcErr)
			}
		}
	})
}
