import { api, ApiError } from "./api.js";
import { el, mount } from "./dom.js";
import { t, errorText } from "./strings.js";
import { renderLogin } from "./views/login.js";
import { renderReport } from "./views/report.js";

const root = document.getElementById("app");

function showLoading() {
  mount(root, el("div", { class: "app-shell" }, [el("div", { class: "boot" }, [el("div", { class: "spinner" })])]));
}

function showFatal(error) {
  mount(
    root,
    el("div", { class: "app-shell" }, [
      el("div", { class: "card" }, [el("p", { class: "alert alert--error", text: errorText(error) })]),
    ]),
  );
}

async function showReport(user) {
  showLoading();
  try {
    await renderReport(root, {
      me: user,
      onLoggedOut: () => showLogin(),
      onUnauthorized: () => showLogin(),
    });
  } catch (error) {
    if (error instanceof ApiError && error.code === "UNAUTHORIZED") {
      showLogin();
      return;
    }
    showFatal(error);
  }
}

function showLogin() {
  renderLogin(root, {
    onLoggedIn: (user) => {
      showReport(user);
    },
  });
}

async function start() {
  document.title = t("app.name");
  showLoading();

  try {
    const payload = await api.get("/api/v1/auth/me");
    await showReport(payload.user);
  } catch (error) {
    if (error instanceof ApiError && error.code === "UNAUTHORIZED") {
      showLogin();
      return;
    }
    showFatal(error);
  }
}

start();
