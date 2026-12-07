/**
 * 界面文案解析。
 *
 * 文案全部来自服务端（ui_strings 表），经首页注入的启动数据送达前端。
 * 这里刻意不提供任何内置兜底文案：缺失时直接显示键名，
 * 让「漏配文案」在界面上立刻可见，而不是被硬编码的默认值掩盖。
 */

const bootNode = document.getElementById("daypost-boot");

let boot = {};
if (bootNode && bootNode.textContent) {
  try {
    boot = JSON.parse(bootNode.textContent);
  } catch {
    boot = {};
  }
}

let strings = { ...(boot.strings || {}) };

/** 首页注入的启动数据（版本号等）。 */
export const bootData = boot;

/** 合并一批新文案，主要用于接口刷新。 */
export function applyStrings(next) {
  if (next && typeof next === "object") {
    strings = { ...strings, ...next };
  }
}

/** 是否已定义某个文案键。 */
export function hasString(key) {
  return typeof strings[key] === "string";
}

/**
 * 取文案，支持 {name} 形式的占位符。
 * @param {string} key
 * @param {Record<string, unknown>} [vars]
 */
export function t(key, vars) {
  const raw = strings[key];
  if (typeof raw !== "string") {
    return key;
  }
  if (!vars) {
    return raw;
  }
  return raw.replace(/\{(\w+)\}/g, (match, name) =>
    Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : match,
  );
}

/** 把接口错误翻译成界面文案。 */
export function errorText(error) {
  const code = error && typeof error.code === "string" && error.code ? error.code : "INTERNAL";
  const meta = (error && error.meta) || {};
  return t(`error.${code}`, meta);
}
