import "../../../src/theme-boot";
import { applyLegacyVideoRedirect } from "../features/home/homeRedirect";

if (document.documentElement.hasAttribute("data-legacy-video-redirect")) {
  applyLegacyVideoRedirect(window.location);
}
