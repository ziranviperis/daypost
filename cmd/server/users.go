package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"math/big"
	"strings"

	"daypost/internal/auth"
	"daypost/internal/config"
	"daypost/internal/domain"
	"daypost/internal/storage"
	"daypost/internal/store"
)

// runUserCommand 提供最小可用的账号管理能力（v0.1 尚无管理后台）。
//
//	daypost user add   --username <账号> [--name <显示名>] [--role member|leader|admin] [--password <口令>]
//	daypost user list
//	daypost user passwd --username <账号> [--password <新口令>]
//
// 不传 --password 时会生成随机口令并打印一次，不做任何默认口令。
func runUserCommand(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法: daypost user <add|list|passwd> [参数]")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx := context.Background()

	db, err := storage.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := storage.Migrate(ctx, db); err != nil {
		return err
	}

	st := store.New(db)
	hasher := auth.NewHasher()

	switch args[0] {
	case "add":
		return userAdd(ctx, st, hasher, args[1:])
	case "list":
		return userList(ctx, st)
	case "passwd":
		return userPasswd(ctx, st, hasher, args[1:])
	default:
		return fmt.Errorf("未知子命令 %q，可用: add / list / passwd", args[0])
	}
}

func userAdd(ctx context.Context, st *store.Store, hasher *auth.Hasher, args []string) error {
	flags := flag.NewFlagSet("user add", flag.ContinueOnError)
	username := flags.String("username", "", "登录账号")
	displayName := flags.String("name", "", "显示名，默认与账号相同")
	role := flags.String("role", domain.RoleStudent, "角色：student / teacher / admin")
	password := flags.String("password", "", "登录口令，留空则随机生成")
	orgID := flags.Int64("org", 0, "所属组织节点 ID，0 表示根组织")
	if err := flags.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*username) == "" {
		return fmt.Errorf("必须指定 --username")
	}
	switch *role {
	case domain.RoleStudent, domain.RoleTeacher, domain.RoleAdmin:
	default:
		return fmt.Errorf("--role 只能是 student / teacher / admin")
	}

	if *displayName == "" {
		*displayName = *username
	}

	secret := *password
	generated := false
	if secret == "" {
		generatedSecret, err := randomPassword()
		if err != nil {
			return err
		}
		secret = generatedSecret
		generated = true
	} else if err := auth.ValidatePassword(secret); err != nil {
		return fmt.Errorf("口令不符合策略: %w", err)
	}

	hash, err := hasher.Hash(secret)
	if err != nil {
		return err
	}

	orgUnitID := *orgID
	if orgUnitID == 0 {
		rootID, err := st.RootOrgUnitID(ctx)
		if err != nil {
			return err
		}
		orgUnitID = rootID
	}
	var orgUnit *int64
	if orgUnitID > 0 {
		orgUnit = &orgUnitID
	}

	id, err := st.CreateUser(ctx, store.CreateUserParams{
		Username:           strings.TrimSpace(*username),
		DisplayName:        *displayName,
		PasswordHash:       hash,
		PasswordAlgo:       auth.Algorithm,
		RoleCode:           *role,
		OrgUnitID:          orgUnit,
		MustChangePassword: true,
	})
	if err != nil {
		return fmt.Errorf("创建账号失败（账号可能已存在）: %w", err)
	}

	fmt.Printf("已创建账号：id=%d username=%s role=%s\n", id, *username, *role)
	if generated {
		fmt.Printf("初始口令（仅显示一次，请立即转交本人）：%s\n", secret)
	}
	return nil
}

func userList(ctx context.Context, st *store.Store) error {
	users, err := st.ListUsers(ctx)
	if err != nil {
		return err
	}
	if len(users) == 0 {
		fmt.Println("暂无账号")
		return nil
	}

	fmt.Printf("%-4s  %-16s  %-14s  %-8s  %s\n", "ID", "账号", "显示名", "角色", "状态")
	for _, user := range users {
		roles := make([]string, 0, len(user.Roles))
		for _, r := range user.Roles {
			roles = append(roles, r.Code)
		}
		fmt.Printf("%-4d  %-16s  %-14s  %-8s  %s\n",
			user.ID, user.Username, user.DisplayName, strings.Join(roles, ","), user.Status)
	}
	return nil
}

func userPasswd(ctx context.Context, st *store.Store, hasher *auth.Hasher, args []string) error {
	flags := flag.NewFlagSet("user passwd", flag.ContinueOnError)
	username := flags.String("username", "", "登录账号")
	password := flags.String("password", "", "新口令，留空则随机生成")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return fmt.Errorf("必须指定 --username")
	}

	record, err := st.AuthByUsername(ctx, *username)
	if err != nil {
		return err
	}
	if record == nil {
		return fmt.Errorf("账号 %q 不存在", *username)
	}

	secret := *password
	generated := false
	if secret == "" {
		generatedSecret, err := randomPassword()
		if err != nil {
			return err
		}
		secret = generatedSecret
		generated = true
	} else if err := auth.ValidatePassword(secret); err != nil {
		return fmt.Errorf("口令不符合策略: %w", err)
	}

	hash, err := hasher.Hash(secret)
	if err != nil {
		return err
	}
	if err := st.UpdatePassword(ctx, record.User.ID, hash, auth.Algorithm, true); err != nil {
		return err
	}
	// 改口令后强制重新登录
	if err := st.DeleteSessionsForUser(ctx, record.User.ID); err != nil {
		return err
	}

	fmt.Printf("已重置 %s 的口令，原有登录态已失效\n", *username)
	if generated {
		fmt.Printf("新口令（仅显示一次）：%s\n", secret)
	}
	return nil
}

// randomPassword 生成一个便于人工转达的随机口令。
func randomPassword() (string, error) {
	const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	const length = 16

	buf := make([]byte, length)
	for i := range buf {
		index, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", fmt.Errorf("生成随机口令失败: %w", err)
		}
		buf[i] = alphabet[index.Int64()]
	}
	return string(buf), nil
}
