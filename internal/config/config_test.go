package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"daypost/internal/config"
	"daypost/internal/domain"
)

const testSecret = "0123456789abcdef0123456789abcdef"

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
DAYPOST_SECRET="`+testSecret+`"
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

func TestValidateRequiresSecret(t *testing.T) {
	t.Setenv("DAYPOST_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	t.Setenv("DAYPOST_SECRET", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("缺少 DAYPOST_SECRET 时应校验失败")
	}

	cfg.Secret = testSecret
	if err := cfg.Validate(); err != nil {
		t.Fatalf("补齐密钥后应校验通过: %v", err)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	t.Setenv("DAYPOST_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	t.Setenv("DAYPOST_SECRET", testSecret)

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
