package integration

import (
	"os"
	"path/filepath"
	"routenest/internal/app"
	"routenest/internal/platform"
	"testing"

	"routenest/internal/accounts"
	"routenest/internal/requestlog"
)

// TestMain 把池文件与请求日志重定向到临时目录：
// 单元测试绝不读写用户真实的 .cline-accounts.json。
func TestMain(m *testing.M) {
	_ = os.Setenv(accounts.InitializeEmptyAccountStoreEnv, "true")

	// Create temp dir FIRST and set ROUTENEST_DATA_DIR so providerstate/runtime-state
	// is isolated to this test run (before app.Configure initializes them).
	tmp, err := os.MkdirTemp("", "routenest-test-*")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv(platform.DataDirEnv, tmp)

	accounts.PoolPath = filepath.Join(tmp, ".cline-accounts.json")
	requestlog.Path = filepath.Join(tmp, ".cline-request-logs.json")

	accounts.PoolMu.Lock()
	accounts.Pool = nil // 强制从临时路径重新加载
	accounts.PoolMu.Unlock()
	// Initialize the isolated store before a test server creates any other
	// installation files. Otherwise a standalone ingress test fails closed.
	accounts.LoadPool()
	if err := accounts.PoolStorageError(); err != nil {
		panic(err)
	}
	app.Configure()

	code := m.Run()

	// The process exits immediately below. Do not restore these globals while
	// server-owned cooldown recovery goroutines may still be reading them.
	os.RemoveAll(tmp)
	os.Exit(code)
}
