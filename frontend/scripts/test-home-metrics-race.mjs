import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

// ── R07：首页统计查询竞态 ──
// 通过真实导出入口加载 appState.js，用可控 Promise 制造乱序与同范围并发，
// 验证成功 / 失败 / finally / 附属查询都拒绝过期结果，且过期结果不产生错误提示。

const root = fileURLToPath(new URL("..", import.meta.url));
const CLIENT_API_STUB = "\0home-metrics-race/clientApi";
const WAILS_STUB = "\0home-metrics-race/wails";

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
  "  const ctrl = globalThis.__homeMetricsRace;",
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
  name: "home-metrics-race-stub",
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

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function report(range, providerCalls, extra = {}) {
  return {
    range,
    granularity: range === "24h" ? "hour" : "day",
    timezone: "UTC",
    start: "2026-12-01T00:00:00Z",
    end: "2026-12-13T00:00:00Z",
    generatedAt: "2026-12-13T00:00:00Z",
    dataVersion: `v-${providerCalls}`,
    summary: {
      providerCallsTotal: providerCalls,
      turnsTotal: providerCalls,
      requestTokensTotal: providerCalls * 10,
      promptTokensTotal: providerCalls * 5,
      cacheReadTokens: providerCalls,
      cacheWriteTokens: 0,
      cacheHitRate: 0.5,
    },
    daily: [],
    buckets: [],
    ...extra,
  };
}

const api = {
  loadUserConfig: async () => ({}),
  getHomeMetricsSummary: async () => ({}),
  getHomeMetricsReport: async () => ({}),
  resetHomeMetricsSummary: async () => {},
  getProxyState: async () => ({}),
  getLogCaptureStatus: async () => ({}),
  getModelAdapterTestResults: async () => ({}),
  setAppearanceTheme: async () => {},
};

globalThis.__homeMetricsRace = { api };
// syncHomeMetrics 使用 window.setTimeout 实施最小 loading 时长。
globalThis.window = {
  setTimeout: (...args) => setTimeout(...args),
  clearTimeout: (...args) => clearTimeout(...args),
};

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

try {
  const mod = await vite.ssrLoadModule("/src/state/appState.js");

  // ── 1. 不同范围乱序：先发后到不得覆盖后发结果 ──
  {
    const older = deferred();
    const newer = deferred();
    api.getHomeMetricsReport = (range) => (range === "24h" ? older.promise : newer.promise);

    const first = mod.syncHomeMetricsReport("24h");
    const second = mod.syncHomeMetricsReport("30d");
    assert.equal(mod.appState.homeMetricsReportLoading, true, "并发查询期间应显示加载中");

    newer.resolve(report("30d", 30));
    const secondResult = await second;
    assert.equal(secondResult.ok, true, "后发请求应成功");
    assert.equal(secondResult.stale, undefined, "后发请求不应标记过期");
    assert.equal(mod.appState.homeMetricsRange, "30d", "应保留后发请求的范围");
    assert.equal(mod.appState.homeMetrics.providerCallsTotal, 30, "应保留后发请求的汇总");
    assert.equal(mod.appState.homeMetricsReportLoading, false, "后发请求结束应关闭 loading");

    older.resolve(report("24h", 24));
    const firstResult = await first;
    assert.equal(firstResult.stale, true, "先发后到必须标记过期");
    assert.equal(firstResult.ok, true, "过期成功结果不得报告失败");
    assert.equal(mod.appState.homeMetricsRange, "30d", "过期结果不得覆盖范围");
    assert.equal(mod.appState.homeMetrics.providerCallsTotal, 30, "过期结果不得覆盖汇总");
    assert.equal(mod.appState.homeMetricsReportError, "", "过期结果不得写入错误");
    assert.equal(mod.appState.homeMetricsReportLoading, false, "过期 finally 不得改变 loading");
  }

  // ── 2. 同范围乱序：以最后一次调用为准 ──
  {
    const older = deferred();
    const newer = deferred();
    const pending = [];
    api.getHomeMetricsReport = () => {
      pending.push(older.promise, newer.promise);
      return pending[pending.length - 1];
    };
    const first = mod.syncHomeMetricsReport("24h");
    const second = mod.syncHomeMetricsReport("24h");

    newer.resolve(report("24h", 2, { dataVersion: "new" }));
    const secondResult = await second;
    assert.equal(secondResult.ok, true, "同范围后发请求应成功");
    assert.equal(mod.appState.homeMetricsReport.dataVersion, "new", "同范围应保留后发结果");

    older.resolve(report("24h", 1, { dataVersion: "old" }));
    const firstResult = await first;
    assert.equal(firstResult.stale, true, "同范围先发后到必须标记过期");
    assert.equal(mod.appState.homeMetricsReport.dataVersion, "new", "同范围过期结果不得覆盖");
    assert.equal(mod.appState.homeMetricsReportError, "", "同范围过期结果不得写入错误");
  }

  // ── 3. 过期失败：不写错误、不清除后发请求的 loading ──
  {
    const older = deferred();
    const newer = deferred();
    api.getHomeMetricsReport = (range) => (range === "24h" ? older.promise : newer.promise);
    const first = mod.syncHomeMetricsReport("24h");
    const second = mod.syncHomeMetricsReport("30d");

    older.reject(new Error("old failure"));
    const firstResult = await first;
    assert.equal(firstResult.stale, true, "过期失败必须标记过期");
    assert.equal(firstResult.ok, false, "过期失败应保留失败标记");
    assert.equal(firstResult.error, "", "过期失败不得携带错误提示");
    assert.equal(mod.appState.homeMetricsReportError, "", "过期失败不得写入错误状态");
    assert.equal(mod.appState.homeMetricsReportLoading, true, "过期 finally 不得提前关闭 loading");

    newer.resolve(report("30d", 3));
    const secondResult = await second;
    assert.equal(secondResult.ok, true, "后发请求应成功");
    assert.equal(mod.appState.homeMetricsReportLoading, false, "后发请求结束应关闭 loading");
    assert.equal(mod.appState.homeMetricsRange, "30d", "后发请求结果应生效");
  }

  // ── 4. 新请求失败：写入错误并回退为空报表 ──
  {
    const only = deferred();
    api.getHomeMetricsReport = () => only.promise;
    const pending = mod.syncHomeMetricsReport("24h");
    only.reject(new Error("fresh failure"));
    const result = await pending;
    assert.equal(result.ok, false, "新请求失败应报告失败");
    assert.equal(result.error, "fresh failure", "新请求失败应透传原因");
    assert.equal(mod.appState.homeMetricsReportError, "fresh failure", "新请求失败应写入错误状态");
    assert.equal(mod.appState.homeMetricsReport.range, "24h", "失败后应回退到请求范围");
    assert.equal(mod.appState.homeMetricsReportLoading, false, "失败 finally 应关闭 loading");
  }

  // ── 5. 汇总查询独立序号：过期成功 / 过期失败都不得生效 ──
  {
    const older = deferred();
    const newer = deferred();
    let call = 0;
    api.getHomeMetricsSummary = () => {
      call += 1;
      return call === 1 ? older.promise : newer.promise;
    };

    const first = mod.syncHomeMetrics();
    const second = mod.syncHomeMetrics();
    assert.equal(mod.appState.homeMetricsLoading, true, "汇总并发期间应显示加载中");

    newer.resolve({ providerCallsTotal: 9 });
    const secondResult = await second;
    assert.equal(secondResult.ok, true, "后发汇总应成功");
    assert.equal(mod.appState.homeMetrics.providerCallsTotal, 9, "后发汇总应生效");
    assert.equal(mod.appState.homeMetricsLoading, false, "后发汇总结束应关闭 loading");

    older.reject(new Error("stale summary"));
    const firstResult = await first;
    assert.equal(firstResult.stale, true, "过期汇总必须标记过期");
    assert.equal(firstResult.error, "", "过期汇总失败不得携带错误");
    assert.equal(mod.appState.homeMetricsError, "", "过期汇总失败不得写入错误");
    assert.equal(mod.appState.homeMetrics.providerCallsTotal, 9, "过期汇总不得覆盖结果");
  }

  // ── 6. 附属查询：活动网格与近 30 天摘要各自独立序号 ──
  {
    const activityOlder = deferred();
    const activityNewer = deferred();
    let activityCall = 0;
    api.getHomeMetricsReport = (range) => {
      if (range !== "all") {
        return Promise.resolve(report(range, 0));
      }
      activityCall += 1;
      return activityCall === 1 ? activityOlder.promise : activityNewer.promise;
    };

    const older = mod.syncHomeActivity();
    const newer = mod.syncHomeActivity();
    assert.equal(mod.appState.homeActivityLoading, true, "活动查询并发期间应显示加载中");

    activityNewer.resolve(report("all", 4, {
      daily: [{ date: "2026-12-12", providerCalls: 4 }],
    }));
    const newerResult = await newer;
    assert.equal(newerResult.ok, true, "后发活动查询应成功");
    assert.equal(mod.appState.homeActivityDaily[0].providerCalls, 4, "后发活动结果应生效");

    activityOlder.resolve(report("all", 1, {
      daily: [{ date: "2026-12-11", providerCalls: 1 }],
    }));
    const olderResult = await older;
    assert.equal(olderResult.stale, true, "过期活动查询必须标记过期");
    assert.equal(mod.appState.homeActivityDaily[0].providerCalls, 4, "过期活动结果不得覆盖");
    assert.equal(mod.appState.homeActivityError, "", "过期活动结果不得写入错误");
    assert.equal(mod.appState.homeActivityLoading, false, "活动查询结束应关闭 loading");
  }

  {
    const recent = deferred();
    api.getHomeMetricsReport = (range) => (range === "30d" ? recent.promise : Promise.resolve(report(range, 0)));
    const pending = mod.syncHomeRecentSummary();
    recent.resolve(report("30d", 6));
    const result = await pending;
    assert.equal(result.ok, true, "近 30 天摘要应成功");
    assert.equal(mod.appState.homeRecentSummary.providerCallsTotal, 6, "近 30 天摘要应写入独立状态");
    assert.equal(mod.appState.homeRecentSummaryLoading, false, "近 30 天摘要结束应关闭 loading");
  }

  // ── 7. 附属查询与主报表互不取消：独立 loading 与独立序号 ──
  {
    const main = deferred();
    const activity = deferred();
    api.getHomeMetricsReport = (range) => (range === "all" ? activity.promise : main.promise);
    const mainPending = mod.syncHomeMetricsReport("24h");
    const activityPending = mod.syncHomeActivity();

    main.resolve(report("24h", 11));
    await mainPending;
    assert.equal(mod.appState.homeMetricsReportLoading, false, "主报表结束只关闭自身 loading");
    assert.equal(mod.appState.homeActivityLoading, true, "主报表结束不得关闭活动 loading");

    activity.resolve(report("all", 12, { daily: [{ date: "2026-12-10", providerCalls: 12 }] }));
    await activityPending;
    assert.equal(mod.appState.homeActivityLoading, false, "活动查询结束应关闭自身 loading");
    assert.equal(mod.appState.homeActivityDaily[0].providerCalls, 12, "活动查询结果应生效");
  }

  // ── 8. 调用者不接受过期结果：Home.vue 必须检查 stale 且改用共享查询 ──
  {
    const homeSource = readFileSync(path.join(root, "src/views/Home.vue"), "utf8");
    assert.match(homeSource, /syncHomeActivity/, "Home.vue 应使用共享的活动查询入口");
    assert.match(homeSource, /syncHomeRecentSummary/, "Home.vue 应使用共享的近期摘要入口");
    assert.match(homeSource, /if \(result\.stale\)/, "Home.vue 刷新流程应忽略过期结果");
    assert.equal(
      (homeSource.match(/result\.stale/g) || []).length >= 3,
      true,
      "Home.vue 刷新 / 切换范围 / 重置都应忽略过期结果",
    );
    assert.match(homeSource, /appState\.homeActivityDaily/, "Home.vue 应绑定共享活动状态");
    assert.doesNotMatch(homeSource, /getHomeMetricsReport\(/, "Home.vue 不应再直接发起附属统计查询");
  }
} finally {
  await vite.close();
}

console.log("home metrics race tests passed");