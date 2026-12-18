import assert from "node:assert/strict";
import test from "node:test";

import { renderMarkdown } from "./markdown.js";

test("renderMarkdown renders headings, emphasis and paragraphs", () => {
  const html = renderMarkdown([
    "# cursor-byok v2.5.0",
    "",
    "**长会话更稳**：切换轮次、取消、子任务和后台命令不再串线。",
    "",
    "## 回复与工具回执严格归属当前轮次",
    "",
    "第一行",
    "第二行",
  ].join("\n"));

  assert.match(html, /<h1>cursor-byok v2\.5\.0<\/h1>/);
  assert.match(html, /<strong>长会话更稳<\/strong>/);
  assert.match(html, /<h2>回复与工具回执严格归属当前轮次<\/h2>/);
  assert.match(html, /<p>第一行<br>第二行<\/p>/);
});

test("renderMarkdown renders the update prompt layout with metadata and notes", () => {
  const html = renderMarkdown([
    "版本：v2.5.0",
    "",
    "发布时间：2026-12-17",
    "",
    "确认后才会开始下载；安装仍需再次确认。",
    "",
    "---",
    "",
    "## 设置保存与日志查询修复",
    "",
    "- 列表项一",
    "- 列表项二",
  ].join("\n"));

  assert.match(html, /<p>版本：v2\.5\.0<\/p>/);
  assert.match(html, /<p>发布时间：2026-12-17<\/p>/);
  assert.match(html, /<hr>/);
  assert.match(html, /<h2>设置保存与日志查询修复<\/h2>/);
  assert.match(html, /<ul><li>列表项一<\/li><li>列表项二<\/li><\/ul>/);
});

test("renderMarkdown escapes raw html and unsafe links", () => {
  const html = renderMarkdown([
    "<script>alert(1)</script>",
    "",
    "[危险链接](javascript:alert(1))",
    "",
    "[安全链接](https://example.com/releases?a=1&b=2)",
    "",
    "![图片](https://example.com/a.png)",
  ].join("\n"));

  assert.equal(html.includes("<script>"), false);
  assert.match(html, /&lt;script&gt;alert\(1\)&lt;\/script&gt;/);
  assert.equal(html.includes("javascript:"), false);
  assert.match(html, /<a href="https:\/\/example\.com\/releases\?a=1&amp;b=2" target="_blank" rel="noopener noreferrer">安全链接<\/a>/);
  assert.match(html, /<p>图片<\/p>/);
});

test("renderMarkdown renders code blocks, inline code, quotes and ordered lists", () => {
  const html = renderMarkdown([
    "`inline <tag>`",
    "",
    "```json",
    '{"key": "<value>"}',
    "```",
    "",
    "> 引用 **重点**",
    "",
    "3. 第三项",
    "4. 第四项",
  ].join("\n"));

  assert.match(html, /<code>inline &lt;tag&gt;<\/code>/);
  assert.match(html, /<pre><code class="language-json">\{&quot;key&quot;: &quot;&lt;value&gt;&quot;\}<\/code><\/pre>/);
  assert.match(html, /<blockquote><p>引用 <strong>重点<\/strong><\/p><\/blockquote>/);
  assert.match(html, /<ol start="3"><li>第三项<\/li><li>第四项<\/li><\/ol>/);
});

test("renderMarkdown renders tables with alignment", () => {
  const html = renderMarkdown([
    "| 名称 | 状态 | 数量 |",
    "| :--- | :---: | ---: |",
    "| **Alpha** | 正常 | 12 |",
    "| Beta | `异常` | 3 |",
  ].join("\n"));

  assert.match(html, /<table><thead><tr>/);
  assert.match(html, /<th align="left">名称<\/th><th align="center">状态<\/th><th align="right">数量<\/th>/);
  assert.match(html, /<td align="left"><strong>Alpha<\/strong><\/td><td align="center">正常<\/td><td align="right">12<\/td>/);
  assert.match(html, /<td align="center"><code>异常<\/code><\/td>/);
});

test("renderMarkdown supports nested lists", () => {
  const html = renderMarkdown([
    "- 外层一",
    "  - 内层 A",
    "  - 内层 B",
    "- 外层二",
    "",
    "  继续说明",
  ].join("\n"));

  assert.match(html, /<ul><li>外层一<ul><li>内层 A<\/li><li>内层 B<\/li><\/ul><\/li><li>外层二<br>继续说明<\/li><\/ul>/);
});

test("renderMarkdown supports underscore emphasis and bare autolinks without touching snake_case", () => {
  const html = renderMarkdown([
    "这是 __重要__ 与 _斜体_，以及 snake_case_name。",
    "",
    "访问 https://example.com/releases?v=1。",
    "",
    "[https://inside.example](https://outside.example)",
  ].join("\n"));

  assert.match(html, /<strong>重要<\/strong>/);
  assert.match(html, /<em>斜体<\/em>/);
  assert.match(html, /snake_case_name/);
  assert.match(html, /<a href="https:\/\/example\.com\/releases\?v=1" target="_blank" rel="noopener noreferrer">https:\/\/example\.com\/releases\?v=1<\/a>。/);
  assert.match(html, /<a href="https:\/\/outside\.example"[^>]*>https:\/\/inside\.example<\/a>/);
  assert.equal((html.match(/<a /g) || []).length, 2);
});