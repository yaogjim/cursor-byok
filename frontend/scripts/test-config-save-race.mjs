import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

// ── R05：共享 appState 的配置保存竞态 ──
// 通过真实导出入口（persistScopedUserConfig / saveIncludeCacheWriteInHitRate）加载
// appState.js，并用 Vite 虚拟模块替换 clientApi 与 Wails 运行时，不触碰真实账号或后端。

const root = fileURLToPath(new URL("..", import.meta.url));
const CLIENT_API_STUB = "\0config-save-race/clientApi";
const WAILS_STUB = "\0config-save-race/wails";

const CLIENT_API_EXPORTS = [
  "checkForUpdates",
  "downloadAvailableUpdate",
  "exportUserConfig",
  "getAppVersion",
  "getPlatform",
  "getLoginItemStatus",
  "setLoginItemEnabled",
  "getHomeMetricsSummary",
  "getHomeMetricsReport",
  "listRequests",
  "listRequestFilterOptions",
  "resetHomeMetricsSummary",
  "getLogCaptureStatus",
  "getModelAdapterTestResults",
  "cleanupClosedLogSessions",
  "clearAllLogs",
  "installReadyUpdate",
  "getProxyState",
  "importUserConfig",
  "readModelAdaptersForImport",
  "openConfigWindow",
  "loadUserConfig",
  "openLogsDirectory",
  "openModelConfig",
  "saveUserConfig",
  "saveGatewayConfig",
  "saveModelAdapters",
  "saveCursorConfig",
  "saveSystemSettings",
  "saveHomeMetrics",
  "setAppearanceTheme",
  "startProxyService",
  "stopProxyService",
  "startGatewayService",
  "stopGatewayService",
  "inspectCursorProxyStart",
  "startProxyAfterRestartConfirm",
  "testGatewayService",
  "testModelAdapter",
  "fetchModelAdapterModels",
  "copyGatewayToken",
  "rotateGatewayToken",
];

const clientApiStubSource = [
  "function invokeStub(name, args) {",
  "  const ctrl = globalThis.__configSaveRace;",
  "  const fn = ctrl && ctrl.api ? ctrl.api[name] : null;",
  "  if (typeof fn === \"function\") {",
  "    return fn(...args);",
  "  }",
  "  return Promise.resolve(undefined);",
  "}",
  ...CLIENT_API_EXPORTS.map((name) => (
    `export const ${name} = (...args) => invokeStub("${name}", args);`
  )),
].join("\n");

const wailsStubSource = [
  "export const Events = { On: () => () => {} };",
  "export const Window = { Name: async () => \"\" };",
].join("\n");

function resolveAtImport(source) {
  const base = path.join(root, "src", source.slice(2));
  if (existsSync(base)) {
    return base;
  }
  if (existsSync(`${base}.js`)) {
    return `${base}.js`;
  }
  if (existsSync(path.join(base, "index.js"))) {
    return path.join(base, "index.js");
  }
  return base;
}

const stubPlugin = {
  name: "config-save-race-stub",
  enforce: "pre",
  resolveId(source) {
    if (source === CLIENT_API_STUB || source === WAILS_STUB) {
      return source;
    }
    if (source === "@wailsio/runtime") {
      return WAILS_STUB;
    }
    if (source === "@/services/clientApi") {
      return CLIENT_API_STUB;
    }
    if (source.startsWith("@/")) {
      return resolveAtImport(source);
    }
    return null;
  },
  load(id) {
    if (id === CLIENT_API_STUB) {
      return clientApiStubSource;
    }
    if (id === WAILS_STUB) {
      return wailsStubSource;
    }
    return null;
  },
};

function serverConfig(overrides = {}) {
  return {
    observability: { mode: "basic", retentionDays: 7, maxDiskMB: 1024 },
    backendListenAddr: "127.0.0.1:18090",
    proxyListenAddr: "127.0.0.1:18080",
    modelAdapters: [],
    routing: { mode: "local" },
    homeMetrics: { includeCacheWriteInHitRate: false },
    appearance: { theme: "light", palette: "nuanbai" },
    advertising: { enabled: false },
    desktop: { exitOnWindowClose: false, showDockIcon: true, hideWindowOnStartup: false },
    updates: { checkOnStartup: false },
    gateway: {
      enabled: false,
      listenAddr: "127.0.0.1:18091",
      tokenConfigured: false,
      publicModels: [],
    },
    outboundProxy: { enabled: false, url: "" },
    ...overrides,
  };
}

function adapter(overrides = {}) {
  return {
    id: "",
    displayName: "A",
    type: "openai",
    baseURL: "https://a.example/v1",
    apiKey: "sk-a",
    credentialSource: "static",
    tooltipData: "备注",
    modelID: "gpt-a",
    openAIEndpoint: "/v1/chat/completions",
    ...overrides,
  };
}

function clone(value) {
  return JSON.parse(JSON.stringify(value));
}

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function flush() {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

function createApi() {
  const api = {
    loadUserConfig: async () => serverConfig(),
    getProxyState: async () => ({}),
    getHomeMetricsSummary: async () => ({}),
    getHomeMetricsReport: async () => ({}),
    listRequests: async () => ({}),
    listRequestFilterOptions: async () => ({}),
    getLogCaptureStatus: async () => ({}),
    getModelAdapterTestResults: async () => ({}),
    getAppVersion: async () => "",
    getPlatform: async () => "",
    getLoginItemStatus: async () => "",
    setLoginItemEnabled: async () => "",
    testModelAdapter: async () => ({}),
    fetchModelAdapterModels: async () => ({ models: [] }),
    setAppearanceTheme: async () => {},
    saveUserConfig: async () => {},
    saveCursorConfig: async () => {},
    saveGatewayConfig: async () => {},
    saveModelAdapters: async () => {},
    saveSystemSettings: async () => {},
    saveHomeMetrics: async () => {},
  };
  return api;
}

const api = createApi();
const loadUserConfigCalls = [];
const rawLoadUserConfig = api.loadUserConfig;
api.loadUserConfig = (...args) => {
  loadUserConfigCalls.push(args);
  return rawLoadUserConfig(...args);
};

globalThis.__configSaveRace = { api };

const vite = await createServer({
  configFile: false,
  root,
  server: { middlewareMode: true },
  appType: "custom",
  logLevel: "error",
  optimizeDeps: { noDiscovery: true },
  ssr: { noExternal: ["@wailsio/runtime"] },
  plugins: [stubPlugin],
});

let mod;
try {
  mod = await vite.ssrLoadModule("/src/state/appState.js");

  function bindLoadUserConfig(factory) {
    api.loadUserConfig = (...args) => {
      loadUserConfigCalls.push(args);
      return factory(...args);
    };
  }

  async function baseline(overrides = {}) {
    const server = serverConfig(overrides);
    bindLoadUserConfig(async () => clone(server));
    await mod.reloadUserConfig({ savedScope: "all" });
    mod.setModelsEditorDraftDirty(false);
    loadUserConfigCalls.length = 0;
    api.saveCursorConfig = async () => {};
    api.saveGatewayConfig = async () => {};
    api.saveModelAdapters = async () => {};
    api.saveSystemSettings = async () => {};
    api.saveHomeMetrics = async () => {};
    return server;
  }

  // ── 1. A 保存中改 B：其它分区草稿不被回读覆盖，服务端独占字段仍来自回读 ──
  {
    await baseline();
    mod.appState.routingMode = "upstream";
    assert.equal(mod.isConfigSectionDirty("cursor"), true, "cursor 草稿应为脏");

    const saveGate = deferred();
    let saveCalls = 0;
    api.saveCursorConfig = () => {
      saveCalls += 1;
      return saveGate.promise;
    };
    const pending = mod.persistScopedUserConfig("cursor");
    assert.equal(mod.appState.configSaving, true, "保存期间 configSaving 应为 true");

    mod.appState.gatewayListenAddr = "127.0.0.1:19001";
    assert.equal(mod.isConfigSectionDirty("gateway"), true, "保存中改 gateway 应产生草稿");

    const persisted = serverConfig({
      routing: { mode: "upstream" },
      gateway: {
        enabled: true,
        listenAddr: "127.0.0.1:19091",
        tokenConfigured: true,
        publicModels: [],
      },
    });
    bindLoadUserConfig(async () => clone(persisted));
    saveGate.resolve();

    const result = await pending;
    assert.equal(result.ok, true, `cursor 保存应成功：${result.error}`);
    assert.equal(mod.appState.configSaving, false, "保存结束应复位 configSaving");
    assert.equal(mod.appState.routingMode, "upstream", "已保存分区应回读服务端值");
    assert.equal(mod.isConfigSectionDirty("cursor"), false, "已保存分区应回到干净态");
    assert.equal(
      mod.appState.gatewayListenAddr,
      "127.0.0.1:19001",
      "其它分区草稿不得被回读覆盖",
    );
    assert.equal(mod.isConfigSectionDirty("gateway"), true, "其它分区草稿应继续保持脏态");
    assert.equal(
      mod.appState.gatewayTokenConfigured,
      true,
      "分区快照不含的服务端生成字段必须采用回读值",
    );
    assert.equal(saveCalls, 1, "只应调用一次保存入口");
  }

  // ── 2. 回读中编辑同区：保留最新输入，脏态相对新的服务端基线 ──
  {
    await baseline();
    mod.appState.appearanceTheme = "dark";

    const readGate = deferred();
    api.saveSystemSettings = async () => {};
    bindLoadUserConfig(() => readGate.promise);
    const pending = mod.persistScopedUserConfig("settings");
    await flush();
    assert.equal(readGate instanceof Object, true, "read gate 已创建");
    assert.equal(mod.appState.configSaving, true, "回读期间仍在保存中");

    mod.appState.appearanceTheme = "light";
    readGate.resolve(serverConfig({ appearance: { theme: "dark", palette: "nuanbai" } }));

    const result = await pending;
    assert.equal(result.ok, true, `settings 保存应成功：${result.error}`);
    assert.equal(mod.appState.appearanceTheme, "light", "回读中编辑必须保留最新输入");
    assert.equal(mod.isConfigSectionDirty("settings"), true, "回读中编辑应保持脏态");
    assert.equal(mod.appState.configSaving, false, "回读结束应复位 configSaving");
  }

  // ── 3. 改回原值：仍以最新输入为准，脏态按服务端基线计算 ──
  {
    await baseline();
    mod.appState.routingMode = "upstream";

    const readGate = deferred();
    api.saveCursorConfig = async () => {};
    bindLoadUserConfig(() => readGate.promise);
    const pending = mod.persistScopedUserConfig("cursor");
    await flush();

    mod.appState.routingMode = "local";
    readGate.resolve(serverConfig({ routing: { mode: "upstream" } }));

    const result = await pending;
    assert.equal(result.ok, true, `cursor 保存应成功：${result.error}`);
    assert.equal(mod.appState.routingMode, "local", "改回原值应保留最新输入");
    assert.equal(mod.isConfigSectionDirty("cursor"), true, "与服务端已保存值不同应为脏");
  }

  // ── 4. 并发点按：只有首个请求生效，后续返回明确错误 ──
  {
    await baseline();
    mod.appState.routingMode = "upstream";

    const saveGate = deferred();
    let saveCalls = 0;
    api.saveCursorConfig = () => {
      saveCalls += 1;
      return saveGate.promise;
    };
    const first = mod.persistScopedUserConfig("cursor");
    const second = mod.persistScopedUserConfig("cursor");
    const rejected = await second;
    assert.equal(rejected.ok, false, "并发保存应被拒绝");
    assert.match(rejected.error, /已有配置操作正在进行/, "并发保存应返回明确提示");
    assert.equal(saveCalls, 1, "并发点按只应发出一次保存请求");

    saveGate.resolve();
    const accepted = await first;
    assert.equal(accepted.ok, true, "首个保存应正常完成");
    assert.equal(mod.appState.configSaving, false, "并发结束后应复位 configSaving");
  }

  // ── 5. 四分区各自保存：已保存分区干净，其它分区草稿保留 ──
  {
    const cases = [
      {
        scope: "cursor",
        name: "saveCursorConfig",
        draft: () => { mod.appState.routingMode = "upstream"; },
        persisted: { routing: { mode: "upstream" } },
        other: "gateway",
        editOther: () => { mod.appState.gatewayListenAddr = "127.0.0.1:19111"; },
        otherValue: () => mod.appState.gatewayListenAddr,
      },
      {
        scope: "gateway",
        name: "saveGatewayConfig",
        draft: () => { mod.appState.gatewayListenAddr = "127.0.0.1:19102"; },
        persisted: { gateway: { enabled: false, listenAddr: "127.0.0.1:19102", tokenConfigured: false, publicModels: [] } },
        other: "settings",
        editOther: () => { mod.appState.appearanceTheme = "dark"; },
        otherValue: () => mod.appState.appearanceTheme,
      },
      {
        scope: "models",
        name: "saveModelAdapters",
        draft: () => { mod.appState.modelAdapters = [adapter({ displayName: "A", modelID: "gpt-a" })]; },
        persisted: { modelAdapters: [adapter({ id: "srv-generated-a", displayName: "A", modelID: "gpt-a" })] },
        other: "cursor",
        editOther: () => { mod.appState.routingMode = "upstream"; },
        otherValue: () => mod.appState.routingMode,
        assertSaved: () => assert.equal(
          mod.appState.modelAdapters[0].id,
          "srv-generated-a",
          "模型保存后必须采用服务端生成的渠道 ID",
        ),
      },
      {
        scope: "settings",
        name: "saveSystemSettings",
        draft: () => { mod.appState.appearanceTheme = "dark"; },
        persisted: { appearance: { theme: "dark", palette: "nuanbai" } },
        other: "models",
        editOther: () => { mod.appState.modelAdapters = [adapter({ displayName: "B", modelID: "gpt-b" })]; },
        otherValue: () => mod.appState.modelAdapters.length,
      },
    ];

    for (const testCase of cases) {
      await baseline();
      testCase.draft();
      assert.equal(mod.isConfigSectionDirty(testCase.scope), true, `${testCase.scope} 草稿应为脏`);

      const saveGate = deferred();
      api[testCase.name] = () => saveGate.promise;
      const pending = mod.persistScopedUserConfig(testCase.scope);
      assert.equal(mod.appState.configSaving, true, `${testCase.scope} 保存中应为 true`);

      testCase.editOther();
      assert.equal(mod.isConfigSectionDirty(testCase.other), true, `${testCase.other} 草稿应为脏`);

      bindLoadUserConfig(async () => clone(serverConfig(testCase.persisted)));
      saveGate.resolve();
      const result = await pending;
      assert.equal(result.ok, true, `${testCase.scope} 保存应成功：${result.error}`);
      assert.equal(mod.isConfigSectionDirty(testCase.scope), false, `${testCase.scope} 保存后应为干净态`);
      assert.equal(mod.isConfigSectionDirty(testCase.other), true, `${testCase.other} 草稿应保持脏态`);
      assert.notEqual(testCase.otherValue(), undefined, `${testCase.other} 草稿值应仍可读取`);
      if (testCase.assertSaved) {
        testCase.assertSaved();
      }
      assert.equal(mod.appState.configSaving, false, `${testCase.scope} 保存后 configSaving 应为 false`);
    }
  }

  // ── 6. 保存中编辑模型：保留草稿字段，同时吸收服务端生成的 ID ──
  {
    await baseline();
    mod.appState.modelAdapters = [adapter({ displayName: "A", modelID: "gpt-a" })];

    const readGate = deferred();
    api.saveModelAdapters = async () => {};
    bindLoadUserConfig(() => readGate.promise);
    const pending = mod.persistScopedUserConfig("models");
    await flush();

    mod.appState.modelAdapters = [{
      ...mod.appState.modelAdapters[0],
      displayName: "A-edited",
    }];
    readGate.resolve(serverConfig({
      modelAdapters: [adapter({ id: "srv-id-a", displayName: "A", modelID: "gpt-a" })],
    }));

    const result = await pending;
    assert.equal(result.ok, true, `models 保存应成功：${result.error}`);
    assert.equal(mod.appState.modelAdapters[0].displayName, "A-edited", "保存中编辑的字段必须保留");
    assert.equal(mod.appState.modelAdapters[0].id, "srv-id-a", "保留草稿时仍须吸收服务端生成的 ID");
    assert.equal(mod.isConfigSectionDirty("models"), true, "保存中编辑应保持脏态");
  }

  // ── 7. 保存失败：草稿与快照保持不变，configSaving 复位 ──
  {
    await baseline();
    mod.appState.routingMode = "upstream";
    mod.appState.gatewayListenAddr = "127.0.0.1:19200";
    api.saveCursorConfig = async () => {
      throw new Error("save failed");
    };

    const result = await mod.persistScopedUserConfig("cursor");
    assert.equal(result.ok, false, "失败保存不得报告成功");
    assert.match(result.error, /save failed/, "失败原因应透传");
    assert.equal(mod.appState.routingMode, "upstream", "失败后 cursor 草稿必须保留");
    assert.equal(mod.isConfigSectionDirty("cursor"), true, "失败后 cursor 应保持脏态");
    assert.equal(mod.appState.gatewayListenAddr, "127.0.0.1:19200", "失败后其它分区草稿必须保留");
    assert.equal(mod.isConfigSectionDirty("gateway"), true, "失败后其它分区应保持脏态");
    assert.equal(mod.appState.configSaving, false, "失败后 configSaving 必须复位");
    assert.equal(loadUserConfigCalls.length, 0, "保存失败不应触发回读");
  }

  // ── 8. 回读规范化：服务端归一化结果成为新的干净基线 ──
  {
    await baseline();
    mod.appState.gatewayListenAddr = "127.0.0.1:19300";
    api.saveGatewayConfig = async () => {};
    bindLoadUserConfig(async () => serverConfig({
      gateway: {
        enabled: false,
        listenAddr: "",
        tokenConfigured: true,
        publicModels: [],
      },
    }));

    const result = await mod.persistScopedUserConfig("gateway");
    assert.equal(result.ok, true, `gateway 保存应成功：${result.error}`);
    assert.equal(mod.appState.gatewayListenAddr, "127.0.0.1:18091", "回读归一化值应写入状态");
    assert.equal(mod.appState.gatewayTokenConfigured, true, "回读服务端字段应写入状态");
    assert.equal(mod.isConfigSectionDirty("gateway"), false, "归一化后的服务端值应为干净基线");
  }

  // ── 9. 保存其它分区时，未改动的模型区采用服务端生成字段 ──
  {
    await baseline();
    mod.appState.appearanceTheme = "dark";
    api.saveSystemSettings = async () => {};
    bindLoadUserConfig(async () => serverConfig({
      appearance: { theme: "dark", palette: "nuanbai" },
      modelAdapters: [adapter({ id: "srv-generated-settings", displayName: "A", modelID: "gpt-a" })],
    }));

    const result = await mod.persistScopedUserConfig("settings");
    assert.equal(result.ok, true, `settings 保存应成功：${result.error}`);
    assert.equal(
      mod.appState.modelAdapters[0].id,
      "srv-generated-settings",
      "未改动的模型区必须采用服务端生成的渠道 ID",
    );
    assert.equal(mod.isConfigSectionDirty("models"), false, "未改动的模型区应保持干净");
  }

  // ── 10. 首页统计开关：成功保留其它区草稿，失败回滚值 ──
  {
    await baseline();
    mod.appState.gatewayListenAddr = "127.0.0.1:19400";
    api.saveHomeMetrics = async () => {};
    bindLoadUserConfig(async () => serverConfig({
      homeMetrics: { includeCacheWriteInHitRate: true },
    }));

    const success = await mod.saveIncludeCacheWriteInHitRate(true);
    assert.equal(success.ok, true, `统计开关保存应成功：${success.error}`);
    assert.equal(mod.appState.includeCacheWriteInHitRate, true, "统计开关应写入回读值");
    assert.equal(mod.appState.gatewayListenAddr, "127.0.0.1:19400", "统计开关保存不得覆盖其它区草稿");
    assert.equal(mod.isConfigSectionDirty("gateway"), true, "其它区草稿应保持脏态");

    const before = mod.appState.includeCacheWriteInHitRate;
    api.saveHomeMetrics = async () => {
      throw new Error("metrics failed");
    };
    const failure = await mod.saveIncludeCacheWriteInHitRate(!before);
    assert.equal(failure.ok, false, "统计开关失败不得报告成功");
    assert.match(failure.error, /metrics failed/, "统计开关失败原因应透传");
    assert.equal(mod.appState.includeCacheWriteInHitRate, before, "失败后统计开关应回滚");
    assert.equal(mod.appState.configSaving, false, "失败后 configSaving 应复位");
  }
} finally {
  await vite.close();
}

console.log("config save race tests passed");