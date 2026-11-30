import HomePage from "../pages/HomePage.vue";
import { mountPublicPage } from "./mountPublicPage";

if (import.meta.env.DEV) void import("./publicBoot");
mountPublicPage(HomePage);
