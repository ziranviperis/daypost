package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientIPIgnoresForwardedHeaderFromUntrustedPeer(t *testing.T) {
	d := Deps{TrustProxy: true, TrustedProxies: []string{"10.0.0.0/8"}}
	d.trustedNets = parseTrustedNets(d.TrustedProxies)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "192.168.1.50:12345"
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := d.clientIP(request); got != "192.168.1.50" {
		t.Fatalf("不可信来源的 XFF 不应被采信，实际 %q", got)
	}
}

func TestClientIPWalksTrustedProxyChainFromRight(t *testing.T) {
	d := Deps{TrustProxy: true, TrustedProxies: []string{"10.0.0.0/8", "172.16.0.0/12"}}
	d.trustedNets = parseTrustedNets(d.TrustedProxies)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "10.0.0.2:12345"
	request.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1, 172.16.1.5")
	if got := d.clientIP(request); got != "203.0.113.9" {
		t.Fatalf("可信代理链应解析到最左侧非代理客户端，实际 %q", got)
	}

	request.Header.Set("X-Forwarded-For", "not-an-ip, 10.0.0.1")
	if got := d.clientIP(request); got != "10.0.0.2" {
		t.Fatalf("不可解析的 XFF 条目应跳过并回退到直连代理，实际 %q", got)
	}
}

func TestClientIPWithoutTrustProxy(t *testing.T) {
	d := Deps{TrustedProxies: []string{"10.0.0.0/8"}}
	d.trustedNets = parseTrustedNets(d.TrustedProxies)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "10.0.0.2:12345"
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := d.clientIP(request); got != "10.0.0.2" {
		t.Fatalf("未开启 TrustProxy 时必须使用连接地址，实际 %q", got)
	}
}

func TestLoginLimiterAccountAndIPThresholds(t *testing.T) {
	l := newLoginLimiter()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

	for i := 0; i < loginMaxUserFailures; i++ {
		l.fail("192.168.1.10", "alice", now.Add(time.Duration(i)*time.Second))
	}
	if !l.blocked("192.168.1.10", "alice", now.Add(10*time.Second)) {
		t.Fatal("同账号连续失败应被锁定")
	}
	if l.blocked("192.168.1.10", "bob", now.Add(10*time.Second)) {
		t.Fatal("其他账号不应因 alice 的失败被锁定")
	}

	// 同 IP 下不同账号累计到 IP 阈值后才锁定该 IP。
	ip := "192.168.1.20"
	for i := 0; i < loginMaxIPFailures-1; i++ {
		l.fail(ip, "user-"+string(rune('a'+i%26)), now.Add(time.Duration(i)*time.Second))
	}
	if l.blocked(ip, "fresh-user", now.Add(30*time.Second)) {
		t.Fatal("IP 尚未达到阈值时不应锁定")
	}
	l.fail(ip, "last-user", now.Add(30*time.Second))
	if !l.blocked(ip, "fresh-user", now.Add(31*time.Second)) {
		t.Fatal("IP 达到阈值后应锁定该 IP")
	}

	// 窗口过期后应自动解除并清理记录。
	later := now.Add(loginLockWindow + time.Minute)
	if l.blocked(ip, "fresh-user", later) {
		t.Fatal("锁定窗口过期后应解除")
	}
}
