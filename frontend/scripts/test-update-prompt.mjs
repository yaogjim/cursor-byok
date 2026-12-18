import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

function read(relativePath) {
  return readFileSync(new URL(`../src/${relativePath}`, import.meta.url), "utf8");
}

const app = read("App.vue");
const modal = read("components/ui/Modal.vue");
const appState = read("state/appState.js");

assert(
  app.includes(':markdown="updateViewState.promptMarkdown"'),
  "更新提示弹窗必须把 promptMarkdown 传给 Modal",
);
assert(app.includes(':content="updateViewState.promptContent"'), "更新提示弹窗保留 content 绑定");
assert(modal.includes('markdown: { type: Boolean, default: false }'), "Modal 提供 markdown 开关");
assert(modal.includes('import { renderMarkdown } from "@/utils/markdown"'), "Modal 使用统一 Markdown 渲染器");
assert(modal.includes('v-if="markdown"') && modal.includes('v-html="renderedMarkdown"'), "Modal 渲染 Markdown 分支");
assert(modal.includes("modal-markdown"), "Modal 提供 Markdown 排版样式钩子");
assert(
  /promptMarkdown:\s*computed\(\(\)\s*=>\s*\(\s*appState\.updatePromptKind === "available"\s*\|\|\s*appState\.updatePromptKind === "ready"\s*\)\)/.test(appState),
  "仅更新可用/已下载提示启用 Markdown 渲染",
);
assert(appState.includes("`版本：v${version}`") && appState.includes("notes || \"无更新说明\""), "更新提示保留版本与说明内容");

console.log("update prompt markdown wiring tests passed");