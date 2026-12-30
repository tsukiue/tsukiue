package cmd

import (
	"bytes"
	"strings"
	"testing"
	"time"
	"tsukiue/internal/daemon"
)

func TestRenderDaemonStatusConnections(t *testing.T) {
	captureAt := time.Date(2026, 12, 30, 15, 29, 20, 0, time.UTC)

	t.Run("with connections", func(t *testing.T) {
		var buf bytes.Buffer
		renderDaemonStatus(&buf, &daemon.DaemonStatus{
			PID:       1234,
			Uptime:    5 * time.Minute,
			CaptureAt: captureAt,
			Connections: []daemon.DaemonConnectionStatus{
				{ID: "swift-fox", UUID: "550e8400-e29b-41d4-a716-446655440000"},
				{ID: "calm-owl", UUID: "ab"},
			},
		})

		got := buf.String()
		if !strings.Contains(got, "\nConnections\n") {
			t.Fatalf("missing Connections section in output:\n%s", got)
		}
		if !strings.Contains(got, "  ID: swift-fox UUID: 550e8400-e...\n") {
			t.Fatalf("expected truncated UUID line for swift-fox, got:\n%s", got)
		}
		if strings.Contains(got, "550e8400-e29b") {
			t.Fatalf("UUID should be truncated to 10 chars, got:\n%s", got)
		}
		if !strings.Contains(got, "  ID: calm-owl UUID: ab...\n") {
			t.Fatalf("expected short UUID line for calm-owl, got:\n%s", got)
		}
	})

	t.Run("no connections", func(t *testing.T) {
		var buf bytes.Buffer
		renderDaemonStatus(&buf, &daemon.DaemonStatus{
			PID:         1234,
			Uptime:      time.Minute,
			CaptureAt:   captureAt,
			Connections: []daemon.DaemonConnectionStatus{},
		})

		got := buf.String()
		if !strings.Contains(got, "\nConnections\n  None\n") {
			t.Fatalf("expected empty Connections section with None, got:\n%s", got)
		}
	})

	t.Run("daemon stopped", func(t *testing.T) {
		var buf bytes.Buffer
		renderDaemonStatus(&buf, nil)

		got := buf.String()
		if strings.Contains(got, "Connections") {
			t.Fatalf("stopped daemon should not render Connections section:\n%s", got)
		}
	})
}
