package codex

import "testing"

func TestIsSharedDaemon(t *testing.T) {
	daemon := "/x/codexhome/packages/app-server-daemon/releases/0.178.0/bin/codex app-server --listen unix:// --analytics-default-enabled --managed-daemon"
	if !IsSharedDaemon(daemon) {
		t.Fatal("daemon not detected")
	}
	for _, c := range []string{"codex", "codex --no-daemon", "codex app-server --listen stdio://", "claude"} {
		if IsSharedDaemon(c) {
			t.Fatalf("%q detected as the shared daemon", c)
		}
	}
}
