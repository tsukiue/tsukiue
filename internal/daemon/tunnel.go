package daemon

import (
	"context"
	"encoding/json"
	"time"
	"tsukiue/internal/ipc"
)

type TunnelParams struct {
	ID      string `json:"id,omitempty"`
	Ref     string `json:"ref" ipc:"required"`
	Local   int    `json:"local,omitempty"`
	Remote  int    `json:"remote,omitempty"`
	Policy  string `json:"policy,omitempty"`
	Timeout int    `json:"timeout,omitempty"`
}

func (d *Daemon) tunnelHandler(action string) ipc.Handler {
	return func(_ context.Context, params json.RawMessage) (any, *ipc.RPCError) {
		if action == "list" {
			return d.connections.ListTunnels(), nil
		}

		p, rpcErr := ipc.ParseParams[TunnelParams](params)
		if rpcErr != nil {
			return nil, rpcErr
		}

		if p.Policy == "" {
			p.Policy = "graceful"
		}

		if p.Policy != "graceful" && p.Policy != "immediate" && p.Policy != "timeout" {
			return nil, &ipc.RPCError{Code: ipc.ErrCodeInvalidParams, Message: "invalid shutdown policy"}
		}

		if p.Timeout < 0 || int64(p.Timeout) > int64((1<<63-1)/time.Second) {
			return nil, &ipc.RPCError{Code: ipc.ErrCodeInvalidParams, Message: "invalid timeout"}
		}

		if p.Timeout == 0 {
			p.Timeout = 30
		}

		var result any
		var err error

		if action == "create" {
			result, err = d.connections.CreateNamedTunnel(p.Ref, p.ID, p.Local, p.Remote)
		} else {
			result, err = d.connections.TunnelAction(p.Ref, action, p.Policy, time.Duration(p.Timeout)*time.Second)
		}

		if err != nil {
			return nil, &ipc.RPCError{Code: ipc.ErrCodeInvalidParams, Message: err.Error()}
		}

		return result, nil
	}
}
