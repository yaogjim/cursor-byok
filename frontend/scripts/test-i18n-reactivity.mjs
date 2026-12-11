import assert from "node:assert/strict";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import { effect, stop } from "vue";

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const WAILS_STUB_ID = "\0wails-runtime-stub";

function wailsRuntimeStub() {
  return {
    name: "test-wails-runtime-stub",
    enforce: "pre",
    resolveId(id) {
      return id === "@wailsio/runtime" ? WAILS_STUB_ID : null;
    },
    load(id) {
      return id === WAILS_STUB_ID ? "export const Events = { Emit() {} };" : null;
    },
  };
}

const server = await createServer({
  configFile: false,
  root: frontendRoot,
  resolve: {
    alias: {
      "@": path.join(frontendRoot, "src"),
    },
  },
  plugins: [wailsRuntimeStub()],
  ssr: { noExternal: ["@wailsio/runtime"] },
  optimizeDeps: { noDiscovery: true },
  server: { middlewareMode: true },
  appType: "custom",
});

try {
  const { localized, localizedTemplate, setLocale } = await server.ssrLoadModule(
    "/src/i18n/runtime.js",
  );

  setLocale("zh-CN");
  const message = localized("f7ff85f50dd126b0", "切换后立即生效，无需重启");
  assert.equal(String(message), "切换后立即生效，无需重启", "zh-CN source message expected");
  setLocale("en-US");
  assert.equal(
    String(message),
    "Takes effect immediately after switching; no restart required",
    "localized text must resolve the active locale",
  );

  setLocale("zh-CN");
  let localizedRuns = 0;
  const stopLocalized = effect(() => {
    localizedRuns += 1;
    localized("f7ff85f50dd126b0", "切换后立即生效，无需重启");
  });
  setLocale("ja-JP");
  stop(stopLocalized);
  assert.ok(
    localizedRuns >= 2,
    "localized() must track the active locale so attribute/prop bindings re-render on switch",
  );

  setLocale("zh-CN");
  const zhValue = localized("f7ff85f50dd126b0", "切换后立即生效，无需重启");
  setLocale("ru-RU");
  const ruValue = localized("f7ff85f50dd126b0", "切换后立即生效，无需重启");
  assert.notEqual(
    zhValue,
    ruValue,
    "localized() must return a locale-specific value so Vue patches changed attributes",
  );

  setLocale("zh-CN");
  let templateRuns = 0;
  const stopTemplate = effect(() => {
    templateRuns += 1;
    localizedTemplate("test-template-id", "共 {0} 项", [2]);
  });
  setLocale("en-US");
  stop(stopTemplate);
  assert.ok(
    templateRuns >= 2,
    "localizedTemplate() must track the active locale so templated bindings re-render on switch",
  );

  console.log("i18n reactivity tests passed");
} finally {
  await server.close();
}
