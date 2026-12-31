package connection

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/crypto/ssh"
)

// keepAlive 串行发送探测。超时关闭底层会话，同时唤醒 SendRequest 和 client.Wait。
func keepAlive(ctx context.Context, client *ssh.Client, interval, timeout time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}

		timedOut := make(chan struct{})
		watchdog := time.AfterFunc(timeout, func() {
			client.Close()
			close(timedOut)
		})

		// 有些服务器会明确拒绝不支持的全局请求，收到拒绝也说明对端仍能响应。
		_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
		if !watchdog.Stop() {
			<-timedOut
			return fmt.Errorf("SSH keepalive timed out after %s", timeout)
		}

		if err != nil {
			// 正常断线时保留 Wait 返回的原因。
			if ctx.Err() != nil {
				return nil
			}

			client.Close()
			return fmt.Errorf("SSH keepalive failed: %w", err)
		}

		timer.Reset(interval)
	}
}
