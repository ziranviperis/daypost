-- Daypost 初始数据
--
-- 本文件是「文案与配置的唯一来源」：角色名、字段标签、界面文字全部在此落库。
-- 修改界面文字只需 UPDATE ui_strings，修改字段标签只需 UPDATE report_fields，
-- 不需要重新编译、也不需要改动任何 Go 代码或前端代码。

-- ---------------------------------------------------------------------------
-- 角色
-- ---------------------------------------------------------------------------
INSERT INTO roles (code, name, description) VALUES
    ('admin',  '系统管理员', '拥有全部权限，可管理成员、模板与文案'),
    ('leader', '组长',       '在成员权限基础上可查看本组数据（group 层级 v2 启用）'),
    ('member', '成员',       '提交与查看本人的报告');

-- ---------------------------------------------------------------------------
-- 权限点与角色映射
-- ---------------------------------------------------------------------------
INSERT INTO permissions (code, description) VALUES
    ('report.submit',        '提交当日报告'),
    ('report.submit.backfill', '在补交窗口内补交往期报告'),
    ('report.view.self',     '查看本人报告'),
    ('report.view.group',    '查看本组报告（v2 启用）'),
    ('admin.users',          '管理成员'),
    ('admin.meta',           '管理字段定义与界面文案'),
    ('audit.view',           '查看审计日志');

INSERT INTO role_permissions (role_code, permission_code) VALUES
    ('member', 'report.submit'),
    ('member', 'report.submit.backfill'),
    ('member', 'report.view.self'),
    ('leader', 'report.submit'),
    ('leader', 'report.submit.backfill'),
    ('leader', 'report.view.self'),
    ('leader', 'report.view.group'),
    ('admin',  'report.submit'),
    ('admin',  'report.submit.backfill'),
    ('admin',  'report.view.self'),
    ('admin',  'report.view.group'),
    ('admin',  'admin.users'),
    ('admin',  'admin.meta'),
    ('admin',  'audit.view');

-- ---------------------------------------------------------------------------
-- 组织根节点
-- v1 只写入一条 kind='org' 的根记录；kind='group' 已存在于表约束中但没有任何数据，
-- 对应 users.group_id / reports.group_id 两个预留列（恒为 NULL）。
-- ---------------------------------------------------------------------------
INSERT INTO org_units (id, parent_id, kind, name, sort_order, status, created_at) VALUES
    (1, NULL, 'org', '默认组织', 0, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));

-- ---------------------------------------------------------------------------
-- 报告字段定义（首页四段文本及其输入框）
-- 顺序即页面渲染顺序；is_required / max_length 均可直接改库生效。
-- ---------------------------------------------------------------------------
INSERT INTO report_fields
    (field_key, label, placeholder, is_required, max_length, sort_order, status, created_at, updated_at) VALUES
    ('training_plan',    '我今天的训练计划', '例如：上肢推日，卧推 4×8 @ 70kg，辅助引体 3×10', 1, 4000, 10, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('training_content', '我今天的训练内容', '记录实际完成的动作、组次、重量或配速',                 1, 4000, 20, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('training_issue',   '我今天的训练问题', '记录疼痛、疲劳、动作变形或计划外的调整',               1, 4000, 30, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('training_summary', '我今天的训练总结', '今天的收获、需要改进的地方以及下一步安排',             1, 4000, 40, 'active', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));

-- ---------------------------------------------------------------------------
-- 界面文案
-- 支持 {placeholder} 占位符，由前端 strings.t(key, vars) 填充。
-- ---------------------------------------------------------------------------
INSERT INTO ui_strings (text_key, text_value, updated_at) VALUES
    ('app.name',                  'Daypost',                                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('app.tagline',               '内网训练日报提交系统',                        strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),

    ('login.title',               '登录',                                       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('login.subtitle',            '请使用分配给你的账号登录后填写今日报告',        strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('login.username',            '账号',                                       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('login.username.placeholder','请输入账号',                                  strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('login.password',            '密码',                                       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('login.password.placeholder','请输入密码',                                  strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('login.submit',              '登录',                                       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('login.submitting',          '正在登录…',                                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),

    ('nav.logout',                '退出登录',                                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('nav.role',                  '身份',                                       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),

    ('report.title',              '我今天的训练报告',                            strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.subtitle',           '请如实填写今天的训练情况，提交后可再次提交以更新内容', strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.date',               '报告日期',                                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.submit',             '提交',                                       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.submitting',         '正在提交…',                                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.success',            '提交成功',                                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.status.submitted',   '已提交',                                     strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.version',            '第 {version} 版',                             strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.fill.on_time',       '按时提交',                                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.fill.same_day_late', '当日迟交',                                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.fill.backfill',      '补交',                                       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.required.mark',      '*',                                          strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('report.required.hint',      '带 * 的项目为必填',                           strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),

    ('error.INVALID_CREDENTIALS', '账号或密码不正确',                             strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.ACCOUNT_DISABLED',    '该账号已被禁用，请联系管理员',                 strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.NETWORK',             '网络异常，请检查与服务器的连接后重试',          strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.INTERNAL',            '服务器内部错误，请稍后重试',                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.UNAUTHORIZED',        '登录状态已失效，请重新登录',                   strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.FORBIDDEN',           '没有权限执行该操作',                           strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.PAYLOAD_INVALID',     '请求内容格式不正确',                           strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.CSRF_FAILED',         '请求校验失败，请刷新页面后重试',               strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.FIELD_REQUIRED',      '{field} 不能为空',                            strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.FIELD_TOO_LONG',      '{field} 超出 {max} 字的上限',                  strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.REPORT_DATE_INVALID', '报告日期格式不正确',                           strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.REPORT_DATE_FUTURE',  '不能提交未来日期的报告',                       strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.REPORT_OUT_OF_WINDOW','已超出可补交的期限',                           strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    ('error.NOT_FOUND',           '未找到对应的资源',                             strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
