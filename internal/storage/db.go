// Package storage 负责数据库连接与迁移。
package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // 纯 Go 的 SQLite 驱动，无需 CGO，便于交叉编译到 NAS
)

// IsMemory 判断路径是否表示内存数据库。
func IsMemory(path string) bool { return path == ":memory:" }

// Open 打开 SQLite 数据库并设置运行期 pragma。
//
// path 传 ":memory:" 时使用共享缓存的内存库并只保留一个连接，
// 供 debug 模式使用：进程退出即清空，不落任何文件。
func Open(path string) (*sql.DB, error) {
	var dsn string
	if IsMemory(path) {
		dsn = "file::memory:?cache=shared&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	} else {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("创建数据库目录失败: %w", err)
			}
		}
		// WAL：读写不互斥；busy_timeout：写入竞争者自动等待而不是立刻报错；
		// foreign_keys：SQLite 默认关闭外键，必须显式打开。
		dsn = fmt.Sprintf(
			"file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)",
			path,
		)
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	if IsMemory(path) {
		// 内存库在连接全部关闭时会消失，这里固定为单连接。
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		// 小团队场景：读多写少，少量连接即可。
		db.SetMaxOpenConns(4)
		db.SetMaxIdleConns(4)
	}

	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}
	return db, nil
}
