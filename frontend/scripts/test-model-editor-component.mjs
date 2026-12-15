import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import { parse as parseSFC, compileScript } from "@vue/compiler-sfc";

// ── R12：ModelEditor 真实组件交互测试 ──
// 使用真实 ModelEditor/UI 组件与真实 appState，仅替换 Wails/clientApi 及磁盘后端；
// 用可控 Promise 暂停预读、写入、回读阶段，验证保存期间后续输入、baseline、重复提交和测试版本。

const root = fileURLToPath(new URL("..", import.meta.url));
const CLIENT_API_STUB = "\0model-editor/clientApi";
const WAILS_STUB = "\0model-editor/wails";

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
  "  const ctrl = globalThis.__modelEditorTest;",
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

const vueClientPlugin = {
  name: "model-editor-vue-client",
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
  transform(code, id) {
    const cleanID = id.split("?")[0];
    if (!cleanID.endsWith(".vue")) {
      return null;
    }
    const { descriptor, errors } = parseSFC(code, { filename: cleanID });
    if (errors.length > 0) {
      throw errors[0];
    }
    const scopeID = `component-${Buffer.from(cleanID).toString("hex").slice(-8)}`;
    if (!descriptor.scriptSetup && !descriptor.script) {
      const compiled = { content: "export default {}" };
      return { code: compiled.content };
    }
    const compiled = compileScript(descriptor, {
      id: scopeID,
      inlineTemplate: true,
    });
    return {
      code: compiled.content,
      map: compiled.map,
    };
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

function fixtureConfig() {
  const a = adapter({ id: "srv-a", sort: 1, displayName: "A", tooltipData: "disk A" });
  const b = adapter({
    id: "srv-b",
    sort: 2,
    displayName: "B",
    baseURL: "https://b.example/v1",
    apiKey: "sk-b",
    modelID: "gpt-b",
    tooltipData: "disk B",
  });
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

function createDiskBackend() {
  const state = {
    config: serverConfig(),
    idByKey: new Map(),
    nextNewID: 1,
    savePayloads: [],
    saveStarted: 0,
    saveCompleted: 0,
    saveError: null,
    loadGate: null,
    afterSaveLoadGate: null,
    saveGate: null,
    loadWaiting: false,
    saveWaiting: false,
    testWaiting: false,
    loadCalls: 0,
    testCalls: [],
    testResultFactory: null,
    testGate: null,
    restore(fixture) {
      const copied = clone(fixture);
      const keyToID = new Map();
      copied.modelAdapters = copied.modelAdapters.map((item, index) => {
        const normalized = { ...adapter(), ...item, sort: index + 1 };
        if (!normalized.id) {
          normalized.id = `srv-${index + 1}`;
        }
        keyToID.set(identityKey(normalized), normalized.id);
        return normalized;
      });
      state.config = copied;
      state.idByKey = keyToID;
      state.nextNewID = 1;
      state.savePayloads = [];
      state.saveStarted = 0;
      state.saveCompleted = 0;
      state.saveError = null;
      state.loadGate = null;
      state.afterSaveLoadGate = null;
      state.saveGate = null;
      state.loadWaiting = false;
      state.saveWaiting = false;
      state.testWaiting = false;
      state.loadCalls = 0;
      state.testCalls = [];
      state.testResultFactory = null;
      state.testGate = null;
    },
    async loadUserConfig() {
      state.loadCalls += 1;
      if (state.loadGate) {
        const gate = state.loadGate;
        state.loadGate = null;
        state.loadWaiting = true;
        try {
          await gate.promise;
        } finally {
          state.loadWaiting = false;
        }
      }
      return clone(state.config);
    },
    async saveModelAdapters(payload) {
      state.saveStarted += 1;
      if (state.saveGate) {
        const gate = state.saveGate;
        state.saveGate = null;
        state.saveWaiting = true;
        try {
          await gate.promise;
        } finally {
          state.saveWaiting = false;
        }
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
      state.saveCompleted += 1;
      if (state.afterSaveLoadGate) {
        state.loadGate = state.afterSaveLoadGate;
        state.afterSaveLoadGate = null;
      }
      return clone(state.config);
    },
    async testModelAdapter(source) {
      state.testCalls.push(clone(source));
      if (state.testGate) {
        const gate = state.testGate;
        state.testGate = null;
        state.testWaiting = true;
        try {
          await gate.promise;
        } finally {
          state.testWaiting = false;
        }
      }
      if (state.testResultFactory) {
        return state.testResultFactory(clone(source));
      }
      return {};
    },
    armLoadGate() {
      const gate = deferred();
      state.loadGate = gate;
      return gate;
    },
    armWriteGate() {
      const gate = deferred();
      state.saveGate = gate;
      return gate;
    },
    armReadbackGate() {
      const gate = deferred();
      state.afterSaveLoadGate = gate;
      return gate;
    },
    armTestGate() {
      const gate = deferred();
      state.testGate = gate;
      return gate;
    },
  };
  state.restore(fixtureConfig());
  return state;
}

// ── 轻量无 DOM 渲染器：真实执行组件 setup/render/事件/directive ──

function createNode(tag, nodeType = 1) {
  const node = {
    nodeType,
    tagName: nodeType === 1 ? String(tag).toUpperCase() : "",
    type: tag,
    props: {},
    children: [],
    parentNode: null,
    textContent: "",
    value: "",
    checked: false,
    disabled: false,
    _listeners: new Map(),
    _handlers: new Map(),
    style: {},
    dataset: {},
    addEventListener(eventName, listener) {
      if (typeof listener !== "function") {
        return;
      }
      const list = this._listeners.get(eventName) || [];
      list.push(listener);
      this._listeners.set(eventName, list);
    },
    removeEventListener(eventName, listener) {
      const list = this._listeners.get(eventName);
      if (!list) {
        return;
      }
      const index = list.indexOf(listener);
      if (index >= 0) {
        list.splice(index, 1);
      }
    },
    setAttribute(name, value) {
      this.props[name] = value;
    },
    removeAttribute(name) {
      delete this.props[name];
    },
    getAttribute(name) {
      return this.props[name];
    },
    click() {
      dispatchNodeEvent(this, "click");
    },
  };
  return node;
}

function insertNode(child, parent, anchor) {
  if (!child) {
    return;
  }
  if (child.parentNode) {
    removeNode(child);
  }
  child.parentNode = parent;
  const anchorIndex = anchor ? parent.children.indexOf(anchor) : -1;
  if (anchorIndex >= 0) {
    parent.children.splice(anchorIndex, 0, child);
  } else {
    parent.children.push(child);
  }
}

function removeNode(child) {
  if (!child) {
    return;
  }
  const parent = child.parentNode;
  if (!parent) {
    return;
  }
  const index = parent.children.indexOf(child);
  if (index >= 0) {
    parent.children.splice(index, 1);
  }
  child.parentNode = null;
}

function setElementText(el, text) {
  el.children.forEach((child) => {
    child.parentNode = null;
  });
  el.children = [];
  el.textContent = String(text ?? "");
}

function patchProp(el, key, _prevValue, nextValue) {
  el.props[key] = nextValue;
  if (/^on[A-Z]/.test(key)) {
    const eventName = key.slice(2).toLowerCase();
    if (typeof nextValue === "function" || Array.isArray(nextValue)) {
      el._handlers.set(eventName, nextValue);
    } else {
      el._handlers.delete(eventName);
    }
    return;
  }
  if (key === "value") {
    el.value = nextValue ?? "";
    return;
  }
  if (key === "disabled") {
    el.disabled = Boolean(nextValue);
    return;
  }
  if (key === "checked") {
    el.checked = Boolean(nextValue);
    return;
  }
}

const fakeDocument = (() => {
  const body = createNode("body", 1);
  return {
    body,
    activeElement: null,
    documentElement: { dataset: {}, style: {} },
    addEventListener() {},
    removeEventListener() {},
    querySelector(selector) {
      if (selector === "body") {
        return body;
      }
      return null;
    },
    createElement(tag) {
      return createNode(tag);
    },
  };
})();

globalThis.document = fakeDocument;
globalThis.window = {
  setTimeout: (...args) => setTimeout(...args),
  clearTimeout: (...args) => clearTimeout(...args),
  addEventListener() {},
  removeEventListener() {},
  matchMedia: () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }),
};
const { createRenderer, nextTick } = await import("vue");
const { createApp: createFakeApp } = createRenderer({
  patchProp,
  insert: insertNode,
  remove: removeNode,
  createElement: (tag) => createNode(tag),
  createText: (text) => {
    const node = createNode("#text", 3);
    node.textContent = text;
    return node;
  },
  createComment: (text) => {
    const node = createNode("#comment", 8);
    node.textContent = text;
    return node;
  },
  setText(node, text) {
    node.textContent = text;
  },
  setElementText,
  parentNode(node) {
    return node.parentNode;
  },
  nextSibling(node) {
    const parent = node.parentNode;
    if (!parent) {
      return null;
    }
    const index = parent.children.indexOf(node);
    return parent.children[index + 1] || null;
  },
  querySelector(selector) {
    return fakeDocument.querySelector(selector);
  },
  setScopeId(el, id) {
    el.props[id] = "";
  },
  cloneNode(node) {
    return createNode(node.tagName || node.type, node.nodeType);
  },
  insertStaticContent(content, parent, anchor) {
    const node = createNode("#static", 3);
    node.textContent = content;
    insertNode(node, parent, anchor);
    return [node, node];
  },
  getPublicInstance(instance) {
    return instance;
  },
});

function dispatchNodeEvent(node, eventName) {
  const event = {
    type: eventName,
    target: node,
    currentTarget: node,
    preventDefault() {},
    stopPropagation() {},
  };
  const handler = node._handlers.get(eventName);
  if (Array.isArray(handler)) {
    for (const entry of handler) {
      if (typeof entry === "function") {
        entry(event);
      }
    }
  } else if (typeof handler === "function") {
    handler(event);
  }
  const listeners = (node._listeners.get(eventName) || []).slice();
  for (const listener of listeners) {
    listener(event);
  }
}

function walkNodes(node, output = []) {
  if (!node) {
    return output;
  }
  if (node.nodeType === 1) {
    output.push(node);
  }
  for (const child of node.children || []) {
    walkNodes(child, output);
  }
  return output;
}

function textOf(node) {
  if (!node) {
    return "";
  }
  if (node.nodeType === 3) {
    return node.textContent || "";
  }
  if (node.nodeType === 1 && node.children.length === 0 && node.tagName === "#STATIC") {
    return node.textContent || "";
  }
  let text = node.nodeType === 1 ? (node.textContent || "") : "";
  if (node.children && node.children.length > 0) {
    text += node.children.map(textOf).join("");
  }
  return text;
}

function findInputByPlaceholder(container, placeholder) {
  return walkNodes(container).find((node) => (
    node.tagName === "INPUT" && node.props.placeholder === placeholder
  )) || null;
}

function findButtonByText(container, label) {
  return walkNodes(container).find((node) => (
    node.tagName === "BUTTON" && textOf(node).trim() === label
  )) || null;
}

function findNodeByTitle(container, title) {
  return walkNodes(container).find((node) => node.props?.title === title) || null;
}

function setInputValue(input, value) {
  input.value = value;
  dispatchNodeEvent(input, "input");
}

async function flushAsync() {
  for (let index = 0; index < 6; index += 1) {
    await Promise.resolve();
    await nextTick();
  }
}

async function waitFor(predicate, label, timeoutMS = 1500) {
  const started = Date.now();
  while (true) {
    if (predicate()) {
      return;
    }
    if (Date.now() - started > timeoutMS) {
      throw new Error(`等待超时：${label}`);
    }
    await Promise.resolve();
    await nextTick();
    await new Promise((resolve) => setImmediate(resolve));
  }
}

const backend = createDiskBackend();
let mod = null;
let ModelEditor = null;
const api = {
  loadUserConfig: (...args) => backend.loadUserConfig(...args),
  saveModelAdapters: (...args) => backend.saveModelAdapters(...args),
  testModelAdapter: (...args) => backend.testModelAdapter(...args),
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
  fetchModelAdapterModels: async () => ({ models: [] }),
  setAppearanceTheme: async () => ({}),
  saveUserConfig: async () => {},
  saveCursorConfig: async () => {},
  saveGatewayConfig: async () => {},
  saveSystemSettings: async () => {},
  saveHomeMetrics: async () => {},
};

globalThis.__modelEditorTest = { api };

const vite = await createServer({
  configFile: false,
  root,
  server: { middlewareMode: true },
  appType: "custom",
  logLevel: "error",
  optimizeDeps: { noDiscovery: true },
  ssr: { noExternal: ["@wailsio/runtime"] },
  plugins: [vueClientPlugin],
});

async function resetPage(config = fixtureConfig()) {
  backend.restore(config);
  await mod.reloadUserConfig({ savedScope: "all" });
  mod.setModelsEditorDraftDirty(false);
  mod.appState.modelAdapterTestResults = {};
  backend.savePayloads = [];
  backend.saveStarted = 0;
  backend.saveCompleted = 0;
  backend.loadCalls = 0;
  backend.testCalls = [];
  backend.testResultFactory = null;
  backend.testWaiting = false;
  backend.testGate = null;
  backend.loadGate = null;
  backend.afterSaveLoadGate = null;
  backend.saveGate = null;
  backend.loadWaiting = false;
  backend.saveWaiting = false;
  backend.saveError = null;
}

function mountEditor({ index = 0, adapterSource, onSaved, onClose }) {
  const container = createNode("div");
  const modelEditor = ModelEditor;
  const savedListeners = [];
  const closeListeners = [];
  const app = createFakeApp(modelEditor, {
    index,
    adapter: clone(adapterSource),
    onSaved: (value) => {
      savedListeners.push(value);
      if (onSaved) {
        onSaved(value);
      }
    },
    onClose: () => {
      closeListeners.push(true);
      if (onClose) {
        onClose();
      }
    },
  });
  app.mount(container);
  return {
    container,
    app,
    unmount() {
      app.unmount();
    },
    savedCount() {
      return savedListeners.length;
    },
    closeCount() {
      return closeListeners.length;
    },
    savedAdapters: savedListeners,
  };
}

try {
  mod = await vite.ssrLoadModule("/src/state/appState.js");
  const editorModule = await vite.ssrLoadModule("/src/components/ModelEditor.vue");
  ModelEditor = editorModule.default;

  const DISPLAY_NAME_PLACEHOLDER = "例如：GPT-5";
  const BASE_URL_PLACEHOLDER = "例如：https://api.openai.com/v1";

  // 1. 预读、写入、回读三个阶段输入 B：保留草稿、不关闭、不清脏态；第二次保存 B 才变干净
  for (const phase of ["pre-read", "write", "readback"]) {
    await resetPage();
    const initial = clone(mod.appState.modelAdapters[0]);
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    const input = findInputByPlaceholder(mounted.container, DISPLAY_NAME_PLACEHOLDER);
    assert.ok(input, `${phase}: 应渲染显示名称输入框`);
    assert.equal(input.value, "A", `${phase}: 初始显示名称应为 A`);

    const gate = phase === "pre-read"
      ? backend.armLoadGate()
      : phase === "write"
        ? backend.armWriteGate()
        : backend.armReadbackGate();
    const saveButton = findButtonByText(mounted.container, "保存");
    assert.ok(saveButton, `${phase}: 应渲染保存按钮`);

    saveButton.click();
    if (phase === "pre-read") {
      await waitFor(() => backend.loadWaiting, `${phase}: 等待预读暂停`);
    } else if (phase === "write") {
      await waitFor(() => backend.saveWaiting, `${phase}: 等待写入暂停`);
    } else {
      await waitFor(() => backend.loadWaiting, `${phase}: 等待回读暂停`);
    }
    // 保存期间继续编辑 A→B
    setInputValue(input, "B");
    await nextTick();
    assert.equal(input.value, "B", `${phase}: 保存期间输入应显示 B`);
    assert.equal(mod.appState.modelsEditorDraftDirty, true, `${phase}: 保存期间输入应保持未保存标记`);

    gate.resolve();
    await waitFor(() => !mod.appState.configSaving, `${phase}: 第一次保存结束`);
    await waitFor(() => mounted.savedCount() >= 1, `${phase}: 第一次保存应发出 saved`);
    await flushAsync();

    assert.equal(input.value, "B", `${phase}: 第一次保存后不得覆盖后续输入 B`);
    assert.equal(mounted.closeCount(), 0, `${phase}: 有后续输入时应保留弹窗`);
    assert.equal(mod.appState.modelsEditorDraftDirty, true, `${phase}: 后续输入 B 仍应为未保存`);
    assert.equal(backend.savePayloads.length, 1, `${phase}: 第一次应只写一次`);
    assert.equal(backend.savePayloads[0].modelAdapters[0].displayName, "A", `${phase}: 第一次提交 A`);
    assert.equal(mounted.savedAdapters[0].displayName, "A", `${phase}: 返回的已保存适配器应为提交版本 A`);

    // 第二次保存 B：此时才变干净并关闭弹窗
    const secondSaveButton = findButtonByText(mounted.container, "保存");
    assert.ok(secondSaveButton, `${phase}: 第二次保存按钮应存在`);
    secondSaveButton.click();
    await waitFor(() => !mod.appState.configSaving && mounted.closeCount() >= 1, `${phase}: 第二次保存 B 应结束并关闭`);
    await flushAsync();
    assert.equal(backend.savePayloads.length, 2, `${phase}: 第二次保存应写入一次`);
    assert.equal(backend.savePayloads[1].modelAdapters[0].displayName, "B", `${phase}: 第二次应提交 B`);
    assert.equal(mounted.closeCount(), 1, `${phase}: 第二次保存 B 后应关闭弹窗`);
    assert.equal(mod.appState.modelsEditorDraftDirty, false, `${phase}: 第二次保存 B 后应变干净`);
    mounted.unmount();
  }

  // 2. 预读、写入、回读期间 A→B 并改回原值 A：干净收尾，不丢输入
  for (const phase of ["pre-read", "write", "readback"]) {
    await resetPage();
    const initial = clone(mod.appState.modelAdapters[0]);
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    const input = findInputByPlaceholder(mounted.container, DISPLAY_NAME_PLACEHOLDER);
    const gate = phase === "pre-read"
      ? backend.armLoadGate()
      : phase === "write"
        ? backend.armWriteGate()
        : backend.armReadbackGate();
    findButtonByText(mounted.container, "保存").click();
    if (phase === "pre-read") {
      await waitFor(() => backend.loadWaiting, `${phase}: 等待预读暂停`);
    } else if (phase === "write") {
      await waitFor(() => backend.saveWaiting, `${phase}: 等待写入暂停`);
    } else {
      await waitFor(() => backend.loadWaiting, `${phase}: 等待回读暂停`);
    }
    setInputValue(input, "B");
    await nextTick();
    setInputValue(input, "A");
    await nextTick();
    gate.resolve();
    await waitFor(() => !mod.appState.configSaving, `${phase}: 保存结束`);
    await waitFor(() => mounted.closeCount() >= 1 || mounted.savedCount() >= 1, `${phase}: 保存结果返回`);
    await flushAsync();
    assert.equal(input.value, "A", `${phase}: 改回原值 A 应保留`);
    assert.equal(mod.appState.modelsEditorDraftDirty, false, `${phase}: 改回提交值后应为干净`);
    assert.equal(mounted.closeCount(), 1, `${phase}: 无后续差异时应关闭弹窗`);
    mounted.unmount();
  }

  // 3. baseline 按提交快照更新：提交 B 后在保存期间改回原值 A，应保持脏态并保留 A，二次保存才干净
  for (const phase of ["pre-read", "write", "readback"]) {
    await resetPage();
    const initial = clone(mod.appState.modelAdapters[0]);
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    const input = findInputByPlaceholder(mounted.container, DISPLAY_NAME_PLACEHOLDER);
    setInputValue(input, "B");
    await nextTick();
    const gate = phase === "pre-read"
      ? backend.armLoadGate()
      : phase === "write"
        ? backend.armWriteGate()
        : backend.armReadbackGate();
    findButtonByText(mounted.container, "保存").click();
    if (phase === "pre-read") {
      await waitFor(() => backend.loadWaiting, `${phase}: 等待预读暂停`);
    } else if (phase === "write") {
      await waitFor(() => backend.saveWaiting, `${phase}: 等待写入暂停`);
    } else {
      await waitFor(() => backend.loadWaiting, `${phase}: 等待回读暂停`);
    }
    setInputValue(input, "A");
    await nextTick();
    gate.resolve();
    await waitFor(() => !mod.appState.configSaving, `${phase}: 保存结束`);
    await waitFor(() => mounted.savedCount() >= 1, `${phase}: 保存返回`);
    await flushAsync();
    assert.equal(backend.savePayloads[0].modelAdapters[0].displayName, "B", `${phase}: 第一次提交 B`);
    assert.equal(input.value, "A", `${phase}: 保存期间改回 A 必须保留`);
    assert.equal(mounted.closeCount(), 0, `${phase}: baseline 是提交的 B，A 仍有差异不得关闭`);
    assert.equal(mod.appState.modelsEditorDraftDirty, true, `${phase}: A 与已保存 B 不同应保持脏态`);
    assert.ok(backend.savePayloads[0].modelAdapters[0].id, `${phase}: 提交应带目标 ID`);
    // 二次保存 A 变干净
    findButtonByText(mounted.container, "保存").click();
    await waitFor(() => !mod.appState.configSaving && mounted.closeCount() >= 1, `${phase}: 二次保存 A 关闭`);
    await flushAsync();
    assert.equal(backend.savePayloads.length, 2, `${phase}: 二次保存写入一次`);
    assert.equal(backend.savePayloads[1].modelAdapters[0].displayName, "A", `${phase}: 二次提交 A`);
    assert.equal(mod.appState.modelsEditorDraftDirty, false, `${phase}: 二次保存 A 后干净`);
    mounted.unmount();
  }

  // 4. 保存失败不清草稿；失败后可重试
  {
    await resetPage();
    const initial = clone(mod.appState.modelAdapters[0]);
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    const input = findInputByPlaceholder(mounted.container, DISPLAY_NAME_PLACEHOLDER);
    setInputValue(input, "B");
    await nextTick();
    backend.saveError = new Error("disk full");
    findButtonByText(mounted.container, "保存").click();
    await waitFor(() => !mod.appState.configSaving && backend.saveStarted >= 1, "失败保存结束");
    await flushAsync();
    assert.match(backend.saveError?.message || "", /disk full/, "应触发写入失败");
    assert.equal(input.value, "B", "保存失败不得清空或覆盖草稿");
    assert.equal(mounted.closeCount(), 0, "保存失败不得关闭弹窗");
    assert.equal(mod.appState.modelsEditorDraftDirty, true, "保存失败后仍应保持未保存");
    assert.equal(backend.savePayloads.length, 0, "失败不应记录成功写入");

    backend.saveError = null;
    findButtonByText(mounted.container, "保存").click();
    await waitFor(() => !mod.appState.configSaving && mounted.closeCount() >= 1, "重试保存成功关闭");
    await flushAsync();
    assert.equal(input.value, "B", "重试成功后草稿仍为 B");
    assert.equal(backend.savePayloads.length, 1, "重试写入一次");
    assert.equal(backend.savePayloads[0].modelAdapters[0].displayName, "B", "重试提交 B");
    assert.equal(mod.appState.modelsEditorDraftDirty, false, "重试保存成功后干净");
    mounted.unmount();
  }

  // 5. 双击保存只写一次
  {
    await resetPage();
    const initial = clone(mod.appState.modelAdapters[0]);
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    const gate = backend.armWriteGate();
    const saveButton = findButtonByText(mounted.container, "保存");
    // 同一轮事件中连续两次点击（DOM disabled 更新前）
    saveButton.click();
    saveButton.click();
    await waitFor(() => backend.saveWaiting, "双击后写入暂停");
    gate.resolve();
    await waitFor(() => !mod.appState.configSaving && mounted.closeCount() >= 1, "双击保存结束");
    await flushAsync();
    assert.equal(backend.saveStarted, 1, "双击只应调用一次写入");
    assert.equal(backend.savePayloads.length, 1, "双击只应持久化一次");
    assert.equal(mounted.closeCount(), 1, "双击只应关闭一次");
    mounted.unmount();
  }

  // 6. 保存并测试：只持久化目标编辑并保留页面待删除 B；测试结果只对应提交版本
  {
    await resetPage(fixtureConfig());
    const deleted = mod.deleteModelAdapterAt(1);
    assert.equal(deleted.ok, true, "页面应能删除 B 草稿");
    const initial = clone(mod.appState.modelAdapters[0]);
    assert.equal(mod.appState.modelAdapters.length, 1, "页面只显示 A");
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    const baseURLInput = findInputByPlaceholder(mounted.container, BASE_URL_PLACEHOLDER);
    assert.ok(baseURLInput, "应渲染接口地址输入框");
    assert.equal(baseURLInput.value, "https://a.example/v1", "初始接口地址");
    backend.testResultFactory = (tested) => ({
      adapterID: tested.id,
      requestHash: mod.buildModelAdapterTestRequestHash(tested),
      status: "success",
      tokensPerSecond: 12,
      firstTextTokenMS: 100,
      totalDurationMS: 500,
      outputTokens: 32,
      summaryText: "",
      testedAt: "2026-01-01T00:00:00Z",
    });

    const gate = backend.armWriteGate();
    const testGate = backend.armTestGate();
    findButtonByText(mounted.container, "保存并测试").click();
    await waitFor(() => backend.saveWaiting, "保存并测试写入暂停");
    // 保存期间修改接口地址，测试仍必须针对提交的旧版本
    setInputValue(baseURLInput, "https://b.example/v1");
    await nextTick();
    gate.resolve();
    await waitFor(() => backend.testWaiting, "保存并测试等待测试结果");
    // 测试请求期间继续输入，仍须保留草稿且结果只对应提交版本
    setInputValue(baseURLInput, "https://c.example/v1");
    await nextTick();
    testGate.resolve();
    await waitFor(() => backend.testCalls.length >= 1, "触发模型测试");
    await waitFor(() => Object.keys(mod.appState.modelAdapterTestResults).length >= 1, "测试结果回填");
    await flushAsync();

    assert.equal(backend.savePayloads.length, 1, "保存并测试只写入一次");
    assert.deepEqual(
      backend.savePayloads[0].modelAdapters.map((item) => item.id),
      ["srv-a", "srv-b"],
      "保存并测试必须基于磁盘列表保留待删除 B",
    );
    assert.equal(backend.savePayloads[0].modelAdapters[0].baseURL, "https://a.example/v1", "写入提交版 A");
    assert.equal(backend.savePayloads[0].modelAdapters[1].tooltipData, "disk B", "磁盘 B 不被页面删除覆盖");
    assert.equal(backend.testCalls.length, 1, "应只测试一次");
    assert.equal(backend.testCalls[0].baseURL, "https://a.example/v1", "测试必须针对提交保存的旧版本");
    assert.equal(baseURLInput.value, "https://c.example/v1", "保存并测试期间的后续输入 C 应保留");
    assert.equal(mounted.closeCount(), 0, "保存并测试有后续输入应保留弹窗");
    assert.equal(mod.appState.modelsEditorDraftDirty, true, "新输入 B 仍应为脏");
    assert.deepEqual(
      mod.appState.modelAdapters.map((item) => item.id),
      ["srv-a"],
      "页面仍保留待删除 B 的草稿",
    );
    const savedResult = Object.values(mod.appState.modelAdapterTestResults)[0];
    assert.ok(savedResult, "应保存测试结果");
    assert.notEqual(
      savedResult.requestHash,
      mod.buildModelAdapterTestRequestHash(mod.normalizeModelAdapter({
        ...initial,
        baseURL: "https://c.example/v1",
      })),
      "测试结果 hash 应属于提交版本而非当前草稿",
    );
    const renderedText = textOf(mounted.container);
    assert.ok(renderedText.includes("需重测"), "测试结果应对当前已变更草稿标为需重测");
    mounted.unmount();
  }

  // 7. 旧成功结果（同 adapterID 且同 requestHash）+ 本次测试抛错：不得吞掉本次异常，且保留测试期间草稿修改
  {
    await resetPage();
    const initial = clone(mod.appState.modelAdapters[0]);
    const initialHash = mod.buildModelAdapterTestRequestHash(mod.normalizeModelAdapter(initial));
    mod.appState.modelAdapterTestResults = {
      "srv-a": {
        adapterID: "srv-a",
        requestHash: initialHash,
        status: "success",
        tokensPerSecond: 77,
        firstTextTokenMS: 80,
        totalDurationMS: 300,
        outputTokens: 44,
        tokensEstimated: false,
        summaryText: "77 t/s | 首字 80 ms",
        error: "",
        rawResponse: "",
        testedAt: "2025-01-01T00:00:00Z",
      },
    };
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    const input = findInputByPlaceholder(mounted.container, DISPLAY_NAME_PLACEHOLDER);
    const testGate = backend.armTestGate();
    backend.testResultFactory = () => {
      throw new Error("本次测试传输失败");
    };
    findButtonByText(mounted.container, "保存并测试").click();
    await waitFor(() => backend.testWaiting, "旧成功+本次异常等待测试暂停");
    setInputValue(input, "C");
    await nextTick();
    assert.equal(mod.appState.modelsEditorDraftDirty, true, "测试期间输入 C 应为未保存");
    testGate.resolve();
    await waitFor(() => backend.testCalls.length >= 1, "旧成功+本次异常已执行测试");
    await flushAsync();

    assert.equal(input.value, "C", "本次测试异常后不得覆盖测试期间输入的草稿 C");
    assert.equal(mod.appState.modelsEditorDraftDirty, true, "本次测试异常后草稿 C 仍为未保存");
    assert.equal(mounted.closeCount(), 0, "本次测试异常不应关闭弹窗");
    const renderedText = textOf(mounted.container);
    assert.ok(renderedText.includes("失败"), "旧成功结果不得吞掉本次测试异常，应显示失败");
    assert.ok(!renderedText.includes("通过"), "有旧成功结果时本次异常不得仍显示通过");
    assert.ok(findNodeByTitle(mounted.container, "失败 · 查看详情"), "应显示本次本地异常提示");
    mounted.unmount();
  }

  // 8. 旧失败结果 + 本次测试抛错：不得因历史失败结果吞掉本次异常
  {
    await resetPage();
    const initial = clone(mod.appState.modelAdapters[0]);
    const initialHash = mod.buildModelAdapterTestRequestHash(mod.normalizeModelAdapter(initial));
    mod.appState.modelAdapterTestResults = {
      "srv-a": {
        adapterID: "srv-a",
        requestHash: initialHash,
        status: "error",
        summaryText: "旧失败",
        error: "",
        rawResponse: "",
        testedAt: "2025-01-01T00:00:00Z",
      },
    };
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    backend.testResultFactory = () => {
      throw new Error("本次新的测试异常");
    };
    findButtonByText(mounted.container, "保存并测试").click();
    await waitFor(() => backend.testCalls.length >= 1, "旧失败+本次异常已执行测试");
    await flushAsync();

    assert.ok(findNodeByTitle(mounted.container, "失败 · 查看详情"), "应显示本次本地异常详情");
    assert.equal(findNodeByTitle(mounted.container, "失败"), null, "不得退回到无详情的旧失败结果");
    mounted.unmount();
  }

  // 9. 本次调用实际写入新结构化结果后仍抛错：使用本次最新结果，不被旧成功覆盖，且保留草稿
  {
    await resetPage();
    const initial = clone(mod.appState.modelAdapters[0]);
    const initialHash = mod.buildModelAdapterTestRequestHash(mod.normalizeModelAdapter(initial));
    mod.appState.modelAdapterTestResults = {
      "srv-a": {
        adapterID: "srv-a",
        requestHash: initialHash,
        status: "success",
        tokensPerSecond: 77,
        firstTextTokenMS: 80,
        totalDurationMS: 300,
        outputTokens: 44,
        tokensEstimated: false,
        summaryText: "77 t/s | 首字 80 ms",
        error: "",
        rawResponse: "",
        testedAt: "2025-01-01T00:00:00Z",
      },
    };
    const mounted = mountEditor({ adapterSource: initial });
    await flushAsync();
    const input = findInputByPlaceholder(mounted.container, DISPLAY_NAME_PLACEHOLDER);
    const testGate = backend.armTestGate();
    backend.testResultFactory = (tested) => {
      mod.appState.modelAdapterTestResults = {
        ...mod.appState.modelAdapterTestResults,
        [tested.id]: {
          adapterID: tested.id,
          requestHash: mod.buildModelAdapterTestRequestHash(tested),
          status: "error",
          summaryText: "本轮上游超时",
          error: "",
          rawResponse: "",
          testedAt: "2026-01-01T00:00:00Z",
        },
      };
      throw new Error("本次调用记录结果后仍抛错");
    };
    findButtonByText(mounted.container, "保存并测试").click();
    await waitFor(() => backend.testWaiting, "本次记录结果+抛错等待测试暂停");
    setInputValue(input, "C");
    await nextTick();
    testGate.resolve();
    await waitFor(() => backend.testCalls.length >= 1, "本次记录结果+抛错已执行测试");
    await flushAsync();

    assert.equal(input.value, "C", "本次记录结果后抛错不得覆盖草稿 C");
    assert.equal(mod.appState.modelsEditorDraftDirty, true, "草稿 C 仍应为未保存");
    assert.equal(mounted.closeCount(), 0, "本次记录结果后抛错不应关闭弹窗");
    assert.ok(findNodeByTitle(mounted.container, "失败"), "应使用本次调用实际记录的 error 结果");
    assert.equal(findNodeByTitle(mounted.container, "失败 · 查看详情"), null, "已记录本次结果时不应退化成本地异常提示");
    assert.ok(!textOf(mounted.container).includes("通过"), "不得显示旧成功结果");
    mounted.unmount();
  }
} finally {
  await vite.close();
}

console.log("model editor component tests passed");