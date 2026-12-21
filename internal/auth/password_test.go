package auth_test

import (
	"strings"
	"testing"

	"daypost/internal/auth"
)

func TestHashAndVerify(t *testing.T) {
	hasher := auth.NewHasher()

	encoded, err := hasher.Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("计算哈希失败: %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$") {
		t.Fatalf("哈希格式不符合 PHC 约定: %s", encoded)
	}

	matched, err := hasher.Verify(encoded, "correct horse battery staple")
	if err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	if !matched {
		t.Fatal("正确口令应校验通过")
	}

	matched, err = hasher.Verify(encoded, "wrong password")
	if err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	if matched {
		t.Fatal("错误口令不应校验通过")
	}
}

func TestHashIsSalted(t *testing.T) {
	hasher := auth.NewHasher()

	first, err := hasher.Hash("same-password")
	if err != nil {
		t.Fatalf("计算哈希失败: %v", err)
	}
	second, err := hasher.Hash("same-password")
	if err != nil {
		t.Fatalf("计算哈希失败: %v", err)
	}
	if first == second {
		t.Fatal("相同口令的两次哈希应因随机盐而不同")
	}
}

func TestVerifyRejectsMalformedHash(t *testing.T) {
	hasher := auth.NewHasher()

	for _, encoded := range []string{"", "plaintext", "$argon2i$v=19$m=1,t=1,p=1$aaa$bbb", "$argon2id$v=19$m=1,t=1,p=1$!!!$!!!"} {
		if _, err := hasher.Verify(encoded, "whatever"); err == nil {
			t.Errorf("非法哈希 %q 应返回错误", encoded)
		}
	}
}

func TestValidatePasswordPolicy(t *testing.T) {
	for _, password := range []string{"", "short", "1234567"} {
		if err := auth.ValidatePassword(password); err == nil {
			t.Errorf("短密码 %q 应被拒绝", password)
		}
	}
	if err := auth.ValidatePassword("12345678"); err != nil {
		t.Errorf("8 字符密码应通过: %v", err)
	}
	if err := auth.ValidatePassword(string(make([]rune, auth.MaxPasswordLength+1))); err == nil {
		t.Error("超过最大长度的密码应被拒绝")
	}
}

func TestTokenHashIsStable(t *testing.T) {
	if auth.HashToken("abc") != auth.HashToken("abc") {
		t.Fatal("同一令牌的摘要应稳定")
	}
	if auth.HashToken("abc") == auth.HashToken("abd") {
		t.Fatal("不同令牌的摘要不应相同")
	}
}
