#!/usr/bin/env bash
#
# 打印数据库关键内容，用于人工核对：
#   - 用户、角色、权限
#   - 报告字段定义（页面文案来源）
#   - 界面文案数量
#   - 报告记录与版本历史
#   - group 层级的预留情况
#
# 用法：./scripts/db-inspect.sh [数据库路径]

set -euo pipefail

DB="${1:-./data/daypost.db}"

if [ ! -f "$DB" ]; then
  echo "未找到数据库：$DB" >&2
  echo "请先启动一次服务（会执行迁移并创建数据库），或显式传入路径。" >&2
  exit 1
fi

query() {
  sqlite3 -header -column "$DB" "$1"
}

echo "==================== 数据库：$DB ===================="
echo

echo "---- 数据表 ----"
sqlite3 "$DB" "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name;"
echo

echo "---- 用户、角色与口令存储方式 ----"
query "SELECT u.id, u.username, u.display_name, u.status,
              r.code AS role_code, r.name AS role_name,
              u.password_algo,
              substr(u.password_hash, 1, 32) || '...' AS password_hash_prefix,
              u.org_unit_id, u.group_id, u.last_login_at
       FROM users u
       JOIN roles r ON r.code = u.role_code
       ORDER BY u.id;"
echo

echo "---- 角色 ----"
query "SELECT code, name, description FROM roles ORDER BY code;"
echo

echo "---- 权限点 ----"
query "SELECT code, description FROM permissions ORDER BY code;"
echo

echo "---- 角色权限矩阵 ----"
query "SELECT r.code AS role, group_concat(rp.permission_code, ', ') AS permissions
       FROM roles r
       LEFT JOIN role_permissions rp ON rp.role_code = r.code
       GROUP BY r.code
       ORDER BY r.code;"
echo

echo "---- 报告字段定义（页面四段文本的来源）----"
query "SELECT id, field_key, label, is_required, max_length, sort_order, status
       FROM report_fields
       ORDER BY sort_order, id;"
echo

echo "---- 界面文案（ui_strings）----"
query "SELECT COUNT(*) AS total,
              SUM(CASE WHEN text_key LIKE 'error.%' THEN 1 ELSE 0 END) AS error_keys
       FROM ui_strings;"
echo

echo "---- 报告记录 ----"
query "SELECT r.id, u.username, r.report_date, r.fill_type, r.version,
              substr(r.content_sha256, 1, 12) || '...' AS sha256_prefix,
              r.submitted_at, r.group_id
       FROM reports r
       JOIN users u ON u.id = r.user_id
       ORDER BY r.report_date DESC, r.id DESC
       LIMIT 20;"
echo

echo "---- 报告版本历史 ----"
query "SELECT report_id, version, editor_id, created_at
       FROM report_revisions
       ORDER BY report_id, version;"
echo

echo "---- 审计日志（最近 10 条）----"
query "SELECT id, actor_id, action, target_type, target_id, ip, created_at
       FROM audit_logs
       ORDER BY id DESC
       LIMIT 10;"
echo

echo "---- group 层级预留检查 ----"
query "SELECT kind, COUNT(*) AS rows FROM org_units GROUP BY kind;"
echo "users.group_id 非空行数（v1 应为 0）："
sqlite3 "$DB" "SELECT COUNT(*) FROM users WHERE group_id IS NOT NULL;"
echo "reports.group_id 非空行数（v1 应为 0）："
sqlite3 "$DB" "SELECT COUNT(*) FROM reports WHERE group_id IS NOT NULL;"
echo
