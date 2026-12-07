import { api, ApiError } from "../api.js";
import { el, mount } from "../dom.js";
import { t, errorText } from "../strings.js";

/**
 * 今日报告视图。
 *
 * 「四段文本 + 四个输入框」全部由 /api/v1/reports/today 返回的 fields 动态渲染，
 * 字段数量、顺序、标签、占位提示、是否必填都来自数据库，前端不写死任何一段文字。
 */
export async function renderReport(root, { me, onLoggedOut, onUnauthorized }) {
  const view = await api.get("/api/v1/reports/today");

  const message = el("p", { class: "alert", hidden: true });
  const fieldErrors = new Map();
  const inputs = [];

  const fieldNodes = view.fields.map((field) => {
    const textarea = el("textarea", {
      class: "input input--area",
      id: `field-${field.key}`,
      name: field.key,
      rows: 5,
      maxlength: field.max_length > 0 ? String(field.max_length) : null,
      placeholder: field.placeholder,
    });
    textarea.value = (view.blocks && view.blocks[field.key]) || "";
    inputs.push({ key: field.key, node: textarea });

    const error = el("p", { class: "field__error", hidden: true });
    fieldErrors.set(field.key, error);

    const labelChildren = [el("span", { text: field.label })];
    if (field.required) {
      labelChildren.push(el("span", { class: "field__required", text: t("report.required.mark") }));
    }

    return el("div", { class: "field" }, [
      el("label", { class: "field__label", for: `field-${field.key}` }, labelChildren),
      textarea,
      error,
    ]);
  });

  const badge = el("span", { class: "badge", hidden: true });

  function updateBadge(report) {
    if (!report) {
      badge.hidden = true;
      return;
    }
    badge.textContent = [
      t("report.status.submitted"),
      t("report.version", { version: report.version }),
      t(`report.fill.${report.fill_type}`),
    ].join(" · ");
    badge.hidden = false;
  }

  function clearFieldErrors() {
    for (const [key, node] of fieldErrors) {
      node.hidden = true;
      node.textContent = "";
      const input = inputs.find((item) => item.key === key);
      if (input) input.node.removeAttribute("aria-invalid");
    }
  }

  const submit = el("button", {
    class: "button button--primary",
    type: "submit",
    text: t("report.submit"),
  });

  const form = el("form", { class: "form", novalidate: true }, [
    ...fieldNodes,
    el("p", { class: "field__hint", text: t("report.required.hint") }),
    el("div", { class: "form__actions" }, [message, submit]),
  ]);

  let busy = false;

  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (busy) return;

    busy = true;
    message.hidden = true;
    clearFieldErrors();
    submit.disabled = true;
    submit.textContent = t("report.submitting");

    const blocks = Object.fromEntries(inputs.map(({ key, node }) => [key, node.value]));

    try {
      const result = await api.post(`/api/v1/reports/${encodeURIComponent(view.date)}/submit`, { blocks });
      updateBadge(result.report);
      for (const { key, node } of inputs) {
        node.value = (result.blocks && result.blocks[key]) || "";
      }
      message.textContent = t("report.success");
      message.className = "alert alert--success";
      message.hidden = false;
    } catch (error) {
      if (error instanceof ApiError && error.code === "UNAUTHORIZED") {
        onUnauthorized();
        return;
      }
      if (error instanceof ApiError && error.meta && error.meta.field) {
        const input = inputs.find((item) => item.key === error.meta.field);
        const slot = fieldErrors.get(error.meta.field);
        if (input) {
          input.node.setAttribute("aria-invalid", "true");
          input.node.focus();
        }
        if (slot) {
          slot.textContent = errorText(error);
          slot.hidden = false;
        }
      }
      message.textContent = errorText(error);
      message.className = "alert alert--error";
      message.hidden = false;
    } finally {
      busy = false;
      submit.disabled = false;
      submit.textContent = t("report.submit");
    }
  });

  const logout = el("button", {
    class: "button button--ghost",
    type: "button",
    text: t("nav.logout"),
    onClick: async () => {
      logout.disabled = true;
      try {
        await api.post("/api/v1/auth/logout");
      } catch {
        // 服务端会话已失效时同样视为退出成功
      }
      onLoggedOut();
    },
  });

  const roleName = me && me.role && me.role.name ? me.role.name : "";

  const page = el("div", { class: "page" }, [
    el("header", { class: "topbar" }, [
      el("div", { class: "brand" }, [
        el("p", { class: "brand__name", text: t("app.name") }),
        el("p", { class: "brand__tagline", text: t("app.tagline") }),
      ]),
      el("div", { class: "account" }, [
        el("div", { class: "account__meta" }, [
          el("span", { class: "account__name", text: me ? me.display_name : "" }),
          el("span", { class: "account__role", text: roleName }),
        ]),
        logout,
      ]),
    ]),
    el("section", { class: "card" }, [
      el("div", { class: "card__head" }, [
        el("h1", { class: "card__title", text: t("report.title") }),
        el("p", { class: "card__subtitle", text: t("report.subtitle") }),
      ]),
      el("div", { class: "meta" }, [
        el("span", { class: "meta__item" }, [
          el("span", { class: "meta__label", text: t("report.date") }),
          el("span", { class: "meta__value", text: view.date }),
        ]),
        badge,
      ]),
      form,
    ]),
  ]);

  updateBadge(view.report);
  mount(root, el("div", { class: "app-shell" }, [page]));
}
