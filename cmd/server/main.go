// Command server 启动 Daypost 服务。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	// 内嵌时区数据库：运行镜像里没有 /usr/share/zoneinfo 也能解析 DAYPOST_TIMEZONE
	_ "time/tzdata"

	"daypost/internal/auth"
	"daypost/internal/clock"
	"daypost/internal/config"
	"daypost/internal/domain"
	"daypost/internal/httpapi"
	"daypost/internal/report"
	"daypost/internal/storage"
	"daypost/internal/store"
	"daypost/internal/webui"
)

// version 可在构建时通过 -ldflags "-X main.version=..." 注入。
var version = "dev"

func main() {
	// 容器健康检查子命令：distroless 镜像里没有 curl，靠自身二进制探活。
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := healthcheck(); err != nil {
			fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 账号管理子命令
	if len(os.Args) > 1 && os.Args[1] == "user" {
		if err := runUserCommand(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "daypost user: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "daypost: %v\n", err)
		os.Exit(1)
	}
}

// healthcheck 请求本机健康检查接口。
func healthcheck() error {
	listen := os.Getenv("DAYPOST_LISTEN")
	if listen == "" {
		listen = ":8080"
	}

	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("无法解析监听地址 %q: %w", listen, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}

	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("健康检查状态码 %d", response.StatusCode)
	}
	return nil
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)
	if cfg.TrustProxy && len(cfg.TrustedProxies) == 0 {
		logger.Warn("DAYPOST_TRUST_PROXY 已开启但未配置 DAYPOST_TRUSTED_PROXIES，将忽略 X-Forwarded-For 并使用直连地址")
	}

	location, err := cfg.Location()
	if err != nil {
		return fmt.Errorf("解析业务时区失败: %w", err)
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	db, err := storage.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := storage.Migrate(runCtx, db); err != nil {
		return err
	}

	st := store.New(db)
	hasher := auth.NewHasher()

	if err := seedUsers(runCtx, st, hasher, cfg, logger); err != nil {
		return err
	}

	files, err := report.NewFiles(cfg.DataDir)
	if err != nil {
		return err
	}

	attachments, err := report.NewAttachmentService(st, cfg.DataDir)
	if err != nil {
		return err
	}

	reports := &report.Service{
		Store:        st,
		Files:        files,
		Clock:        clock.System{},
		Location:     location,
		Deadline:     cfg.SubmitDeadline,
		BackfillDays: cfg.BackfillDays,
		Logger:       logger,
	}
	// 先把 v0.1 的旧草稿迁移并登记附件，再启动后台清理，避免旧草稿里的
	// 图片在第一次孤儿清理时被误删。
	if err := reports.MigrateLegacyDrafts(runCtx); err != nil {
		logger.Warn("迁移旧版草稿失败，继续启动", "error", err)
	}

	bundle, err := webui.New()
	if err != nil {
		return err
	}

	sessions := auth.NewManager(st, clock.System{}, cfg.SessionTTL)

	router := httpapi.NewRouter(httpapi.Deps{
		Store:          st,
		Sessions:       sessions,
		Passwords:      hasher,
		Reports:        reports,
		Attachments:    attachments,
		Web:            bundle,
		Clock:          clock.System{},
		Logger:         logger,
		Version:        version,
		Debug:          cfg.Debug,
		SecureCookie:   cfg.SecureCookie,
		TrustProxy:     cfg.TrustProxy,
		TrustedProxies: cfg.TrustedProxies,
		AdminUser:      cfg.AdminUser,
	})

	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go janitor(runCtx, st, attachments, logger)

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("服务已启动",
			"addr", cfg.Listen,
			"version", version,
			"db", cfg.DBPath,
			"debug", cfg.Debug,
			"reports_dir", files.Root(),
			"timezone", cfg.Timezone,
			"deadline", cfg.DeadlineSpec,
			"backfill_days", cfg.BackfillDays)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		return fmt.Errorf("HTTP 服务异常退出: %w", err)
	case <-stop:
		logger.Info("收到退出信号，开始优雅关闭")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()

	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("优雅关闭失败: %w", err)
	}
	cancelRun()
	logger.Info("服务已停止")
	return nil
}

// seedUsers 在库中没有任何用户时创建初始账号。
//
// 非 debug：用 DAYPOST_ADMIN_PASSWORD 创建超级管理员，未设置则直接报错。
// debug：额外创建演示账号，口令与账号相同；其中 stu4 同时是学生与管理员，admin 是超级管理员。
func seedUsers(ctx context.Context, st *store.Store, hasher *auth.Hasher, cfg *config.Config, logger *slog.Logger) error {
	count, err := st.CountUsers(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	orgUnitID, err := st.RootOrgUnitID(ctx)
	if err != nil {
		return err
	}
	var orgUnit *int64
	if orgUnitID > 0 {
		orgUnit = &orgUnitID
	}

	create := func(username, password, displayName, role string, extraRoles []string, org *int64, roleGroup *int64, mustChange bool) error {
		hash, err := hasher.Hash(password)
		if err != nil {
			return err
		}
		id, err := st.CreateUser(ctx, store.CreateUserParams{
			Username:           username,
			DisplayName:        displayName,
			PasswordHash:       hash,
			PasswordAlgo:       auth.Algorithm,
			RoleCode:           role,
			ExtraRoles:         extraRoles,
			OrgUnitID:          org,
			RoleGroupID:        roleGroup,
			MustChangePassword: mustChange,
		})
		if err != nil {
			return err
		}
		logger.Info("已创建初始账号", "username", username, "role", role, "id", id)
		return nil
	}

	if cfg.Debug {
		// 调试数据：两个组 + 几个学生 + 一个只管理 A 组的教师 + 管理员
		groupA, err := st.CreateGroup(ctx, orgUnitID, "A 组")
		if err != nil {
			return err
		}
		groupB, err := st.CreateGroup(ctx, orgUnitID, "B 组")
		if err != nil {
			return err
		}

		demos := []struct {
			username, password, displayName, role string
			extraRoles                            []string
			org                                   *int64
			roleGroup                             *int64
		}{
			{"stu1", "stu1", "学生 stu1", domain.RoleStudent, nil, &groupA, nil},
			{"stu2", "stu2", "学生 stu2", domain.RoleStudent, nil, &groupA, nil},
			{"stu3", "stu3", "学生 stu3", domain.RoleStudent, nil, &groupA, nil},
			// stu4 同时拥有管理员身份：管理员不是与学生/教师互斥的角色
			{"stu4", "stu4", "学生 stu4", domain.RoleStudent, []string{domain.RoleAdmin}, &groupB, nil},
			{"teacher1", "teacher1", "教师 teacher1", domain.RoleTeacher, nil, orgUnit, &groupA},
			// admin 是独立的超级管理员账号
			{"admin", "admin", "管理员", domain.RoleAdmin, nil, orgUnit, nil},
		}
		for _, demo := range demos {
			if err := create(demo.username, demo.password, demo.displayName, demo.role, demo.extraRoles, demo.org, demo.roleGroup, false); err != nil {
				return err
			}
		}
		logger.Info("debug 模式已创建演示账号（口令与账号相同）",
			"students", "stu1..stu4", "teacher", "teacher1/teacher1（A 组）",
			"student_admin", "stu4/stu4", "super_admin", "admin/admin")
		return nil
	}

	if strings.TrimSpace(cfg.AdminPassword) == "" {
		return fmt.Errorf("首次启动需要设置 DAYPOST_ADMIN_PASSWORD 以创建初始管理员账号")
	}
	if err := auth.ValidatePassword(cfg.AdminPassword); err != nil {
		return fmt.Errorf("DAYPOST_ADMIN_PASSWORD 不符合密码策略: %w", err)
	}
	return create(cfg.AdminUser, cfg.AdminPassword, cfg.AdminName, domain.RoleAdmin, nil, orgUnit, nil, true)
}

// janitor 定期清理过期会话与孤儿附件。
func janitor(ctx context.Context, st *store.Store, attachments *report.AttachmentService, logger *slog.Logger) {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()

	runOnce := func() {
		removed, err := st.DeleteExpiredSessions(ctx, time.Now())
		if err != nil {
			logger.Warn("清理过期会话失败", "error", err)
		} else if removed > 0 {
			logger.Info("已清理过期会话", "count", removed)
		}
		// 仅清理「未绑定报告且超过 24 小时」的孤儿附件，给刚上传还没提交的图留窗口
		if attachments != nil {
			n, err := attachments.CleanupOrphans(ctx, time.Now().Add(-24*time.Hour))
			if err != nil {
				logger.Warn("清理孤儿附件失败", "error", err)
			} else if n > 0 {
				logger.Info("已清理孤儿附件", "count", n)
			}
		}
	}

	runOnce()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

func newLogger(level string) *slog.Logger {
	var parsed slog.Level
	switch level {
	case "debug":
		parsed = slog.LevelDebug
	case "warn":
		parsed = slog.LevelWarn
	case "error":
		parsed = slog.LevelError
	default:
		parsed = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: parsed}))
}
