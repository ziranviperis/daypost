package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"
)

// accountsCookieName 保存本浏览器里已登录过的账号会话（仅服务端可读），
// 用于「账号快捷切换」时无需重新输入密码。
const accountsCookieName = "daypost_accounts"

const maxSwitchAccounts = 5

type switchAccount struct {
	Username string `json:"u"`
	Token    string `json:"t"`
}

func (d Deps) readSwitchAccounts(r *http.Request) []switchAccount {
	cookie, err := r.Cookie(accountsCookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return nil
	}
	var accounts []switchAccount
	if err := json.Unmarshal(raw, &accounts); err != nil {
		return nil
	}
	return accounts
}

func (d Deps) writeSwitchAccounts(w http.ResponseWriter, accounts []switchAccount) {
	ttl := d.Sessions.TTL()
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	if len(accounts) == 0 {
		http.SetCookie(w, &http.Cookie{
			Name:     accountsCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   d.SecureCookie,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
		return
	}
	raw, err := json.Marshal(accounts)
	if err != nil {
		d.Logger.Warn("保存账号切换记录失败", "error", err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     accountsCookieName,
		Value:    base64.RawURLEncoding.EncodeToString(raw),
		Path:     "/",
		HttpOnly: true,
		Secure:   d.SecureCookie,
		SameSite: http.SameSiteLaxMode,
		Expires:  d.Clock.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	})
}

// rememberSwitchAccount 记录刚登录成功的账号会话，供后续免密切换。
func (d Deps) rememberSwitchAccount(w http.ResponseWriter, r *http.Request, username, token string) {
	if username == "" || token == "" {
		return
	}
	accounts := d.readSwitchAccounts(r)
	kept := make([]switchAccount, 0, len(accounts)+1)
	kept = append(kept, switchAccount{Username: username, Token: token})
	for _, acc := range accounts {
		if acc.Username == username || acc.Token == token {
			continue
		}
		kept = append(kept, acc)
	}
	if len(kept) > maxSwitchAccounts {
		kept = kept[:maxSwitchAccounts]
	}
	d.writeSwitchAccounts(w, kept)
}

// forgetSwitchAccount 从浏览器记录里移除满足条件的账号会话。
func (d Deps) forgetSwitchAccount(w http.ResponseWriter, r *http.Request, match func(switchAccount) bool) {
	accounts := d.readSwitchAccounts(r)
	kept := make([]switchAccount, 0, len(accounts))
	for _, acc := range accounts {
		if !match(acc) {
			kept = append(kept, acc)
		}
	}
	d.writeSwitchAccounts(w, kept)
}
