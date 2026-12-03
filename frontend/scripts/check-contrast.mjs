import { readFileSync } from "node:fs";

const css = readFileSync(new URL("../src/style/global.css", import.meta.url), "utf8");
const source = css.replace(/\/\*[\s\S]*?\*\//g, "");

// ── 解析：按源码顺序收集所有主题/配色块中的自定义属性 ──
const blocks = [...source.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(([, selectorText, body]) => {
  const tokens = Object.fromEntries(
    [...body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]),
  );
  return {
    selectors: selectorText.split(",").map((s) => s.trim().replace(/\s+/g, "")),
    tokens,
  };
});

function selectorApplies(selector, combo) {
  if (!selector) return false;
  if (selector.includes('[data-theme="dark"]') && combo.theme !== "dark") return false;
  if (selector.includes('[data-theme="light"]') && combo.theme !== "light") return false;
  const palette = selector.match(/\[data-palette="([^"]+)"\]/);
  if (palette && palette[1] !== combo.palette) return false;
  const rest = selector
    .replace(/:root/g, "")
    .replace(/\[data-theme="[^"]+"\]/g, "")
    .replace(/\[data-palette="[^"]+"\]/g, "");
  return rest === "";
}

function tokensFor(combo) {
  const merged = {};
  for (const block of blocks) {
    if (block.selectors.some((selector) => selectorApplies(selector, combo))) {
      Object.assign(merged, block.tokens);
    }
  }
  return merged;
}

function resolve(tokens, name, seen = new Set()) {
  if (seen.has(name)) return undefined;
  seen.add(name);
  const raw = tokens[name];
  if (raw == null) return undefined;
  const match = raw.match(/^var\(\s*(--[\w-]+)\s*(?:,\s*([\s\S]+))?\)$/);
  if (!match) return raw;
  const value = resolve(tokens, match[1], seen);
  return value !== undefined ? value : match[2]?.trim();
}

function luminance(hex) {
  if (!/^#[\da-f]{6}$/i.test(hex || "")) throw new Error(`缺失或不支持的颜色：${hex}`);
  const rgb = hex
    .slice(1)
    .match(/../g)
    .map((v) => parseInt(v, 16) / 255)
    .map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return rgb[0] * 0.2126 + rgb[1] * 0.7152 + rgb[2] * 0.0722;
}

const REQUIRED_TOKENS = [
  "--paper",
  "--paper-raised",
  "--ink",
  "--ink-2",
  "--ink-3",
  "--line",
  "--line-soft",
  "--accent",
  "--accent-soft",
  "--warn",
  "--err",
  "--err-text",
  "--err-soft",
  "--idle",
  "--knob",
  "--surface-2",
  "--track",
  "--btn-line-hover",
  "--primary-hover",
  "--danger-line",
  "--warn-soft",
  "--c-prompt",
  "--c-output",
  "--c-cache-w",
  "--c-cache-r",
  "--c-rate",
];

const COMPAT_TOKENS = [
  "--color-app-bg",
  "--color-surface",
  "--color-surface-muted",
  "--color-surface-hover",
  "--color-border",
  "--color-border-strong",
  "--color-text",
  "--color-text-secondary",
  "--color-text-muted",
  "--color-text-faint",
  "--color-primary",
  "--color-primary-hover",
  "--color-primary-strong",
  "--color-primary-strong-hover",
  "--color-on-primary",
  "--color-accent-soft",
  "--color-success-bg",
  "--color-success-border",
  "--color-success-text",
  "--color-warning-bg",
  "--color-warning-border",
  "--color-warning-text",
  "--color-info-bg",
  "--color-info-border",
  "--color-info-text",
  "--color-error-bg",
  "--color-error-border",
  "--color-error-text",
  "--color-chart-success",
  "--color-chart-track",
  "--color-solid-error",
  "--color-solid-info",
  "--color-solid-loading",
  "--color-card-foot",
];

const COMBOS = ["xuanshi", "nuanbai", "lengbai", "zhongxing"].flatMap((palette) =>
  ["light", "dark"].map((theme) => ({ theme, palette, name: `${theme}/${palette}` })),
);

let failures = 0;

function check(combo, foregroundName, backgroundName, colors) {
  const foreground = resolve(colors, `--color-${foregroundName}`);
  const background = resolve(colors, `--color-${backgroundName}`);
  if (!foreground || !background) {
    console.log(`FAIL ${combo.name} ${foregroundName} / ${backgroundName}: 缺失 token`);
    failures++;
    return;
  }
  const values = [luminance(foreground), luminance(background)].sort((a, b) => b - a);
  const ratio = (values[0] + 0.05) / (values[1] + 0.05);
  const pass = ratio >= 4.5;
  console.log(
    `${pass ? "PASS" : "FAIL"} ${combo.name} ${foregroundName} / ${backgroundName}: ${ratio.toFixed(3)}:1 (${foreground} / ${background})`,
  );
  if (!pass) failures++;
}

for (const combo of COMBOS) {
  const colors = tokensFor(combo);

  const missing = [];
  for (const token of [...REQUIRED_TOKENS, ...COMPAT_TOKENS]) {
    if (resolve(colors, token) == null) missing.push(token);
  }
  if (missing.length) {
    console.log(`FAIL ${combo.name} 缺失令牌：${missing.join(", ")}`);
    failures += missing.length;
    continue;
  }

  for (const foreground of ["text", "text-secondary", "text-muted", "text-faint"]) {
    for (const background of ["app-bg", "surface", "surface-muted", "card-foot"]) {
      check(combo, foreground, background, colors);
    }
  }
  for (const background of ["primary-strong", "primary-strong-hover"]) {
    check(combo, "on-primary", background, colors);
  }
  for (const background of ["app-bg", "surface", "accent-soft"]) {
    check(combo, "primary", background, colors);
  }
  for (const background of ["app-bg", "surface", "warning-bg"]) {
    check(combo, "warning-text", background, colors);
  }
  for (const background of ["app-bg", "surface", "error-bg"]) {
    check(combo, "error-text", background, colors);
  }
}

console.log(`对比度检查：${failures === 0 ? "PASS" : `FAIL (${failures})`}`);
process.exitCode = failures ? 1 : 0;
