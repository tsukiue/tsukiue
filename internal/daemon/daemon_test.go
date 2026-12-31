package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"tsukiue/internal/ipc"
)

func TestStopDefersShutdownUntilAfterResponse(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	router, err := New(cancel).NewRouter()
	if err != nil {
		t.Fatal(err)
	}
	resp, afterResponse := router.Dispatch(ctx, ipc.Request{ID: "1", Method: "daemon.stop"})
	if resp.Error != nil || string(resp.Result) != `"stopping"` {
		t.Fatalf("unexpected Stop response: %+v", resp)
	}
	if ctx.Err() != nil || afterResponse == nil {
		t.Fatal("Stop must defer shutdown until after the response is written")
	}
	afterResponse()
	if ctx.Err() != context.Canceled {
		t.Fatal("Stop callback did not shut down the daemon")
	}
}

func TestStopHandlerErrorSkipsShutdown(t *testing.T) {
	// 缺少 cancel 会让真实的 HandleStop 返回错误。单独观察回调，避免 nil cancel 掩盖误调用。
	ctx, shutdown := context.WithCancel(t.Context())
	defer shutdown()
	router := ipc.NewRouter()
	if err := router.Register("daemon.stop", New(nil).HandleStop, shutdown); err != nil {
		t.Fatal(err)
	}
	resp, afterResponse := router.Dispatch(ctx, ipc.Request{ID: "1", Method: "daemon.stop"})
	if resp.Error == nil || resp.Error.Code != ipc.ErrCodeInternal || resp.Result != nil {
		t.Fatalf("expected internal error, got %+v", resp)
	}
	if afterResponse != nil || ctx.Err() != nil {
		t.Fatal("failed Stop must neither schedule nor trigger shutdown")
	}
}

func TestWaitStoppedTimeout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("LocalAppData", dir)
	// 模拟关闭过程中清理尚未完成，daemon 一直持有实例锁。
	lock, acquired, err := TryLock()
	if err != nil || !acquired {
		t.Fatalf("TryLock: acquired=%v, err=%v", acquired, err)
	}
	defer lock.Unlock()

	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		if err := WaitStopped(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("WaitStopped = %v, want deadline exceeded", err)
		}
		if elapsed := time.Since(start); elapsed != 5*time.Second {
			t.Errorf("WaitStopped took %v, want 5s", elapsed)
		}
	})
}

func TestHandleConnectCreateValidation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	router, err := New(cancel).NewRouter()
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name        string
		params      json.RawMessage
		wantErrCode ipc.RPCErrorCode
		wantErrMsg  string
	}{
		{
			name:   "valid hostname",
			params: json.RawMessage(`{"user":"root","host":"example.com","port":22}`),
		},
		{
			name:   "valid ipv4 and min port",
			params: json.RawMessage(`{"user":"ubuntu","host":"127.0.0.1","port":1}`),
		},
		{
			name:   "valid ipv6 and max port",
			params: json.RawMessage(`{"user":"admin","host":"::1","port":65535}`),
		},
		{
			name:        "nil params",
			params:      nil,
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "params must not be empty",
		},
		{
			name:        "whitespace params",
			params:      json.RawMessage("   \t\n "),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "params must not be empty",
		},
		{
			name:        "null params",
			params:      json.RawMessage(`null`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "params must not be empty",
		},
		{
			name:        "non-object params",
			params:      json.RawMessage(`["root","127.0.0.1",22]`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid params",
		},
		{
			name:        "malformed json",
			params:      json.RawMessage(`{"user":"root"`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid params",
		},
		{
			name:        "missing all fields",
			params:      json.RawMessage(`{}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "missing required params: user, host, port",
		},
		{
			name:        "missing user",
			params:      json.RawMessage(`{"host":"example.com","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "missing required params: user",
		},
		{
			name:        "missing host",
			params:      json.RawMessage(`{"user":"root","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "missing required params: host",
		},
		{
			name:        "missing port",
			params:      json.RawMessage(`{"user":"root","host":"example.com"}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "missing required params: port",
		},
		{
			name:        "null user field",
			params:      json.RawMessage(`{"user":null,"host":"example.com","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "missing required params: user",
		},
		{
			name:        "null host field",
			params:      json.RawMessage(`{"user":"root","host":null,"port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "missing required params: host",
		},
		{
			name:        "null port field",
			params:      json.RawMessage(`{"user":"root","host":"example.com","port":null}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "missing required params: port",
		},
		{
			name:        "wrong port type string",
			params:      json.RawMessage(`{"user":"root","host":"example.com","port":"22"}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid params",
		},
		{
			name:        "wrong port type float",
			params:      json.RawMessage(`{"user":"root","host":"example.com","port":22.5}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid params",
		},
		{
			name:        "wrong user type",
			params:      json.RawMessage(`{"user":123,"host":"example.com","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid params",
		},
		{
			name:        "empty user",
			params:      json.RawMessage(`{"user":"","host":"example.com","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid user",
		},
		{
			name:        "user with whitespace",
			params:      json.RawMessage(`{"user":"ro ot","host":"example.com","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid user",
		},
		{
			name:        "user with control char",
			params:      json.RawMessage(`{"user":"root\u0000","host":"example.com","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid user",
		},
		{
			name:        "empty host",
			params:      json.RawMessage(`{"user":"root","host":"","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid host",
		},
		{
			name:        "invalid ip host",
			params:      json.RawMessage(`{"user":"root","host":"999.999.999.999","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid host",
		},
		{
			name:        "invalid hostname",
			params:      json.RawMessage(`{"user":"root","host":"-bad.example.com","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid host",
		},
		{
			name:        "host with port",
			params:      json.RawMessage(`{"user":"root","host":"127.0.0.1:22","port":22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid host",
		},
		{
			name:        "port zero",
			params:      json.RawMessage(`{"user":"root","host":"example.com","port":0}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid port",
		},
		{
			name:        "negative port",
			params:      json.RawMessage(`{"user":"root","host":"example.com","port":-22}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid port",
		},
		{
			name:        "port out of range",
			params:      json.RawMessage(`{"user":"root","host":"example.com","port":65536}`),
			wantErrCode: ipc.ErrCodeInvalidParams,
			wantErrMsg:  "invalid port",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 合法输入只验证解析结果，避免依赖本机私钥和外部 SSH 服务。
			if tt.wantErrCode == "" {
				if _, err := ipc.ParseParams[ConnectParams](tt.params); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			resp, _ := router.Dispatch(ctx, ipc.Request{
				ID:     "connect-1",
				Method: "daemon.connection.connect",
				Params: tt.params,
			})

			if resp.Error == nil {
				t.Fatalf("expected error %q, got success result %s", tt.wantErrCode, string(resp.Result))
			}

			if resp.Error.Code != tt.wantErrCode {
				t.Errorf("error code = %q, want %q (message: %q)", resp.Error.Code, tt.wantErrCode, resp.Error.Message)
			}

			if tt.wantErrMsg != "" && !strings.Contains(resp.Error.Message, tt.wantErrMsg) {
				t.Errorf("error message = %q, want substring %q", resp.Error.Message, tt.wantErrMsg)
			}
		})
	}
}

func TestHandleConnectCreateUninitializedDaemon(t *testing.T) {
	var d *Daemon
	if _, rpcErr := d.HandleConnectCreate(t.Context(), json.RawMessage(`{"user":"root","host":"127.0.0.1","port":22}`)); rpcErr == nil || rpcErr.Code != ipc.ErrCodeInternal {
		t.Fatalf("expected internal error for nil daemon, got %+v", rpcErr)
	}

	emptyDaemon := &Daemon{}
	if _, rpcErr := emptyDaemon.HandleConnectCreate(t.Context(), json.RawMessage(`{"user":"root","host":"127.0.0.1","port":22}`)); rpcErr == nil || rpcErr.Code != ipc.ErrCodeInternal {
		t.Fatalf("expected internal error for nil connection manager, got %+v", rpcErr)
	}
}
