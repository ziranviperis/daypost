#!/usr/bin/env bash
#
# 打印数据库关键内容，用于人工核对（v2 schema）：
#   - 用户、角色、权限、组织与组
#   - 报告字段定义
#   - 报告记录、版本历史、附件、审计日志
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

echo "---- 用户 ----"
query "SELECT id, username, display_name, status, org_unit_id, must_change_password, created_at
       FROM users
       ORDER BY id;"
echo

echo "---- 用户角色（group_id 为空表示全局角色）----"
query "SELECT ur.user_id, u.username, ur.role_code, ur.group_id
       FROM user_roles ur
       JOIN users u ON u.id = ur.user_id
       ORDER BY ur.user_id, ur.id;"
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

echo "---- 组织与组 ----"
query "SELECT id, parent_id, kind, name, status, sort_order
       FROM org_units
       ORDER BY id;"
echo

echo "---- 报告字段定义 ----"
query "SELECT id, field_key, label, kind, is_required, max_length, sort_order, status
       FROM report_fields
       ORDER BY sort_order, id;"
echo

echo "---- 报告记录（最近 20 条）----"
query "SELECT r.id, u.username, r.report_date, r.fill_type, r.version, r.source,
              substr(r.content_sha256, 1, 12) || '...' AS sha256_prefix, r.submitted_at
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

echo "---- 附件（最近 20 条）----"
query "SELECT id, user_id, report_id, filename, mime, size, created_at
       FROM attachments
       ORDER BY id DESC
       LIMIT 20;"
echo

echo "---- 审计日志（最近 10 条）----"
query "SELECT id, actor_id, action, target_type, target_id, ip, created_at
       FROM audit_logs
       ORDER BY id DESC
       LIMIT 10;"
echo
