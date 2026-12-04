package websocket_router

import (
	"context"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestSysCrossStack(t *testing.T) {
	_, _, connect := newSysWire(t)
	wire := connect("", "")
	_, source, _, _ := runtime.Caller(0)
	workspace := filepath.Clean(filepath.Join(filepath.Dir(source), "../../../.."))
	script := filepath.Join(workspace, "obsidian-fast-note-sync/tests/helpers/system-file-live.mjs")
	if _, err := os.Stat(filepath.Join(workspace, "obsidian-fast-note-sync/node_modules/esbuild")); err != nil {
		t.Skip("cross-stack test requires sibling plugin pnpm install")
	}
	token, err := pkgapp.NewTokenManager(pkgapp.TokenConfig{SecretKey: (&sysTestHost{}).GetAuthTokenKey(), Expiry: time.Hour}).Generate(1, "test", "", 1, "|")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "node", script, "ws://"+wire.conn.NetConn().RemoteAddr().String()+"/ws?client=obsidian&pv=2", token, t.TempDir())
	command.WaitDelay = time.Second
 output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("cross-stack: %v\n%s", err, output)
	}
	t.Log(string(output))
}
