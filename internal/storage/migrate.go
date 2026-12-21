package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migration 描述一个待执行的迁移。SQL 迁移来自内嵌文件，Go 迁移用于需要
// 读取现有 schema 才能决定如何变更的兼容升级。
type migration struct {
	version  string
	checksum string
	apply    func(context.Context, *sql.Tx) error
}

// queryExecer 是 *sql.Conn 与 *sql.Tx 共同的查询/执行能力，供结构探测使用。
type queryExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// dbtx 是 *sql.Conn 与 *sql.Tx 的共同能力，迁移过程只使用单连接，
// 这样 PRAGMA foreign_keys 的作用域才能覆盖整次迁移。
type dbtx interface {
	queryExecer
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// Migrate 按版本顺序执行尚未应用的迁移脚本。
//
// 迁移期间关闭外键，以便 v0.1 → v2 需要重建 users 表时不会触发级联删除；
// 每个迁移仍在独立事务内执行，失败则整体回滚。完成后恢复外键并返回连接池。
func Migrate(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("获取迁移连接失败: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("关闭迁移外键检查失败: %w", err)
	}
	defer func() {
		// 连接会回到连接池，必须恢复 foreign_keys，避免后续业务连接受影响。
		_, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	}()

	if err := migrateOn(ctx, conn); err != nil {
		return err
	}
	return nil
}

func migrateOn(ctx context.Context, db dbtx) error {
	const bootstrap = `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL,
		checksum   TEXT NOT NULL DEFAULT ''
	)`
	if _, err := db.ExecContext(ctx, bootstrap); err != nil {
		return fmt.Errorf("创建迁移记录表失败: %w", err)
	}
	// 老版本的 schema_migrations 没有 checksum 列，启动时补上，已有记录留空。
	if exists, err := hasColumn(ctx, db, "schema_migrations", "checksum"); err != nil {
		return err
	} else if !exists {
		if _, err := db.ExecContext(ctx,
			`ALTER TABLE schema_migrations ADD COLUMN checksum TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("补充迁移校验和列失败: %w", err)
		}
	}

	applied, err := appliedVersions(ctx, db)
	if err != nil {
		return err
	}

	migrations, err := loadMigrations()
	if err != nil {
		return err
	}

	for _, m := range migrations {
		if stored, ok := applied[m.version]; ok {
			if stored != "" && m.checksum != "" && stored != m.checksum {
				return fmt.Errorf("迁移 %s 的校验和已变化：数据库记录 %s，当前脚本 %s；已应用迁移不可修改，请新增迁移版本",
					m.version, stored, m.checksum)
			}
			continue
		}
		if err := applyMigration(ctx, db, m); err != nil {
			return err
		}
	}
	return nil
}

func loadMigrations() ([]migration, error) {
	names, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return nil, fmt.Errorf("读取迁移脚本失败: %w", err)
	}
	var migrations []migration
	for _, entry := range names {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		name := entry.Name()
		raw, err := migrationFiles.ReadFile(path.Join("migrations", name))
		if err != nil {
			return nil, fmt.Errorf("读取迁移脚本 %s 失败: %w", name, err)
		}
		script := string(raw)
		migrations = append(migrations, migration{
			version:  strings.TrimSuffix(name, ".sql"),
			checksum: checksum(raw),
			apply: func(ctx context.Context, tx *sql.Tx) error {
				for _, statement := range splitStatements(script) {
					if _, err := tx.ExecContext(ctx, statement); err != nil {
						return err
					}
				}
				return nil
			},
		})
	}

	// 需要读取现有 schema 的兼容迁移放在 SQL 迁移之后执行。
	migrations = append(migrations, migration{
		version:  "0003_v2_compat",
		checksum: "code:0003_v2_compat:v1",
		apply:    migrateV2Compat,
	})

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].version < migrations[j].version
	})
	return migrations, nil
}

func checksum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func appliedVersions(ctx context.Context, db dbtx) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT version, checksum FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("读取已应用迁移失败: %w", err)
	}
	defer rows.Close()

	applied := map[string]string{}
	for rows.Next() {
		var version, sum string
		if err := rows.Scan(&version, &sum); err != nil {
			return nil, fmt.Errorf("读取已应用迁移失败: %w", err)
		}
		applied[version] = sum
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取已应用迁移失败: %w", err)
	}
	return applied, nil
}

func applyMigration(ctx context.Context, db dbtx, m migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启迁移事务失败: %w", err)
	}
	defer tx.Rollback()

	if err := m.apply(ctx, tx); err != nil {
		return fmt.Errorf("执行迁移 %s 失败: %w", m.version, err)
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, applied_at, checksum) VALUES (?, ?, ?)`,
		m.version, time.Now().UTC().Format(time.RFC3339), m.checksum)
	if err != nil {
		return fmt.Errorf("记录迁移 %s 失败: %w", m.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交迁移 %s 失败: %w", m.version, err)
	}
	return nil
}

// splitStatements 按分号切分 SQL 脚本，跳过单引号字符串与 -- 行注释中的分号。
func splitStatements(script string) []string {
	var (
		statements []string
		current    strings.Builder
		inString   bool
		inComment  bool
	)
	for i := 0; i < len(script); i++ {
		c := script[i]
		switch {
		case inComment:
			if c == '\n' {
				inComment = false
				current.WriteByte(c)
			}
		case inString:
			current.WriteByte(c)
			if c == '\'' {
				// SQL 中以 '' 表示字面量单引号
				if i+1 < len(script) && script[i+1] == '\'' {
					current.WriteByte('\'')
					i++
					continue
				}
				inString = false
			}
		case c == '-' && i+1 < len(script) && script[i+1] == '-':
			inComment = true
			i++
		case c == '\'':
			inString = true
			current.WriteByte(c)
		case c == ';':
			if statement := strings.TrimSpace(current.String()); statement != "" {
				statements = append(statements, statement)
			}
			current.Reset()
		default:
			current.WriteByte(c)
		}
	}
	if statement := strings.TrimSpace(current.String()); statement != "" {
		statements = append(statements, statement)
	}
	return statements
}

// hasColumn 判断表是否存在某列。
func hasColumn(ctx context.Context, db queryExecer, table, column string) (bool, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, fmt.Errorf("读取表 %s 结构失败: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid        int
			name       string
			declType   string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &declType, &notNull, &defaultVal, &pk); err != nil {
			return false, fmt.Errorf("读取表 %s 结构失败: %w", table, err)
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("读取表 %s 结构失败: %w", table, err)
	}
	return false, nil
}

// tableExists 判断表是否存在。
func tableExists(ctx context.Context, db queryExecer, table string) (bool, error) {
	var name string
	err := db.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("读取数据库结构失败: %w", err)
	}
	return true, nil
}
