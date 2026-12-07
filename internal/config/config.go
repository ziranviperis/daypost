// Package config 负责从环境变量与 .env 文件加载运行期配置。
//
// 加载优先级：环境变量 > .env 文件 > 内置默认值。
// 敏感项（SECRET、管理员密码）不会出现在日志中。
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"daypost/internal/domain"
)

// Config 是服务运行所需的全部配置。
type Config struct {
	Listen         string          // 监听地址，如 :8080
	DataDir        string          // 数据目录（数据库 + 报告文件 + 备份）
	DBPath         string          // SQLite 文件路径
	Secret         string          // 会话签名密钥，长度 >= 32
	AdminUser      string          // 初始管理员账号
	AdminName      string          // 初始管理员显示名，默认与账号一致
	AdminPassword  string          // 初始管理员密码，仅在首次初始化时需要
	Timezone       string          // 业务时区
	BackfillDays   int             // 允许补交的最大回溯天数
	SubmitDeadline domain.Deadline // 当日按时提交的截止时刻；零值表示不设截止
	DeadlineSpec   string          // 截止时刻的原始配置值，仅用于日志
	SessionTTL     time.Duration   // 登录态有效期
	LogLevel       string          // debug/info/warn/error
}

// Location 解析业务时区。
func (c *Config) Location() (*time.Location, error) {
	return time.LoadLocation(c.Timezone)
}

// Load 读取配置并做基本校验。
func Load() (*Config, error) {
	fileVals, err := readEnvFile(envOr("DAYPOST_ENV_FILE", ".env"))
	if err != nil {
		return nil, err
	}

	get := func(key, def string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
		if v, ok := fileVals[key]; ok && v != "" {
			return v
		}
		return def
	}

	dataDir := get("DAYPOST_DATA_DIR", "./data")

	cfg := &Config{
		Listen:        get("DAYPOST_LISTEN", ":8080"),
		DataDir:       dataDir,
		DBPath:        get("DAYPOST_DB_PATH", filepath.Join(dataDir, "daypost.db")),
		Secret:        get("DAYPOST_SECRET", ""),
		AdminUser:     get("DAYPOST_ADMIN_USER", "admin"),
		AdminName:     get("DAYPOST_ADMIN_NAME", ""),
		AdminPassword: get("DAYPOST_ADMIN_PASSWORD", ""),
		Timezone:      get("DAYPOST_TIMEZONE", "Asia/Shanghai"),
		DeadlineSpec:  get("DAYPOST_SUBMIT_DEADLINE", "24:00"),
		LogLevel:      get("DAYPOST_LOG_LEVEL", "info"),
	}

	if cfg.AdminName == "" {
		cfg.AdminName = cfg.AdminUser
	}

	backfill, err := strconv.Atoi(get("DAYPOST_BACKFILL_DAYS", "7"))
	if err != nil || backfill < 0 {
		return nil, fmt.Errorf("DAYPOST_BACKFILL_DAYS 必须是非负整数")
	}
	cfg.BackfillDays = backfill

	deadline, err := domain.ParseDeadline(cfg.DeadlineSpec)
	if err != nil {
		return nil, fmt.Errorf("DAYPOST_SUBMIT_DEADLINE 非法: %w", err)
	}
	cfg.SubmitDeadline = deadline

	ttl, err := time.ParseDuration(get("DAYPOST_SESSION_TTL", "168h"))
	if err != nil || ttl <= 0 {
		return nil, fmt.Errorf("DAYPOST_SESSION_TTL 必须是合法的正时长，例如 168h")
	}
	cfg.SessionTTL = ttl

	return cfg, nil
}

// Validate 校验服务运行所需的完整配置。
//
// 单独暴露是因为命令行子命令（如 user list）只需要数据库路径，
// 不应被「缺少会话密钥」挡住。
func (c *Config) Validate() error {
	if len(c.Secret) < 32 {
		return fmt.Errorf("DAYPOST_SECRET 至少需要 32 个字符，可用 `openssl rand -base64 48` 生成")
	}
	if c.Listen == "" {
		return fmt.Errorf("DAYPOST_LISTEN 不能为空")
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return fmt.Errorf("DAYPOST_TIMEZONE 无法解析: %w", err)
	}
	if _, err := domain.ParseDeadline(c.DeadlineSpec); err != nil {
		return fmt.Errorf("DAYPOST_SUBMIT_DEADLINE 非法: %w", err)
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("DAYPOST_LOG_LEVEL 只能是 debug/info/warn/error")
	}
	return nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// readEnvFile 解析简单的 KEY=VALUE 文件；文件不存在时返回空集合。
func readEnvFile(path string) (map[string]string, error) {
	values := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return values, nil
		}
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if key != "" {
			values[key] = value
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	return values, nil
}
