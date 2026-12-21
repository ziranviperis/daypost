// Package config 负责从环境变量与 .env 文件加载运行期配置。
//
// 加载优先级：环境变量 > .env 文件 > 内置默认值。
package config

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"daypost/internal/domain"
)

// Config 是服务运行所需的全部配置。
type Config struct {
	Listen         string
	DataDir        string
	DBPath         string
	Debug          bool
	AdminUser      string
	AdminName      string
	AdminPassword  string
	Timezone       string
	BackfillDays   int
	SubmitDeadline domain.Deadline
	DeadlineSpec   string
	SessionTTL     time.Duration
	LogLevel       string
	SecureCookie   bool // 会话 Cookie 是否带 Secure（HTTPS 部署时打开）
	TrustProxy     bool // 是否信任 X-Forwarded-For 里的客户端 IP
	// TrustedProxies 是允许注入 X-Forwarded-For 的反向代理地址（IP 或 CIDR）。
	TrustedProxies []string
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

	debug := get("DAYPOST_DEBUG", "") == "1" || strings.EqualFold(get("DAYPOST_DEBUG", ""), "true")
	secureCookie := get("DAYPOST_SECURE_COOKIE", "") == "1" || strings.EqualFold(get("DAYPOST_SECURE_COOKIE", ""), "true")
	trustProxy := get("DAYPOST_TRUST_PROXY", "") == "1" || strings.EqualFold(get("DAYPOST_TRUST_PROXY", ""), "true")
	dataDir := get("DAYPOST_DATA_DIR", "")
	if dataDir == "" {
		if debug {
			// debug 默认把报告文件与附件也放到临时目录，不污染工作目录
			dataDir = filepath.Join(os.TempDir(), "daypost-debug")
		} else {
			dataDir = "./data"
		}
	}
	dbPath := get("DAYPOST_DB_PATH", "")
	if dbPath == "" {
		if debug {
			dbPath = ":memory:"
		} else {
			dbPath = filepath.Join(dataDir, "daypost.db")
		}
	}

	cfg := &Config{
		Listen:         get("DAYPOST_LISTEN", ":8080"),
		DataDir:        dataDir,
		DBPath:         dbPath,
		Debug:          debug,
		AdminUser:      get("DAYPOST_ADMIN_USER", "admin"),
		AdminName:      get("DAYPOST_ADMIN_NAME", ""),
		AdminPassword:  get("DAYPOST_ADMIN_PASSWORD", ""),
		Timezone:       get("DAYPOST_TIMEZONE", "Asia/Shanghai"),
		DeadlineSpec:   get("DAYPOST_SUBMIT_DEADLINE", "24:00"),
		LogLevel:       get("DAYPOST_LOG_LEVEL", "info"),
		SecureCookie:   secureCookie,
		TrustProxy:     trustProxy,
		TrustedProxies: splitList(get("DAYPOST_TRUSTED_PROXIES", "")),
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
func (c *Config) Validate() error {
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
	// 开启 TrustProxy 但没有可信代理列表时不拒绝启动：运行时将忽略
	// X-Forwarded-For 并回退到直连地址（安全默认），由主程序记录告警。
	for _, entry := range c.TrustedProxies {
		if !validProxyEntry(entry) {
			return fmt.Errorf("DAYPOST_TRUSTED_PROXIES 中的 %q 不是合法的 IP 或 CIDR", entry)
		}
	}
	return nil
}

func splitList(raw string) []string {
	var out []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func validProxyEntry(entry string) bool {
	if net.ParseIP(entry) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(entry)
	return err == nil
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
