import { createSSRApp } from "vue";
import { renderToString } from "vue/server-renderer";
import HomePage from "./pages/HomePage.vue";
import LoginPage from "./pages/LoginPage.vue";
import ShareLoginPage from "./pages/ShareLoginPage.vue";

const pages = {
  home: HomePage,
  login: LoginPage,
  "share-login": ShareLoginPage,
};

export async function renderPublicPages() {
  return Promise.all(Object.entries(pages).map(async ([name, component]) => ({
    name,
    html: await renderToString(createSSRApp(component)),
  })));
}
