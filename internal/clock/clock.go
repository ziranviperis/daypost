// Package clock 提供可替换的时间源，使日期归属规则可被测试。
package clock

import "time"

// Clock 返回当前时刻。生产使用 System，测试使用 Fixed。
type Clock interface {
	Now() time.Time
}

// System 使用系统时间。
type System struct{}

// Now 实现 Clock。
func (System) Now() time.Time { return time.Now() }

// Fixed 返回固定时刻，用于测试。
type Fixed struct {
	T time.Time
}

// Now 实现 Clock。
func (f Fixed) Now() time.Time { return f.T }
