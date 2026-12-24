// Disable the default WebView browser context menu (Back/Refresh/Print/Save as),
// while still allowing native right-click copy/paste inside text inputs or selected text.
window.addEventListener("contextmenu", (e) => {
  const target = e.target as HTMLElement | null;
  const isEditable =
    target instanceof HTMLInputElement ||
    target instanceof HTMLTextAreaElement ||
    Boolean(target?.isContentEditable);
  const hasSelection = Boolean(window.getSelection()?.toString().trim());
  if (!isEditable && !hasSelection) {
    e.preventDefault();
  }
});

import { createApp } from "vue";
import App from "./App.vue";
import "./style.css";
import { installGlobalRipple } from "./utils/ripple";

installGlobalRipple();
createApp(App).mount("#app");
