import { api, ApiError } from "../api.js";
import { el, mount } from "../dom.js";
import { t, errorText } from "../strings.js";

/**
 * 登录视图：未登录时的唯一入口。
 * 所有可见文字来自 ui_strings，代码中不含任何中文文案。
 */
export function renderLogin(root, { onLoggedIn }) {
  const message = el("p", { class: "alert alert--error", hidden: true });

  const username = el("input", {
    class: "input",
    id: "login-username",
    name: "username",
    type: "text",
    autocomplete: "username",
    autocapitalize: "none",
    spellcheck: "false",
    required: true,
    placeholder: t("login.username.placeholder"),
  });

  const password = el("input", {
    class: "input",
    id: "login-password",
    name: "password",
    type: "password",
    autocomplete: "current-password",
    required: true,
    placeholder: t("login.password.placeholder"),
  });

  const submit = el("button", {
    class: "button button--primary button--block",
    type: "submit",
    text: t("login.submit"),
  });

  const form = el("form", { class: "card card--auth", novalidate: true }, [
    el("div", { class: "auth-brand" }, [
      el("p", { class: "brand__name", text: t("app.name") }),
      el("p", { class: "brand__tagline", text: t("app.tagline") }),
    ]),
    message,
    el("div", { class: "card__head" }, [
      el("h1", { class: "card__title", text: t("login.title") }),
      el("p", { class: "card__subtitle", text: t("login.subtitle") }),
    ]),
    el("div", { class: "field" }, [
      el("label", { class: "field__label", for: "login-username", text: t("login.username") }),
      username,
    ]),
    el("div", { class: "field" }, [
      el("label", { class: "field__label", for: "login-password", text: t("login.password") }),
      password,
    ]),
    submit,
  ]);

  let busy = false;

  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (busy) return;

    busy = true;
    message.hidden = true;
    submit.disabled = true;
    submit.textContent = t("login.submitting");

    try {
      const payload = await api.post("/api/v1/auth/login", {
        username: username.value.trim(),
        password: password.value,
      });
      onLoggedIn(payload.user);
      return;
    } catch (error) {
      if (error instanceof ApiError && error.code === "FIELD_REQUIRED") {
        (error.meta.field === "password" ? password : username).focus();
      }
      message.textContent = errorText(error);
      message.hidden = false;
    }

    busy = false;
    submit.disabled = false;
    submit.textContent = t("login.submit");
  });

  mount(root, el("div", { class: "app-shell" }, [form]));
  username.focus();
}
