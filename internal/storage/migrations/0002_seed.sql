-- Daypost 初始数据（v2）
--
-- 角色：学生 / 教师 / 管理员；
-- 权限点仍落库，接口按权限码判定；界面文字不在这里。

INSERT INTO roles (code, name, description) VALUES
    ('student', '学生',   '提交并查看本人报告'),
    ('teacher', '教师',   '查看本组报告'),
    ('admin',   '管理员', '管理系统与全部数据');

INSERT INTO permissions (code, description) VALUES
    ('report.submit',          '提交当日报告'),
    ('report.submit.backfill', '在补交窗口内补交往期报告'),
    ('report.view.self',       '查看本人报告'),
    ('report.view.group',      '查看本组报告'),
    ('admin.users',            '管理成员'),
    ('admin.meta',             '管理字段定义'),
    ('audit.view',             '查看审计日志');

INSERT INTO role_permissions (role_code, permission_code) VALUES
    ('student', 'report.submit'),
    ('student', 'report.submit.backfill'),
    ('student', 'report.view.self'),
    ('teacher', 'report.submit'),
    ('teacher', 'report.submit.backfill'),
    ('teacher', 'report.view.self'),
    ('teacher', 'report.view.group'),
    ('admin',   'report.submit'),
    ('admin',   'report.submit.backfill'),
    ('admin',   'report.view.self'),
    ('admin',   'report.view.group'),
    ('admin',   'admin.users'),
    ('admin',   'admin.meta'),
    ('admin',   'audit.view');

-- 默认组织根节点；组（kind = 'group'）在后台创建
INSERT INTO org_units (id, parent_id, kind, name, sort_order, status, created_at) VALUES
    (1, NULL, 'org', '默认组织', 0, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));

-- 报告字段定义（学习报告四段）
INSERT INTO report_fields
    (field_key, label, placeholder, hint, kind, is_required, max_length, sort_order, status, created_at, updated_at) VALUES
    ('plan',    '学习计划', '请输入你的学习计划',                         '', 'markdown', 1,  500, 10, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('content', '学习内容', '请输入学习内容，可以直接粘贴截图',           '支持粘贴图片', 'markdown', 1, 20000, 20, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('issue',   '学习问题', '请输入你在学习中遇到的问题',                 '', 'markdown', 0, 2000,  30, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('reflect', '总结反思', '请输入你的总结与反思...',                    '', 'markdown', 1, 4000,  40, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
