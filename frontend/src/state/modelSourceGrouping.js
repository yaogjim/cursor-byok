import { filterModelAdapters } from "./modelCatalog.js";

// 来源维度只有订阅与手填密钥三类；接入页的暂不支持来源不在此列出（D3）。
export const MODEL_SOURCES = Object.freeze([
  { id: "codex", label: "ChatGPT 订阅" },
  { id: "grok", label: "xAI 订阅" },
  { id: "static", label: "API 密钥" },
]);

const SOURCE_IDS = new Set(MODEL_SOURCES.map((source) => source.id));

function asString(value) {
  return String(value ?? "").trim();
}

// 空值与未知来源都视作 API 密钥，与 appState 的 normalizeCredentialSource 口径一致。
export function modelSourceKey(adapter = {}) {
  const source = asString(adapter?.credentialSource).toLowerCase();
  return SOURCE_IDS.has(source) ? source : "static";
}

export function groupModelsBySource(adapters = []) {
  const list = Array.isArray(adapters) ? adapters : [];
  const groups = MODEL_SOURCES.map((source) => ({ ...source, count: 0, models: [] }));
  const groupByID = new Map(groups.map((group) => [group.id, group]));
  for (const adapter of list) {
    const group = groupByID.get(modelSourceKey(adapter));
    group.models.push(adapter);
    group.count += 1;
  }
  return groups;
}

// 两轴共用：source 为 "all" 时只按厂商与搜索过滤；厂商过滤复用 modelCatalog 的实现。
export function filterModels(adapters = [], { source = "all", type = "all", query = "" } = {}) {
  const list = filterModelAdapters(adapters, { type, query });
  const normalizedSource = asString(source).toLowerCase() || "all";
  if (normalizedSource === "all") {
    return list;
  }
  return list.filter((adapter) => modelSourceKey(adapter) === normalizedSource);
}

// 仅用本地已有测试结果：组内至少一条 error 且全部模型停用才标来源不可用。
export function isModelSourceUnavailable(models = [], testResults = {}) {
  const list = Array.isArray(models) ? models : [];
  if (!list.length) {
    return false;
  }
  const results = testResults && typeof testResults === "object" ? testResults : {};
  const hasError = list.some((model) => {
    const id = asString(model?.id);
    return Boolean(id) && asString(results[id]?.status).toLowerCase() === "error";
  });
  if (!hasError) {
    return false;
  }
  return list.every((model) => model?.enabled === false);
}
