// Package auth 提供口令哈希与登录会话能力。
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Algorithm 是写入 users.password_algo 的算法标识。
const Algorithm = "argon2id"

const (
	// MinPasswordLength 是所有设置/生成初始口令入口共用的最小长度。
	MinPasswordLength = 8
	// MaxPasswordLength 防止超长输入放大 argon2 的内存与 CPU 开销。
	MaxPasswordLength = 128
)

// ValidatePassword 校验新口令是否满足统一策略。登录校验不调用它，
// 以免历史短口令账号在升级后无法登录。
func ValidatePassword(password string) error {
	n := utf8.RuneCountInString(password)
	if n < MinPasswordLength {
		return fmt.Errorf("密码至少需要 %d 个字符", MinPasswordLength)
	}
	if n > MaxPasswordLength {
		return fmt.Errorf("密码不能超过 %d 个字符", MaxPasswordLength)
	}
	return nil
}

// Hasher 使用 argon2id 计算与校验口令哈希。
//
// 参数取 OWASP 推荐区间内、对家用 NAS 友好的值：64 MiB 内存、3 次迭代、2 路并行。
// 单次校验约几十毫秒，可接受且能有效抬高高频爆破的成本。
type Hasher struct {
	time    uint32
	memory  uint32
	threads uint8
	keyLen  uint32
	saltLen int
	dummy   string
}

// NewHasher 构造使用默认参数的 Hasher。
func NewHasher() *Hasher {
	h := &Hasher{
		time:    3,
		memory:  64 * 1024,
		threads: 2,
		keyLen:  32,
		saltLen: 16,
	}
	// 用于账号不存在时的等价耗时校验，避免时序差异泄露账号是否存在。
	h.dummy, _ = h.Hash("daypost.timing.placeholder")
	return h
}

// Hash 计算口令哈希，返回 PHC 字符串。
func (h *Hasher) Hash(password string) (string, error) {
	salt := make([]byte, h.saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("生成盐失败: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, h.time, h.memory, h.threads, h.keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.memory, h.time, h.threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// Verify 校验口令是否与 PHC 字符串匹配。
func (h *Hasher) Verify(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, fmt.Errorf("不支持的口令哈希格式")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, fmt.Errorf("不支持的口令哈希版本")
	}

	var (
		memory  uint32
		time    uint32
		threads uint8
	)
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false, fmt.Errorf("解析口令哈希参数失败: %w", err)
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("解析口令盐失败: %w", err)
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("解析口令摘要失败: %w", err)
	}

	actual := argon2.IDKey([]byte(password), salt, time, memory, threads, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}

// DummyVerify 在不存在的账号上执行一次等价耗时的校验。
func (h *Hasher) DummyVerify(password string) {
	_, _ = h.Verify(h.dummy, password)
}
