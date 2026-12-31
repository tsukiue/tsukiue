package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/charmbracelet/log"
)

func Serve(ctx context.Context, listener net.Listener, router *Router) error {
	if listener == nil {
		return errors.New("listener must not be nil")
	}

	if router == nil {
		return errors.New("router must not be nil")
	}

	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(ctx)

	stopListener := context.AfterFunc(ctx, func() {
		_ = listener.Close()
	})

	defer func() {
		stopListener()
		cancel()
		_ = listener.Close()
		wg.Wait()
	}()

	for {
		conn, err := listener.Accept()
		if err != nil {
			// 如果连接被关闭并且是 ctx 取消导致的，属于正常退出
			if ctx.Err() != nil {
				return nil
			}

			// listener 被外部主动关闭时直接退出，避免死循环
			if errors.Is(err, net.ErrClosed) {
				return fmt.Errorf("accept connection: %w", err)
			}

			return fmt.Errorf("accept connection: %w", err)
		}

		if ctx.Err() != nil {
			_ = conn.Close()
			return nil
		}

		wg.Go(func() {
			handleConn(ctx, conn, router)
		})
	}
}

func handleConn(ctx context.Context, conn net.Conn, router *Router) {
	defer conn.Close()

	if ctx.Err() != nil {
		return
	}

	// 解码前无法判断方法，先限制读取请求的时间。
	acceptedAt := time.Now()
	connCtx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	// ctx 取消时主动关闭已建立的连接，打断阻塞中的读写操作
	stop := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	defer stop()

	if deadline, ok := connCtx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			if ctx.Err() != nil {
				log.Debug("IPC connection closed before setting deadline", "err", ctx.Err())
				return
			}

			log.Error("Failed to set connection deadline", "err", err)
			return
		}
	}

	codec := NewCodec(conn, conn)

	var req Request
	if err := codec.Decode(&req); err != nil {
		handleDecodeError(ctx, connCtx, codec, req.ID, err)
		return
	}

	// 从接收连接时开始计时。给服务端写回和客户端接收各留一秒。
	if timeout := callTimeout(req.Method); timeout > defaultTimeout {
		cancel()
		handlerCtx, stopHandler := context.WithDeadline(ctx, acceptedAt.Add(timeout-2*time.Second))
		defer stopHandler()

		connCtx = handlerCtx
		if err := conn.SetWriteDeadline(acceptedAt.Add(timeout - time.Second)); err != nil {
			log.Error("Failed to update IPC response deadline", "err", err)
			return
		}
	}

	log.Debug("Dispatching IPC request", "id", req.ID, "method", req.Method)
	startedAt := time.Now()
	resp, afterResponse := router.Dispatch(connCtx, req)
	if resp.Error != nil {
		log.Debug("IPC request failed", "id", req.ID, "method", req.Method, "code", resp.Error.Code, "elapsed", time.Since(startedAt))
	} else {
		log.Debug("IPC request handled", "id", req.ID, "method", req.Method, "elapsed", time.Since(startedAt))
	}

	if ctx.Err() != nil {
		log.Debug("IPC connection closed before writing response", "err", ctx.Err())
		return
	}

	if writeResponse(ctx, connCtx, codec, resp) &&
		resp.Error == nil &&
		afterResponse != nil {

		// 先解除当前连接的 ctx 取消回调，再执行 afterResponse（例如 Shutdown 取消服务端 ctx）
		stop()
		afterResponse()
	}
}

func handleDecodeError(ctx, connCtx context.Context, codec *Codec, reqID string, err error) {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		cancelErr := ctx.Err()
		if cancelErr == nil {
			cancelErr = err
		}
		log.Debug("IPC connection closed due to context cancellation", "err", cancelErr)
		return
	}

	// 网络读取超时
	if isTimeoutError(connCtx, err) {
		log.Warn("IPC connection read timed out", "err", err)
		return
	}

	// 客户端未发送请求即关闭连接
	if errors.Is(err, io.EOF) {
		log.Debug("IPC client closed connection before sending request")
		return
	}

	//单条请求消息超过 MaxMessageSize
	if errors.Is(err, ErrMessageTooLarge) {
		log.Warn("IPC request exceeds max message size", "err", err)
		writeResponse(ctx, connCtx, codec, Response{
			ID: reqID,
			Error: &RPCError{
				Code:    ErrCodeInvalidRequest,
				Message: fmt.Sprintf("request exceeds max message size (%d bytes)", MaxMessageSize),
			},
		})
		return
	}

	// JSON 语法错误或字段类型不匹配
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntaxErr) || errors.As(err, &typeErr) || errors.Is(err, io.ErrUnexpectedEOF) {
		log.Warn("Failed to decode IPC request JSON", "err", err)
		writeResponse(ctx, connCtx, codec, Response{
			ID: reqID,
			Error: &RPCError{
				Code:    ErrCodeInvalidRequest,
				Message: fmt.Sprintf("invalid json request: %v", err),
			},
		})
		return
	}

	log.Error("Failed to read IPC request", "err", err)
}

func writeResponse(ctx, connCtx context.Context, codec *Codec, resp Response) bool {
	if err := codec.Encode(resp); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			log.Debug("IPC connection closed while writing response", "id", resp.ID, "err", err)
			return false
		}

		if isTimeoutError(connCtx, err) {
			log.Warn("IPC connection write timed out", "id", resp.ID, "err", err)
			return false
		}

		if errors.Is(err, ErrMessageTooLarge) {
			log.Error("IPC response exceeds max message size", "id", resp.ID, "err", err)
			fallback := Response{
				ID: resp.ID,
				Error: &RPCError{
					Code:    ErrCodeInternal,
					Message: fmt.Sprintf("response exceeds max message size (%d bytes)", MaxMessageSize),
				},
			}
			if fallbackErr := codec.Encode(fallback); fallbackErr != nil && ctx.Err() == nil {
				log.Error("Failed to write fallback IPC error response", "id", resp.ID, "err", fallbackErr)
			}
			return false
		}

		log.Error("Failed to write IPC response", "id", resp.ID, "err", err)
		return false
	}

	return true
}

func isTimeoutError(ctx context.Context, err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}

	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
