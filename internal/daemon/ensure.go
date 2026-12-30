package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/charmbracelet/log"
)

// EnsureRunning 确保后台 daemon 处于运行且可通信状态。
// 若 daemon 已运行并通过 IPC 握手校验，返回 (false, nil)；
// 若未运行，则拉起后台 daemon 进程并等待其就绪，成功后返回 (true, nil)。
func EnsureRunning(ctx context.Context) (bool, error) {
	if ctx == nil {
		return false, errors.New("context must not be nil")
	}

	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("ensure daemon running: %w", err)
	}

	log.Debug("Checking daemon lock...")
	held, err := IsLocked()
	if err != nil {
		log.Error("Failed to check daemon lock", "err", err)
		return false, fmt.Errorf("failed to check daemon lock: %w", err)
	}

	// 如果 daemon 已经存在，校验 IPC 握手是否就绪
	if held {
		log.Debug("Daemon lock is already held, attempting handshake...")
		if err := WaitReady(ctx); err != nil {
			log.Error("Failed to handshake with existing daemon", "err", err)
			return false, fmt.Errorf("daemon lock is held, but handshake failed: %w", err)
		}

		log.Debug("Existing daemon is ready")
		return false, nil
	}

	log.Debug("Starting daemon...")
	executable, err := os.Executable()
	if err != nil {
		log.Error("Failed to obtain the executable file path", "err", err)
		return false, fmt.Errorf("failed to obtain the executable file path: %w", err)
	}

	log.Debug(
		"Resolved executable path",
		"executable", executable,
	)

	processCmd := exec.Command(executable, "daemon", "serve")
	ConfigureProcess(processCmd)

	if err := processCmd.Start(); err != nil {
		log.Error("Failed to run daemon", "err", err)
		return false, fmt.Errorf("failed to run daemon serve: %w", err)
	}

	log.Debug(
		"Daemon process spawned",
		"pid", processCmd.Process.Pid,
	)

	// 等待新启动的 daemon 完成 IPC handshake 就绪
	log.Debug("Waiting for daemon to become ready...")
	if readyErr := WaitReady(ctx); readyErr != nil {
		log.Error("Failed to handshake with newly started daemon", "err", readyErr)
		err := fmt.Errorf("daemon handshake failed: %w", readyErr)

		killErr := processCmd.Process.Kill()
		if killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
			log.Error("Failed to kill the daemon", "err", killErr)
			return false, errors.Join(err, fmt.Errorf("failed to kill the daemon: %w", killErr))
		}

		var exitErr *exec.ExitError
		if waitErr := processCmd.Wait(); waitErr != nil && !errors.As(waitErr, &exitErr) {
			log.Error("Failed to wait for killed daemon process", "err", waitErr)
			return false, errors.Join(err, fmt.Errorf("failed to wait for daemon exit: %w", waitErr))
		}

		return false, err
	}

	log.Debug("Newly started daemon is ready", "pid", processCmd.Process.Pid)

	if err := processCmd.Process.Release(); err != nil {
		log.Warn(
			"Failed to release daemon process handle",
			"err", err,
		)
	} else {
		log.Debug("Daemon process handle released")
	}

	return true, nil
}
