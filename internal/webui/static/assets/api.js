/**
 * 接口调用封装。
 *
 * 约定：
 *  - 只传同源 Cookie，不读取 localStorage；
 *  - 所有非 GET 请求带 X-Requested-With 头，服务端据此拒绝跨站提交；
 *  - 失败统一抛出 ApiError，携带机器可读的错误码，由界面层查 ui_strings 翻译。
 */

const REQUESTED_WITH = "daypost";

export class ApiError extends Error {
  constructor(code, meta = {}, status = 0) {
    super(code);
    this.name = "ApiError";
    this.code = code;
    this.meta = meta;
    this.status = status;
  }
}

async function request(method, path, body) {
  let response;
  try {
    response = await fetch(path, {
      method,
      credentials: "same-origin",
      headers: {
        Accept: "application/json",
        "X-Requested-With": REQUESTED_WITH,
        ...(body === undefined ? {} : { "Content-Type": "application/json" }),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError("NETWORK");
  }

  let payload = null;
  try {
    payload = await response.json();
  } catch {
    payload = null;
  }

  if (!response.ok) {
    const error = (payload && payload.error) || {};
    const code = error.code || (response.status === 401 ? "UNAUTHORIZED" : "INTERNAL");
    throw new ApiError(code, error.meta || {}, response.status);
  }

  return payload;
}

export const api = {
  get: (path) => request("GET", path),
  post: (path, body) => request("POST", path, body),
};
