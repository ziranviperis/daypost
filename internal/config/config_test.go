package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"daypost/internal/config"
	"daypost/internal/domain"
)

func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入 .env 失败: %v", err)
	}
	return path
}

func TestLoadPrecedence(t *testing.T) {
	envFile := writeEnvFile(t, `# 注释行
DAYPOST_LISTEN=:9000
DAYPOST_TIMEZONE=Asia/Tokyo
DAYPOST_BACKFILL_DAYS=3
`)
	t.Setenv("DAYPOST_ENV_FILE", envFile)
	// 环境变量优先于 .env
	t.Setenv("DAYPOST_TIMEZONE", "Asia/Shanghai")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}

	if cfg.Listen != ":9000" {
		t.Errorf("Listen = %q，期望 :9000（来自 .env）", cfg.Listen)
	}
	if cfg.Timezone != "Asia/Shanghai" {
		t.Errorf("Timezone = %q，期望环境变量覆盖 .env", cfg.Timezone)
	}
	if cfg.BackfillDays != 3 {
		t.Errorf("BackfillDays = %d，期望 3", cfg.BackfillDays)
	}
	if cfg.DataDir != "./data" {
		t.Errorf("DataDir = %q，期望默认 ./data", cfg.DataDir)
	}
	if cfg.AdminName != cfg.AdminUser {
		t.Errorf("AdminName 默认应与账号一致，得到 %q / %q", cfg.AdminName, cfg.AdminUser)
	}
}

func TestDebugUsesMemoryDB(t *testing.T) {
	t.Setenv("DAYPOST_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	t.Setenv("DAYPOST_DEBUG", "1")
	t.Setenv("DAYPOST_DB_PATH", "")
	t.Setenv("DAYPOST_DATA_DIR", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if !cfg.Debug {
		t.Fatal("DAYPOST_DEBUG=1 时 Debug 应为 true")
	}
	if cfg.DBPath != ":memory:" {
		t.Errorf("DBPath = %q，期望 :memory:", cfg.DBPath)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	t.Setenv("DAYPOST_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))

	cases := []struct {
		name  string
		key   string
		value string
	}{
		{"时区非法", "DAYPOST_TIMEZONE", "Mars/Olympus"},
		{"日志级别非法", "DAYPOST_LOG_LEVEL", "verbose"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			cfg, err := config.Load()
			if err == nil {
				err = cfg.Validate()
			}
			if err == nil {
				t.Fatalf("%s 应报错", tc.name)
			}
		})
	}
}

func TestTrustProxyConfiguration(t *testing.T) {
	t.Setenv("DAYPOST_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	t.Setenv("DAYPOST_TRUST_PROXY", "1")
	t.Setenv("DAYPOST_TRUSTED_PROXIES", "")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("没有可信代理列表时应安全降级而不是拒绝启动: %v", err)
	}

	t.Setenv("DAYPOST_TRUSTED_PROXIES", "127.0.0.1, 172.16.0.0/12")
	cfg, err = config.Load()
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("合法可信代理配置不应报错: %v", err)
	}
	if len(cfg.TrustedProxies) != 2 {
		t.Fatalf("可信代理列表解析错误: %+v", cfg.TrustedProxies)
	}

	t.Setenv("DAYPOST_TRUSTED_PROXIES", "not-an-ip")
	cfg, err = config.Load()
	if err == nil {
		err = cfg.Validate()
	}
	if err == nil {
		t.Fatal("非法可信代理地址应报错")
	}
}

func TestDeadlineAt(t *testing.T) {
	deadline, err := domain.ParseDeadline("09:30")
	if err != nil {
		t.Fatalf("解析截止时刻失败: %v", err)
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("加载时区失败: %v", err)
	}
	day := time.Date(2026, 12, 7, 15, 0, 0, 0, loc)

	got := deadline.At(day)
	want := time.Date(2026, 12, 7, 9, 30, 0, 0, loc)
	if !got.Equal(want) {
		t.Errorf("截止时刻 = %v，期望 %v", got, want)
	}
}
