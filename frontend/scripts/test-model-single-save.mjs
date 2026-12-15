import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

// ── R11：单模型保存只合并目标改动，不提交整页草稿 ──
// 通过真实 appState 导出入口和 Vite 虚拟模块模拟磁盘配置，不触碰真实数据或后端。

const root = fileURLToPath(new URL("..", import.meta.url));
const CLIENT_API_STUB = "\0model-single-save/clientApi";
const WAILS_STUB = "\0model-single-save/wails";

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
  "  const ctrl = globalThis.__modelSingleSave;",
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
  name: "model-single-save-stub",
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

function adapter(overrides = {}) {
  return {
    id: "",
    sort: 0,
    displayName: "A",
    type: "openai",
    baseURL: "https://a.example/v1",
    apiKey: "sk-a",
    credentialSource: "static",
    tooltipData: "备注 A",
    modelID: "gpt-a",
    openAIEndpoint: "/v1/chat/completions",
    ...overrides,
  };
}

function identityKey(source) {
  return [
    String(source.baseURL || "").trim().replace(/\/+$/, "").toLowerCase(),
    String(source.modelID || "").trim(),
    String(source.apiKey || "").trim(),
    String(source.displayName || "").trim(),
    String(source.openAIEndpoint || "").trim(),
  ].join("|");
}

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

function createDiskBackend() {
  const state = {
    config: serverConfig(),
    idByKey: new Map(),
    nextNewID: 1,
    savePayloads: [],
    saveError: null,
    saveGate: null,
    loadGate: null,
    restore() {
      const fixture = clone(state.config);
      const keyToID = new Map();
      fixture.modelAdapters = fixture.modelAdapters.map((item, index) => {
        const normalized = { ...adapter(), ...item, sort: index + 1 };
        if (!normalized.id) {
          normalized.id = `srv-${index + 1}`;
        }
        keyToID.set(identityKey(normalized), normalized.id);
        return normalized;
      });
      state.config = fixture;
      state.idByKey = keyToID;
      state.nextNewID = 1;
      state.savePayloads = [];
      state.saveError = null;
      state.saveGate = null;
      state.loadGate = null;
    },
    loadUserConfig() {
      if (state.loadGate) {
        const gate = state.loadGate;
        state.loadGate = null;
        return gate.promise.then(() => clone(state.config));
      }
      return Promise.resolve(clone(state.config));
    },
    async saveModelAdapters(payload) {
      if (state.saveGate) {
        const gate = state.saveGate;
        state.saveGate = null;
        await gate.promise;
      }
      if (state.saveError) {
        throw state.saveError;
      }
      state.savePayloads.push(clone(payload));
      const submitted = Array.isArray(payload?.modelAdapters) ? payload.modelAdapters : [];
      const disk = state.config;
      const previous = disk.modelAdapters;
      const previousIDs = new Set(previous.map((item) => String(item.id || "").trim()).filter(Boolean));

      const seenKeys = new Set();
      const next = submitted.map((item, index) => {
        const key = identityKey(item);
        if (seenKeys.has(key)) {
          throw new Error("模型适配器渠道不能重复");
        }
        seenKeys.add(key);
        let id = state.idByKey.get(key);
        if (!id) {
          id = `srv-new-${state.nextNewID}`;
          state.nextNewID += 1;
          state.idByKey.set(key, id);
        }
        return { ...item, id, sort: index + 1 };
      });

      const remap = {};
      const seenHints = new Set();
      let hintsValid = true;
      for (let index = 0; index < submitted.length; index += 1) {
        const oldID = String(submitted[index]?.id || "").trim();
        const newID = String(next[index]?.id || "").trim();
        if (!oldID || !newID || !previousIDs.has(oldID)) {
          continue;
        }
        if (seenHints.has(oldID)) {
          hintsValid = false;
          break;
        }
        seenHints.add(oldID);
        if (oldID !== newID) {
          remap[oldID] = newID;
        }
      }
      const effectiveRemap = hintsValid ? remap : {};
      const knownIDs = new Set(next.map((item) => item.id));
      for (const item of next) {
        const fb = item.providerFallback || {};
        const rewrite = (value) => effectiveRemap[value] || value;
        const nextFB = {
          ...fb,
          primaryChannelID: rewrite(String(fb.primaryChannelID || "")),
          candidateChannelIDs: (Array.isArray(fb.candidateChannelIDs) ? fb.candidateChannelIDs : []).map(rewrite),
        };
        item.providerFallback = nextFB;
        if (nextFB.enabled) {
          if (!knownIDs.has(nextFB.primaryChannelID)) {
            throw new Error(`模型 fallback 主渠道不存在：${nextFB.primaryChannelID}`);
          }
          for (const candidateID of nextFB.candidateChannelIDs) {
            if (!knownIDs.has(candidateID)) {
              throw new Error(`模型 fallback 候选渠道不存在：${candidateID}`);
            }
          }
        }
      }
      const publicModels = (disk.gateway.publicModels || [])
        .map((item) => ({
          ...item,
          targetAdapterID: effectiveRemap[item.targetAdapterID] || item.targetAdapterID,
        }))
        .filter((item) => knownIDs.has(item.targetAdapterID));
      state.config = {
        ...disk,
        modelAdapters: next,
        gateway: {
          ...disk.gateway,
          publicModels,
        },
      };
      return clone(state.config);
    },
  };
  state.restore();
  return state;
}

function makeDisk(options = {}) {
  const { withAlias = false } = options;
  const a = adapter({ id: "srv-a", sort: 1, displayName: "A", modelID: "gpt-a", tooltipData: "disk A" });
  const b = adapter({
    id: "srv-b",
    sort: 2,
    displayName: "B",
    baseURL: "https://b.example/v1",
    apiKey: "sk-b",
    modelID: "gpt-b",
    tooltipData: "disk B",
  });
  if (!withAlias) {
    return serverConfig({
      modelAdapters: [a, b],
      gateway: {
        enabled: true,
        listenAddr: "127.0.0.1:18091",
        tokenConfigured: false,
        publicModels: [
          { id: "pub-a", targetAdapterID: "srv-a" },
          { id: "pub-b", targetAdapterID: "srv-b" },
        ],
      },
    });
  }
  const c = adapter({
    id: "srv-c",
    sort: 3,
    displayName: "C",
    baseURL: "https://c.example/v1",
    apiKey: "sk-c",
    modelID: "gpt-c",
    tooltipData: "disk C",
  });
  const alias = adapter({
    id: "srv-alias",
    sort: 2,
    displayName: "Alias",
    baseURL: "https://alias.example/v1",
    apiKey: "sk-alias",
    modelID: "alias-model",
    tooltipData: "disk alias",
    providerFallback: {
      enabled: true,
      primaryChannelID: "srv-a",
      candidateChannelIDs: ["srv-c"],
    },
  });
  return serverConfig({
    modelAdapters: [a, alias.sort === 2 ? alias : alias, c],
    gateway: {
      enabled: true,
      listenAddr: "127.0.0.1:18091",
      tokenConfigured: false,
      publicModels: [
        { id: "pub-a", targetAdapterID: "srv-a" },
        { id: "pub-alias", targetAdapterID: "srv-alias" },
        { id: "pub-c", targetAdapterID: "srv-c" },
      ],
    },
  });
}

const backend = createDiskBackend();
const api = {
  loadUserConfig: (...args) => backend.loadUserConfig(...args),
  saveModelAdapters: (...args) => backend.saveModelAdapters(...args),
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
  setAppearanceTheme: async () => ({}),
  saveUserConfig: async () => {},
  saveCursorConfig: async () => {},
  saveGatewayConfig: async () => {},
  saveSystemSettings: async () => {},
  saveHomeMetrics: async () => {},
};

globalThis.__modelSingleSave = { api };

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

  async function baseline(config) {
    backend.config = clone(config);
    backend.restore();
    await mod.reloadUserConfig({ savedScope: "all" });
    mod.setModelsEditorDraftDirty(false);
    backend.savePayloads = [];
  }

  function pageAdapterByID(id) {
    return mod.appState.modelAdapters.find((item) => item.id === id) || null;
  }

  // 1. 页面删除 B 未保存，弹窗保存 A：磁盘 B 与网关映射保持不变，页面仍显示待删除
  {
    await baseline(makeDisk());
    const deleted = mod.deleteModelAdapterAt(1);
    assert.equal(deleted.ok, true, "删除 B 草稿应成功");
    assert.equal(mod.appState.modelAdapters.length, 1, "页面草稿应只显示 A");
    assert.equal(mod.isConfigSectionDirty("models"), true, "删除后模型区应为脏");

    const edited = {
      ...clone(pageAdapterByID("srv-a")),
      tooltipData: "saved A from dialog",
    };
    const result = await mod.saveModelAdapterAt(0, edited);
    assert.equal(result.ok, true, `单模型保存应成功：${result.error}`);
    assert.equal(result.adapter.id, "srv-a", "未改身份的目标应保留稳定 ID");
    assert.equal(result.index, 0, "应返回目标在页面草稿中的位置");

    assert.equal(backend.savePayloads.length, 1, "应只写入一次");
    const payload = backend.savePayloads[0];
    assert.deepEqual(
      payload.modelAdapters.map((item) => item.id),
      ["srv-a", "srv-b"],
      "单模型保存必须基于磁盘最新列表，不能缺失待删除的 B",
    );
    assert.equal(payload.modelAdapters[0].tooltipData, "saved A from dialog", "目标编辑应写入");
    assert.equal(payload.modelAdapters[1].tooltipData, "disk B", "磁盘 B 不应被页面草稿覆盖");

    assert.deepEqual(
      backend.config.modelAdapters.map((item) => [item.id, item.tooltipData]),
      [["srv-a", "saved A from dialog"], ["srv-b", "disk B"]],
      "磁盘应仅更新 A，B 保持不变",
    );
    assert.deepEqual(
      backend.config.gateway.publicModels,
      [
        { id: "pub-a", targetAdapterID: "srv-a" },
        { id: "pub-b", targetAdapterID: "srv-b" },
      ],
      "磁盘合法网关映射必须保留",
    );

    assert.deepEqual(
      mod.appState.modelAdapters.map((item) => item.id),
      ["srv-a"],
      "页面仍应显示待删除 B 后的草稿",
    );
    assert.equal(pageAdapterByID("srv-a").tooltipData, "saved A from dialog", "页面目标应同步已保存结果");
    assert.equal(mod.isConfigSectionDirty("models"), true, "页面仍有待保存删除，应保持脏态");

    // 显式整页保存才提交待删除 B
    const pageSaved = await mod.persistScopedUserConfig("models");
    assert.equal(pageSaved.ok, true, `整页保存应成功：${pageSaved.error}`);
    assert.deepEqual(
      backend.config.modelAdapters.map((item) => item.id),
      ["srv-a"],
      "显式整页保存后磁盘才删除 B",
    );
    assert.deepEqual(
      backend.config.gateway.publicModels,
      [{ id: "pub-a", targetAdapterID: "srv-a" }],
      "显式整页保存删除 B 后清理失效网关映射",
    );
    assert.equal(mod.appState.modelAdapters.length, 1, "显式保存后页面仍保留 A");
    assert.equal(mod.isConfigSectionDirty("models"), false, "显式整页保存后模型区应变干净");
  }

  // 2. 页面排序与新增草稿保留；单模型保存按磁盘顺序定位目标
  {
    await baseline(makeDisk());
    const a = clone(pageAdapterByID("srv-a"));
    const b = clone(pageAdapterByID("srv-b"));
    mod.appState.modelAdapters = mod.normalizeModelAdapters([
      { ...b, sort: 1 },
      { ...a, sort: 2 },
    ]);
    const dup = mod.duplicateModelAdapterAt(1);
    assert.equal(dup.ok, true, "复制 A 产生页面新增草稿");
    assert.equal(mod.appState.modelAdapters.length, 3, "页面应有 B、A、新增草稿");
    assert.equal(mod.appState.modelAdapters[2].id, "", "新增草稿 ID 应为空");

    const target = { ...clone(mod.appState.modelAdapters[1]), tooltipData: "A edited" };
    const result = await mod.saveModelAdapterAt(1, target);
    assert.equal(result.ok, true, `保存应成功：${result.error}`);
    assert.equal(result.index, 1, "返回目标在页面草稿中的位置");
    assert.deepEqual(
      backend.savePayloads[0].modelAdapters.map((item) => item.id),
      ["srv-a", "srv-b"],
      "持久化列表保持磁盘最新顺序且不包含页面新增草稿",
    );
    assert.equal(backend.savePayloads[0].modelAdapters[0].tooltipData, "A edited", "目标编辑写入");
    assert.equal(backend.savePayloads[0].modelAdapters[1].tooltipData, "disk B", "磁盘 B 保持原样");
    assert.deepEqual(
      mod.appState.modelAdapters.map((item) => item.id),
      ["srv-b", "srv-a", ""],
      "页面草稿顺序与新增项必须保留",
    );
    assert.equal(mod.appState.modelAdapters[1].tooltipData, "A edited", "页面目标更新为保存结果");
    assert.equal(mod.isConfigSectionDirty("models"), true, "页面草稿仍应保持脏态");
  }

  // 3. 新增模型保存只追加目标，不提交页面删除 B；页面保留待删除
  {
    await baseline(makeDisk());
    mod.deleteModelAdapterAt(1);
    const created = adapter({
      id: "",
      displayName: "New",
      baseURL: "https://new.example/v1",
      apiKey: "sk-new",
      modelID: "gpt-new",
      tooltipData: "new tooltip",
    });
    const result = await mod.saveModelAdapterAt(-1, created);
    assert.equal(result.ok, true, `新增保存应成功：${result.error}`);
    assert.equal(result.index, 1, "新增目标在页面草稿中追加到末尾");
    assert.ok(result.adapter?.id, "新增保存应返回服务端生成 ID");
    assert.deepEqual(
      backend.savePayloads[0].modelAdapters.map((item) => item.id),
      ["srv-a", "srv-b", ""],
      "新增提交必须包含磁盘全部模型且新模型 ID 为空",
    );
    assert.deepEqual(
      backend.config.modelAdapters.map((item) => [item.displayName, item.id]),
      [
        ["A", "srv-a"],
        ["B", "srv-b"],
        ["New", result.adapter.id],
      ],
      "磁盘应保留 B 并追加新模型",
    );
    assert.deepEqual(
      backend.config.gateway.publicModels.map((item) => item.id),
      ["pub-a", "pub-b"],
      "新增保存不得清理 B 的网关映射",
    );
    assert.deepEqual(
      mod.appState.modelAdapters.map((item) => item.displayName),
      ["A", "New"],
      "页面应保留删除 B 的草稿并显示新增模型",
    );
    assert.equal(mod.appState.modelAdapters[1].id, result.adapter.id, "页面新增项应带服务端 ID");
    assert.equal(mod.isConfigSectionDirty("models"), true, "页面仍需保存 B 的删除");
  }

  // 4. 身份变化：按磁盘最新定位并用旧 ID 提示，重映射页面网关与 fallback，保留页面其他草稿
  {
    await baseline(makeDisk({ withAlias: true }));
    const pageAdapters = mod.appState.modelAdapters;
    const targetBefore = clone(pageAdapters.find((item) => item.id === "srv-a"));
    const aliasBefore = clone(pageAdapters.find((item) => item.id === "srv-alias"));
    const cBefore = clone(pageAdapters.find((item) => item.id === "srv-c"));
    // 页面未保存排序 B(alias), A, C，并修改 alias 的备注为草稿
    mod.appState.modelAdapters = mod.normalizeModelAdapters([
      { ...aliasBefore, sort: 1, tooltipData: "draft alias" },
      { ...targetBefore, sort: 2 },
      { ...cBefore, sort: 3 },
    ]);
    const editedTarget = { ...targetBefore, modelID: "gpt-a2", tooltipData: "A identity changed" };
    const result = await mod.saveModelAdapterAt(1, editedTarget);
    assert.equal(result.ok, true, `身份变化保存应成功：${result.error}`);
    assert.equal(result.index, 1, "返回页面目标位置");
    assert.notEqual(result.adapter.id, "srv-a", "身份变化应产生服务端新 ID");

    assert.deepEqual(
      backend.savePayloads[0].modelAdapters.map((item) => item.id),
      ["srv-a", "srv-alias", "srv-c"],
      "单模型保存保持磁盘顺序并保留全部磁盘模型",
    );
    assert.equal(
      backend.savePayloads[0].modelAdapters[1].tooltipData,
      "disk alias",
      "其它模型未保存草稿不得写入磁盘",
    );
    assert.equal(
      backend.savePayloads[0].modelAdapters[0].id,
      "srv-a",
      "提交目标必须带编辑前稳定 ID 作为服务端重映射提示",
    );

    const diskA = backend.config.modelAdapters.find((item) => item.displayName === "A");
    const diskAlias = backend.config.modelAdapters.find((item) => item.id === "srv-alias");
    assert.equal(diskA.id, result.adapter.id, "磁盘目标应更新为新 ID");
    assert.equal(diskA.modelID, "gpt-a2", "磁盘目标字段应更新");
    assert.equal(diskAlias.tooltipData, "disk alias", "磁盘其它模型保持不变");
    assert.equal(
      diskAlias.providerFallback.primaryChannelID,
      result.adapter.id,
      "磁盘 fallback 引用应重映射到新 ID",
    );
    assert.deepEqual(
      backend.config.gateway.publicModels,
      [
        { id: "pub-a", targetAdapterID: result.adapter.id },
        { id: "pub-alias", targetAdapterID: "srv-alias" },
        { id: "pub-c", targetAdapterID: "srv-c" },
      ],
      "磁盘网关映射应只重映射目标 ID，保留其它映射",
    );

    assert.deepEqual(
      mod.appState.modelAdapters.map((item) => item.id),
      ["srv-alias", result.adapter.id, "srv-c"],
      "页面顺序与其它草稿应保留，目标 ID 应更新",
    );
    const pageAlias = mod.appState.modelAdapters.find((item) => item.id === "srv-alias");
    const pageA = mod.appState.modelAdapters.find((item) => item.id === result.adapter.id);
    assert.equal(pageAlias.tooltipData, "draft alias", "页面未保存草稿应保留");
    assert.equal(
      pageAlias.providerFallback.primaryChannelID,
      result.adapter.id,
      "页面 fallback 引用应重映射到新 ID",
    );
    assert.equal(pageA.modelID, "gpt-a2", "页面目标应更新为保存结果");
    assert.deepEqual(
      mod.appState.gatewayPublicModels,
      [
        { id: "pub-a", targetAdapterID: result.adapter.id },
        { id: "pub-alias", targetAdapterID: "srv-alias" },
        { id: "pub-c", targetAdapterID: "srv-c" },
      ],
      "页面网关映射应重映射目标 ID",
    );
    assert.equal(mod.isConfigSectionDirty("models"), true, "页面未保存草稿仍应为脏");
    assert.equal(mod.isConfigSectionDirty("gateway"), false, "仅随保存重映射的网关基线应保持干净");
  }

  // 5. 目标已从磁盘消失：拒绝写入并保持页面草稿
  {
    await baseline(makeDisk());
    const beforePage = clone(mod.appState.modelAdapters);
    const target = { ...clone(pageAdapterByID("srv-a")), tooltipData: "should not write" };
    backend.config.modelAdapters = backend.config.modelAdapters.filter((item) => item.id !== "srv-a");
    backend.config.gateway.publicModels = [{ id: "pub-b", targetAdapterID: "srv-b" }];
    const result = await mod.saveModelAdapterAt(0, target);
    assert.equal(result.ok, false, "目标消失时应拒绝写入");
    assert.match(result.error, /不存在|发生变化|刷新/, "应提示目标已变化");
    assert.equal(backend.savePayloads.length, 0, "目标消失时不应调用保存");
    assert.deepEqual(mod.appState.modelAdapters, beforePage, "失败后页面草稿应保持不变");
    assert.equal(mod.isConfigSectionDirty("models"), false, "失败后不应产生额外草稿脏态");
    assert.equal(mod.appState.configSaving, false, "失败后应复位保存锁");
  }

  // 6. 磁盘存在重复标识无法唯一定位：拒绝写入
  {
    await baseline(makeDisk());
    const duplicateA = {
      ...clone(backend.config.modelAdapters[0]),
      id: "srv-a",
      displayName: "A duplicate",
      modelID: "gpt-a-dup",
      sort: 3,
    };
    backend.config.modelAdapters = [...backend.config.modelAdapters, duplicateA];
    const beforePage = clone(mod.appState.modelAdapters);
    const target = { ...clone(pageAdapterByID("srv-a")), tooltipData: "should not write duplicate" };
    const result = await mod.saveModelAdapterAt(0, target);
    assert.equal(result.ok, false, "重复标识无法唯一定位时应拒绝写入");
    assert.match(result.error, /重复|无法|唯一|定位/, "应说明无法唯一定位");
    assert.equal(backend.savePayloads.length, 0, "无法唯一定位时不应调用保存");
    assert.deepEqual(mod.appState.modelAdapters, beforePage, "失败后页面草稿应保持不变");
    assert.equal(mod.appState.configSaving, false, "失败后应复位保存锁");
  }

  // 7. 保存失败保持草稿与锁复位；并发单模型保存只写一次
  {
    await baseline(makeDisk());
    const beforePage = clone(mod.appState.modelAdapters);
    backend.saveError = new Error("disk full");
    const target = { ...clone(pageAdapterByID("srv-a")), tooltipData: "failed edit" };
    const failed = await mod.saveModelAdapterAt(0, target);
    assert.equal(failed.ok, false, "保存失败应返回错误");
    assert.match(failed.error, /disk full/, "失败原因应透传");
    assert.deepEqual(mod.appState.modelAdapters, beforePage, "失败不得修改页面草稿");
    assert.equal(mod.isConfigSectionDirty("models"), false, "失败不得清空或误标页面草稿");
    assert.equal(mod.appState.configSaving, false, "失败后复位保存锁");

    backend.saveError = null;
    const gate = deferred();
    backend.saveGate = gate;
    const firstTarget = { ...clone(pageAdapterByID("srv-a")), tooltipData: "first concurrent" };
    const secondTarget = { ...clone(pageAdapterByID("srv-b")), tooltipData: "second concurrent" };
    const first = mod.saveModelAdapterAt(0, firstTarget);
    assert.equal(mod.appState.configSaving, true, "从第一次 await 前就应持有保存锁");
    const second = await mod.saveModelAdapterAt(1, secondTarget);
    assert.equal(second.ok, false, "保存进行中应拒绝并发单模型写入");
    assert.match(second.error, /正在进行|稍后/, "并发写入应提示稍后再试");
    gate.resolve();
    const firstResult = await first;
    assert.equal(firstResult.ok, true, `首个保存应成功：${firstResult.error}`);
    assert.equal(backend.savePayloads.length, 1, "并发单模型保存只应写入一次");
    assert.equal(mod.appState.configSaving, false, "完成后复位保存锁");
  }
} finally {
  await vite.close();
}

console.log("model single-model save tests passed");