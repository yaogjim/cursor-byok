export const DEFAULT_APPEARANCE_PALETTE = "nuanbai";
export const APPEARANCE_PALETTES = Object.freeze([
  { id: "xuanshi", label: "宣纸 · 朱砂", light: { paper: "#f7f3ea", accent: "#9b3c2c" }, dark: { paper: "#15120e", accent: "#d17a5f" } },
  { id: "nuanbai", label: "暖白 · 墨绿", light: { paper: "#f6f5f1", accent: "#1c6b47" }, dark: { paper: "#131511", accent: "#5fb98d" } },
  { id: "lengbai", label: "冷白 · 松针", light: { paper: "#f5f6f3", accent: "#2f5d46" }, dark: { paper: "#0f1413", accent: "#63b394" } },
  { id: "zhongxing", label: "中性 · 靛蓝", light: { paper: "#f4f4f1", accent: "#28527a" }, dark: { paper: "#101315", accent: "#6f9fd0" } },
]);

export function normalizePalette(value) {
  const palette = asString(value).toLowerCase();
  return APPEARANCE_PALETTES.some((item) => item.id === palette) ? palette : DEFAULT_APPEARANCE_PALETTE;
}

export function resolveEffectivePalette(value) {
  return normalizePalette(value);
}

const SUPPORTED_THEMES = new Set(["light", "dark", "system"]);
const SUPPORTED_OBSERVABILITY_MODES = new Set(["off", "basic", "full"]);

export const DEFAULT_OBSERVABILITY_CONFIG = Object.freeze({
  mode: "basic",
  retentionDays: 7,
  maxDiskMB: 1024,
});

export const OBSERVABILITY_LIMITS = Object.freeze({
  retentionDays: Object.freeze({ min: 1, max: 90 }),
  maxDiskMB: Object.freeze({ min: 64, max: 10240 }),
});

export const DEFAULT_CLIENT_PREFERENCES = Object.freeze({
  appearance: { theme: "light", palette: DEFAULT_APPEARANCE_PALETTE },
  advertising: { enabled: false },
  updates: { checkOnStartup: true },
});

export const DEFAULT_SUBAGENT_RESCHEDULE = Object.freeze({
  enabled: false,
});

export function normalizeSubagentRescheduleConfig(_source) {
  // Runtime relaunch 尚无稳定 typed failure 关联。前端投影固定关闭，
  // 避免加载或保存未来兼容字段时误启用当前未接线能力。
  return {
    enabled: DEFAULT_SUBAGENT_RESCHEDULE.enabled,
  };
}

export function buildSubagentRescheduleConfigFromState(_source = {}) {
  return {
    enabled: DEFAULT_SUBAGENT_RESCHEDULE.enabled,
  };
}

export const DEFAULT_PROVIDER_FALLBACK = Object.freeze({
  enabled: false,
  primaryChannelID: "",
  candidateChannelIDs: Object.freeze([]),
  maxHttpAttempts: 5,
  maxWaitSeconds: 8,
  maxAttemptsPerChannel: 2,
  connectTimeoutSeconds: 30,
  firstEventTimeoutSeconds: 600,
  streamIdleTimeoutSeconds: 240,
  callTimeoutSeconds: 7200,
});

export const MAX_PROVIDER_FALLBACK_CANDIDATES = 4;

export const PROVIDER_FALLBACK_LIMITS = Object.freeze({
  maxHttpAttempts: Object.freeze({ min: 2, max: 9 }),
  maxWaitSeconds: Object.freeze({ min: 1, max: 30 }),
  maxAttemptsPerChannel: Object.freeze({ min: 1, max: 3 }),
  connectTimeoutSeconds: Object.freeze({ min: 5, max: 120 }),
  firstEventTimeoutSeconds: Object.freeze({ min: 60, max: 1800 }),
  streamIdleTimeoutSeconds: Object.freeze({ min: 30, max: 900 }),
  callTimeoutSeconds: Object.freeze({ min: 900, max: 21600 }),
});

const PROVIDER_FALLBACK_BUDGET_FIELDS = Object.freeze([
  Object.freeze(["maxHttpAttempts", "max_http_attempts"]),
  Object.freeze(["maxWaitSeconds", "max_wait_seconds"]),
  Object.freeze(["maxAttemptsPerChannel", "max_attempts_per_channel"]),
  Object.freeze(["connectTimeoutSeconds", "connect_timeout_seconds"]),
  Object.freeze(["firstEventTimeoutSeconds", "first_event_timeout_seconds"]),
  Object.freeze(["streamIdleTimeoutSeconds", "stream_idle_timeout_seconds"]),
  Object.freeze(["callTimeoutSeconds", "call_timeout_seconds"]),
]);

const PROVIDER_FALLBACK_BUDGET_FIELD_ERRORS = Object.freeze({
  maxHttpAttempts: "全链最大 HTTP 尝试次数必须为 2–9 的整数",
  maxWaitSeconds: "全链最大退避等待秒数必须为 1–30 的整数",
  maxAttemptsPerChannel: "单渠道最大尝试次数必须为 1–3 的整数",
  connectTimeoutSeconds: "建连超时秒数必须为 5–120 的整数",
  firstEventTimeoutSeconds: "首事件超时秒数必须为 60–1800 的整数",
  streamIdleTimeoutSeconds: "流空闲超时秒数必须为 30–900 的整数",
  callTimeoutSeconds: "整次调用超时秒数必须为 900–21600 的整数",
});

const OPENAI_ENDPOINT_RESPONSES = "/v1/responses";
const OPENAI_ENDPOINT_CHAT_COMPLETIONS = "/v1/chat/completions";
const OPENAI_ENDPOINT_CUSTOM = "/custom";

export const DEFAULT_MAX_CONCURRENT_REQUESTS = 0;

export const MAX_CONCURRENT_REQUESTS_LIMITS = Object.freeze({
  min: 1,
  max: 16,
});

export const LOGICAL_ROUTING_RUNTIME_VERIFY_HINT = "已保存。逻辑路由 alias 自身不会调用虚拟 endpoint，整条 fallback 链需通过实际运行验证。";

function asString(value) {
  if (typeof value === "string") {
    return value.trim();
  }
  if (typeof value === "number" || typeof value === "boolean") {
    return String(value);
  }
  return "";
}

function asBoolean(value) {
  if (typeof value === "boolean") {
    return value;
  }
  if (typeof value === "number") {
    return value !== 0;
  }
  return ["true", "1", "yes"].includes(asString(value).toLowerCase());
}

export function normalizeTheme(value) {
  const theme = asString(value).toLowerCase();
  return SUPPORTED_THEMES.has(theme) ? theme : DEFAULT_CLIENT_PREFERENCES.appearance.theme;
}

export function resolveEffectiveTheme(value, prefersDark = false) {
  const theme = normalizeTheme(value);
  if (theme === "dark") {
    return "dark";
  }
  if (theme === "system") {
    return prefersDark ? "dark" : "light";
  }
  return "light";
}

function boundedInteger(value, fallback, { min, max }) {
  const parsed = Number(asString(value));
  if (!Number.isInteger(parsed) || parsed <= 0) {
    return fallback;
  }
  return Math.min(max, Math.max(min, parsed));
}

function parseBudgetNumber(value) {
  if (value === null || value === undefined) {
    return 0;
  }
  if (typeof value === "number") {
    return Number.isFinite(value) ? value : Number.NaN;
  }
  const text = String(value).trim();
  if (!text) {
    return 0;
  }
  const parsed = Number(text);
  return Number.isFinite(parsed) ? parsed : Number.NaN;
}

function defaultBudget(value, fallback) {
  return value === 0 ? fallback : value;
}

function openAIEndpointShape(endpoint) {
  const lower = asString(endpoint).toLowerCase();
  if (lower.endsWith("/responses")) {
    return "responses";
  }
  return "chat/completions";
}

function resolveOpenAIEndpoint(baseURL, endpoint) {
  const base = asString(baseURL).toLowerCase().replace(/\/+$/, "");
  if (base.endsWith("/responses")) {
    return OPENAI_ENDPOINT_RESPONSES;
  }
  if (base.endsWith("/chat/completions")) {
    return OPENAI_ENDPOINT_CHAT_COMPLETIONS;
  }
  const normalized = asString(endpoint).toLowerCase();
  if (!normalized) {
    return OPENAI_ENDPOINT_CHAT_COMPLETIONS;
  }
  if (
    normalized === OPENAI_ENDPOINT_RESPONSES
    || normalized === OPENAI_ENDPOINT_CHAT_COMPLETIONS
    || normalized === OPENAI_ENDPOINT_CUSTOM
  ) {
    return normalized;
  }
  return "";
}

// channelEndpointFamily 与后端 fallback 兼容性判定对齐：Anthropic 固定 messages，
// OpenAI 按 /responses 与 chat/completions 分成两个协议家族。
export function channelEndpointFamily(adapter) {
  const type = asString(adapter?.type).toLowerCase();
  if (type === "anthropic") {
    return "anthropic:messages";
  }
  const shape = openAIEndpointShape(resolveOpenAIEndpoint(adapter?.baseURL, adapter?.openAIEndpoint));
  return `openai:${shape || "chat/completions"}`;
}

export function isFallbackChannelCompatible(from, to) {
  const fromType = asString(from?.type).toLowerCase();
  const toType = asString(to?.type).toLowerCase();
  if (!fromType || !toType || fromType !== toType) {
    return false;
  }
  return channelEndpointFamily(from) === channelEndpointFamily(to);
}

export function normalizeObservabilityConfig(source, legacyLog = false) {
  const hasObservability = Boolean(source && typeof source === "object" && !Array.isArray(source));
  const raw = hasObservability ? source : {};
  const requestedMode = asString(raw.mode).toLowerCase();
  const mode = SUPPORTED_OBSERVABILITY_MODES.has(requestedMode)
    ? requestedMode
    : (!hasObservability && legacyLog !== undefined
      ? (asBoolean(legacyLog) ? "full" : "off")
      : DEFAULT_OBSERVABILITY_CONFIG.mode);
  return {
    mode,
    retentionDays: boundedInteger(
      raw.retentionDays,
      DEFAULT_OBSERVABILITY_CONFIG.retentionDays,
      OBSERVABILITY_LIMITS.retentionDays,
    ),
    maxDiskMB: boundedInteger(
      raw.maxDiskMB,
      DEFAULT_OBSERVABILITY_CONFIG.maxDiskMB,
      OBSERVABILITY_LIMITS.maxDiskMB,
    ),
  };
}

export function buildObservabilityConfigFromState(source = {}) {
  const raw = source && typeof source === "object" ? source : {};
  return normalizeObservabilityConfig({
    mode: raw.observabilityMode,
    retentionDays: raw.observabilityRetentionDays,
    maxDiskMB: raw.observabilityMaxDiskMB,
  });
}

export function normalizeClientPreferences(source = {}) {
  const raw = source && typeof source === "object" ? source : {};
  const appearance = raw.appearance && typeof raw.appearance === "object" ? raw.appearance : {};
  const advertising = raw.advertising && typeof raw.advertising === "object" ? raw.advertising : {};
  const updates = raw.updates && typeof raw.updates === "object" ? raw.updates : {};
  return {
    appearance: {
      theme: normalizeTheme(appearance.theme),
      palette: normalizePalette(appearance.palette),
    },
    advertising: {
      enabled: asBoolean(advertising.enabled),
    },
    updates: {
      checkOnStartup: updates.checkOnStartup === undefined || updates.checkOnStartup === null
        ? DEFAULT_CLIENT_PREFERENCES.updates.checkOnStartup
        : asBoolean(updates.checkOnStartup),
    },
  };
}

export function buildClientPreferencesFromState(source = {}) {
  const raw = source && typeof source === "object" ? source : {};
  return normalizeClientPreferences({
    appearance: { theme: raw.appearanceTheme, palette: raw.appearancePalette },
    advertising: { enabled: raw.advertisingEnabled },
    updates: { checkOnStartup: raw.updateCheckOnStartup },
  });
}

// normalizeProviderFallback 归一化单条 providerFallback 配置（纯函数，无副作用）。
// 缺失/0 预算归一化为默认值；非零越界原样保留供校验报错，禁止静默 clamp。
// 禁用时保留引用和预算字段，但不参与运行。
export function normalizeProviderFallback(source) {
  const raw = source && typeof source === "object" && !Array.isArray(source) ? source : {};
  const candidateSource = Array.isArray(raw.candidateChannelIDs)
    ? raw.candidateChannelIDs
    : (Array.isArray(raw.candidate_channel_ids) ? raw.candidate_channel_ids : []);
  const normalized = {
    enabled: asBoolean(raw.enabled),
    primaryChannelID: asString(raw.primaryChannelID ?? raw.primary_channel_id ?? ""),
    candidateChannelIDs: candidateSource.map((id) => asString(id)).filter(Boolean),
  };
  for (const [camel, snake] of PROVIDER_FALLBACK_BUDGET_FIELDS) {
    normalized[camel] = defaultBudget(
      parseBudgetNumber(raw[camel] ?? raw[snake]),
      DEFAULT_PROVIDER_FALLBACK[camel],
    );
  }
  return normalized;
}

function providerFallbackBudgetOutOfRange(field, value) {
  const limits = PROVIDER_FALLBACK_LIMITS[field];
  if (!limits) {
    return false;
  }
  return !Number.isInteger(value) || value < limits.min || value > limits.max;
}

export function validateProviderFallbackBudget(source, prefix = "模型") {
  const fb = source && typeof source === "object" ? source : {};
  for (const [field] of PROVIDER_FALLBACK_BUDGET_FIELDS) {
    if (providerFallbackBudgetOutOfRange(field, fb[field])) {
      return `${prefix} 的${PROVIDER_FALLBACK_BUDGET_FIELD_ERRORS[field]}`;
    }
  }
  return "";
}

export function validateProviderFallbackAdapters(source, { allAdapters } = {}) {
  const adapters = Array.isArray(source) ? source : [];
  const refAdapters = Array.isArray(allAdapters) ? allAdapters : adapters;
  const adapterByID = new Map(
    refAdapters.map((item) => [asString(item?.id), item]).filter(([id]) => Boolean(id)),
  );
  const adapterIDSet = new Set(adapterByID.keys());

  for (const [index, adapter] of adapters.entries()) {
    const prefix = `模型 ${index + 1}`;
    const fb = normalizeProviderFallback(adapter?.providerFallback);
    const budgetError = validateProviderFallbackBudget(fb, prefix);
    if (budgetError) {
      return budgetError;
    }
    if (!fb.enabled) {
      continue;
    }
    if (!fb.primaryChannelID) {
      return `${prefix} 的 Fallback 主渠道 ID 不能为空`;
    }
    if (!adapterIDSet.has(fb.primaryChannelID)) {
      return `${prefix} 的 Fallback 主渠道 ID "${fb.primaryChannelID}" 引用了不存在的渠道`;
    }
    if (fb.primaryChannelID === asString(adapter?.id)) {
      return `${prefix} 的 Fallback 主渠道 ID 不能与当前渠道相同`;
    }
    if (isLogicalRoutingAdapter(adapterByID.get(fb.primaryChannelID))) {
      return `${prefix} 的 Fallback 主渠道必须是未启用 Fallback 的物理渠道`;
    }
    if (!isFallbackChannelCompatible(adapter, adapterByID.get(fb.primaryChannelID))) {
      return `${prefix} 的 Fallback 主渠道必须与当前模型使用相同的适配器类型和协议端点`;
    }
    if (!fb.candidateChannelIDs.length || fb.candidateChannelIDs.length > MAX_PROVIDER_FALLBACK_CANDIDATES) {
      return `${prefix} 的 Fallback 候选渠道数量必须为 1–${MAX_PROVIDER_FALLBACK_CANDIDATES} 个`;
    }
    const seenInChain = new Set([fb.primaryChannelID, asString(adapter?.id)].filter(Boolean));
    for (const cid of fb.candidateChannelIDs) {
      if (!cid) {
        return `${prefix} 的 Fallback 候选渠道 ID 不能为空`;
      }
      if (!adapterIDSet.has(cid)) {
        return `${prefix} 的 Fallback 候选渠道 ID "${cid}" 引用了不存在的渠道`;
      }
      if (seenInChain.has(cid)) {
        return `${prefix} 的 Fallback 候选渠道包含重复或自引用 ID "${cid}"`;
      }
      if (isLogicalRoutingAdapter(adapterByID.get(cid))) {
        return `${prefix} 的 Fallback 候选渠道必须是未启用 Fallback 的物理渠道`;
      }
      if (!isFallbackChannelCompatible(adapter, adapterByID.get(cid))) {
        return `${prefix} 的 Fallback 候选渠道必须与当前模型使用相同的适配器类型和协议端点`;
      }
      seenInChain.add(cid);
    }
  }
  return "";
}

export function prepareModelAdaptersForPersist(source, validate = validateProviderFallbackAdapters) {
  const adaptersWithIds = (Array.isArray(source) ? source : []).map((adapter) => (
    adapter && typeof adapter === "object" ? { ...adapter } : {}
  ));
  const error = typeof validate === "function" ? (validate(adaptersWithIds) || "") : "";
  if (error) {
    return {
      ok: false,
      error,
      adaptersWithIds,
      payloadAdapters: null,
    };
  }
  return {
    ok: true,
    error: "",
    adaptersWithIds,
    // The backend uses the last persisted id as an identity hint while
    // recomputing derived channel IDs. New adapters keep an empty id.
    payloadAdapters: adaptersWithIds,
  };
}

export function isLogicalRoutingAdapter(source) {
  return Boolean(normalizeProviderFallback(source?.providerFallback).enabled);
}

export function shouldTestModelAdapterEndpoint(source) {
  return !isLogicalRoutingAdapter(source);
}

export function selectAdaptersForEndpointTest(source) {
  const adapters = Array.isArray(source) ? source : [];
  const toTest = [];
  const skippedLogical = [];
  for (const adapter of adapters) {
    if (shouldTestModelAdapterEndpoint(adapter)) {
      toTest.push(adapter);
    } else {
      skippedLogical.push(adapter);
    }
  }
  return { toTest, skippedLogical };
}

export function formatFallbackBudgetInput(value) {
  if (value === 0 || value === undefined || value === null || value === "") {
    return "";
  }
  if (typeof value === "number" && !Number.isFinite(value)) {
    return "";
  }
  const text = String(value);
  return text === "NaN" ? "" : text;
}

export function parseFallbackBudgetInput(value) {
  const text = String(value ?? "").trim();
  if (!text) {
    return 0;
  }
  if (!/^-?\d+$/.test(text)) {
    return text;
  }
  return Number(text);
}

export function providerFallbackBudgetFieldError(field, value) {
  if (value === null || value === undefined || value === "" || value === 0) {
    return "";
  }
  const parsed = parseBudgetNumber(value);
  if (!PROVIDER_FALLBACK_LIMITS[field]) {
    return "";
  }
  if (providerFallbackBudgetOutOfRange(field, parsed)) {
    return PROVIDER_FALLBACK_BUDGET_FIELD_ERRORS[field];
  }
  return "";
}

export function normalizeMaxConcurrentRequests(value) {
  return parseBudgetNumber(value);
}

export function validateMaxConcurrentRequests(value, prefix = "模型") {
  const parsed = parseBudgetNumber(value);
  if (parsed === 0) {
    return "";
  }
  if (
    !Number.isInteger(parsed)
    || parsed < MAX_CONCURRENT_REQUESTS_LIMITS.min
    || parsed > MAX_CONCURRENT_REQUESTS_LIMITS.max
  ) {
    return `${prefix} 的上游并发上限必须为 0（不限制）或 1–16 的整数`;
  }
  return "";
}

export function maxConcurrentRequestsFieldError(value) {
  if (value === null || value === undefined || value === "" || value === 0) {
    return "";
  }
  const parsed = parseBudgetNumber(value);
  if (
    !Number.isInteger(parsed)
    || parsed < MAX_CONCURRENT_REQUESTS_LIMITS.min
    || parsed > MAX_CONCURRENT_REQUESTS_LIMITS.max
  ) {
    return "上游并发上限必须为 0（不限制）或 1–16 的整数";
  }
  return "";
}

function normalizeCapacityBaseURL(value) {
  const raw = asString(value);
  try {
    const parsed = new URL(raw);
    if (!["http:", "https:"].includes(parsed.protocol.toLowerCase()) || !parsed.host) {
      return raw.replace(/\/+$/, "");
    }
    const schemeEnd = raw.indexOf("://");
    const rest = raw.slice(schemeEnd + 3);
    const authorityEnd = rest.search(/[/?#]/);
    const authority = authorityEnd < 0 ? rest : rest.slice(0, authorityEnd);
    const suffix = authorityEnd < 0 ? "" : rest.slice(authorityEnd);
    const at = authority.lastIndexOf("@");
    const userInfo = at < 0 ? "" : authority.slice(0, at + 1);
    const host = (at < 0 ? authority : authority.slice(at + 1)).toLowerCase();
    return `${raw.slice(0, schemeEnd).toLowerCase()}://${userInfo}${host}${suffix}`.replace(/\/+$/, "");
  } catch {
    return raw.replace(/\/+$/, "");
  }
}

function upstreamCapacityGroupIdentity(adapter) {
  return [
    asString(adapter?.type).toLowerCase(),
    normalizeCapacityBaseURL(adapter?.baseURL),
    asString(adapter?.apiKey),
  ].join("\n");
}

function mergeAdaptersForCapacityValidation(source, allAdapters) {
  const adapters = Array.isArray(source) ? source : [];
  const refs = Array.isArray(allAdapters) ? allAdapters : [];
  if (!refs.length) {
    return adapters;
  }
  const merged = new Map();
  refs.forEach((item, index) => {
    merged.set(asString(item?.id) || `#ref${index}`, item);
  });
  adapters.forEach((item, index) => {
    const id = asString(item?.id);
    merged.set(id || `#src${index}`, item);
  });
  return [...merged.values()];
}

export function validateUpstreamCapacityAdapters(source, { allAdapters } = {}) {
  const adapters = Array.isArray(source) ? source : [];
  for (const [index, adapter] of adapters.entries()) {
    const prefix = `模型 ${index + 1}`;
    const rangeError = validateMaxConcurrentRequests(adapter?.maxConcurrentRequests, prefix);
    if (rangeError) {
      return rangeError;
    }
    if (isLogicalRoutingAdapter(adapter) && parseBudgetNumber(adapter?.maxConcurrentRequests) !== 0) {
      return `${prefix} 是逻辑路由 alias，上游并发上限必须为 0`;
    }
  }
  const groups = new Map();
  for (const adapter of mergeAdaptersForCapacityValidation(adapters, allAdapters)) {
    if (isLogicalRoutingAdapter(adapter)) {
      continue;
    }
    const key = upstreamCapacityGroupIdentity(adapter);
    const limit = parseBudgetNumber(adapter?.maxConcurrentRequests);
    if (!groups.has(key)) {
      groups.set(key, limit);
      continue;
    }
    if (groups.get(key) !== limit) {
      return "同一接口地址和 API Key 的物理渠道必须使用相同的上游并发上限";
    }
  }
  return "";
}

export const DEFAULT_GATEWAY_LISTEN_ADDR = "127.0.0.1:18091";
export const MAX_GATEWAY_PUBLIC_MODEL_ID_LENGTH = 128;

export const DEFAULT_GATEWAY_CONFIG = Object.freeze({
  enabled: false,
  listenAddr: DEFAULT_GATEWAY_LISTEN_ADDR,
  tokenConfigured: false,
  publicModels: Object.freeze([]),
});

export function normalizeModelAdapterEnabled(value) {
  if (value === undefined || value === null || value === "") {
    return true;
  }
  return asBoolean(value);
}

export function isModelAdapterEnabled(source) {
  return normalizeModelAdapterEnabled(source?.enabled);
}

export function isGatewayPublicModelPublished(source) {
  if (!source || typeof source !== "object" || Array.isArray(source)) {
    return true;
  }
  if (
    !Object.prototype.hasOwnProperty.call(source, "published")
    || source.published === undefined
    || source.published === null
    || source.published === ""
  ) {
    return true;
  }
  return asBoolean(source.published);
}

export function normalizeGatewayPublicModelID(value) {
  return asString(value);
}

export function defaultGatewayPublicModelName(adapter) {
  return truncatePublicModelID(asString(adapter?.displayName));
}

export function utf8ByteLength(value) {
  return new TextEncoder().encode(String(value ?? "")).length;
}

export function truncatePublicModelID(value, max = MAX_GATEWAY_PUBLIC_MODEL_ID_LENGTH) {
  const text = asString(value);
  if (max <= 0) {
    return "";
  }
  if (utf8ByteLength(text) <= max) {
    return text;
  }
  let truncated = text;
  while (truncated && utf8ByteLength(truncated) > max) {
    truncated = truncated.slice(0, -1);
  }
  return truncated;
}

export function stableGatewayPublicModelSuffix(adapterID, width = 4) {
  const id = asString(adapterID);
  if (!id) {
    return "id";
  }
  const size = Math.max(1, Math.min(width, id.length));
  return id.slice(0, size);
}

function joinPublicModelID(base, suffix) {
  const extra = asString(suffix);
  if (!extra) {
    return truncatePublicModelID(base);
  }
  const sep = "-";
  const room = MAX_GATEWAY_PUBLIC_MODEL_ID_LENGTH - utf8ByteLength(sep) - utf8ByteLength(extra);
  if (room < 0) {
    return truncatePublicModelID(extra);
  }
  return `${truncatePublicModelID(base, room)}${sep}${extra}`;
}

export function uniqueSuffixedPublicModelID(base, adapterID, used) {
  const id = asString(adapterID);
  const taken = used instanceof Set ? used : new Set();
  let start = 4;
  if (id.length > 0 && id.length < start) {
    start = id.length;
  }
  for (let width = start; width <= id.length; width += 1) {
    const candidate = joinPublicModelID(base, id.slice(0, width));
    if (!candidate || taken.has(candidate)) {
      continue;
    }
    taken.add(candidate);
    return candidate;
  }
  for (let n = 2; n < 1000; n += 1) {
    const candidate = joinPublicModelID(base, `${id}-${n}`);
    if (!candidate || taken.has(candidate)) {
      continue;
    }
    taken.add(candidate);
    return candidate;
  }
  const fallback = joinPublicModelID(base, id);
  taken.add(fallback);
  return fallback;
}

export function normalizeGatewayPublicModel(source) {
  const raw = source && typeof source === "object" && !Array.isArray(source) ? source : {};
  const item = {
    id: normalizeGatewayPublicModelID(raw.id),
    targetAdapterID: asString(raw.targetAdapterID),
  };
  if (!isGatewayPublicModelPublished(raw)) {
    item.published = false;
  }
  return item;
}

export function normalizeGatewayConfig(source) {
  const raw = source && typeof source === "object" && !Array.isArray(source) ? source : {};
  const models = Array.isArray(raw.publicModels) ? raw.publicModels : [];
  const publicModels = [];
  const seenIDs = new Set();
  const seenUnpublishedTargets = new Set();
  for (const item of models) {
    const normalized = normalizeGatewayPublicModel(item);
    if (!normalized.targetAdapterID) {
      continue;
    }
    if (!isGatewayPublicModelPublished(normalized)) {
      if (seenUnpublishedTargets.has(normalized.targetAdapterID)) {
        continue;
      }
      seenUnpublishedTargets.add(normalized.targetAdapterID);
      publicModels.push(normalized);
      continue;
    }
    if (!normalized.id || seenIDs.has(normalized.id)) {
      continue;
    }
    seenIDs.add(normalized.id);
    publicModels.push({
      id: normalized.id,
      targetAdapterID: normalized.targetAdapterID,
    });
  }
  return {
    enabled: asBoolean(raw.enabled),
    listenAddr: asString(raw.listenAddr) || DEFAULT_GATEWAY_LISTEN_ADDR,
    tokenConfigured: asBoolean(raw.tokenConfigured),
    publicModels,
  };
}

export function gatewayPublicModelInvalid(model, _adapters) {
  const normalized = normalizeGatewayPublicModel(model);
  if (!normalized.targetAdapterID) {
    return true;
  }
  if (utf8ByteLength(normalized.id) > MAX_GATEWAY_PUBLIC_MODEL_ID_LENGTH) {
    return true;
  }
  if (isGatewayPublicModelPublished(normalized) && !normalized.id) {
    return true;
  }
  return false;
}

export function listGatewayPublicModelRows(adapters, publicModels) {
  const enabled = (Array.isArray(adapters) ? adapters : []).filter((adapter) => (
    isModelAdapterEnabled(adapter) && asString(adapter?.id)
  ));
  const overrides = (Array.isArray(publicModels) ? publicModels : []).map((item) => (
    normalizeGatewayPublicModel(item)
  ));
  const overrideByTarget = new Map();
  for (const item of overrides) {
    if (!item.targetAdapterID || overrideByTarget.has(item.targetAdapterID)) {
      continue;
    }
    overrideByTarget.set(item.targetAdapterID, item);
  }

  const customIDs = new Set();
  for (const item of overrides) {
    if (!isGatewayPublicModelPublished(item) || !item.id) {
      continue;
    }
    customIDs.add(item.id);
  }

  const rows = enabled.map((adapter) => {
    const adapterID = asString(adapter.id);
    const override = overrideByTarget.get(adapterID);
    const unpublished = Boolean(override) && !isGatewayPublicModelPublished(override);
    const defaultName = defaultGatewayPublicModelName(adapter);
    const storedID = override ? normalizeGatewayPublicModelID(override.id) : "";
    return {
      adapterID,
      displayName: asString(adapter.displayName),
      published: !unpublished,
      publicID: storedID || defaultName,
      effectiveID: "",
      hasCustom: Boolean(override) && !unpublished && Boolean(storedID),
    };
  });

  const defaultNameCounts = new Map();
  for (const row of rows) {
    if (!row.published || row.hasCustom) {
      continue;
    }
    const name = defaultGatewayPublicModelName({ displayName: row.displayName });
    if (!name) {
      continue;
    }
    defaultNameCounts.set(name, (defaultNameCounts.get(name) || 0) + 1);
  }

  const used = new Set(customIDs);
  for (const row of rows) {
    if (!row.published || row.hasCustom) {
      continue;
    }
    const name = defaultGatewayPublicModelName({ displayName: row.displayName });
    if (name && defaultNameCounts.get(name) === 1 && !customIDs.has(name)) {
      used.add(name);
    }
  }
  for (const row of rows) {
    if (!row.published) {
      row.effectiveID = "";
      continue;
    }
    if (row.hasCustom) {
      row.effectiveID = normalizeGatewayPublicModelID(row.publicID);
      continue;
    }
    const defaultName = defaultGatewayPublicModelName({ displayName: row.displayName });
    const conflictsDefault = (defaultNameCounts.get(defaultName) || 0) > 1;
    const conflictsCustom = Boolean(defaultName) && customIDs.has(defaultName);
    if (defaultName && (conflictsDefault || conflictsCustom)) {
      row.effectiveID = uniqueSuffixedPublicModelID(defaultName, row.adapterID, used);
      continue;
    }
    row.effectiveID = defaultName;
    if (defaultName) {
      used.add(defaultName);
    }
  }

  return rows;
}

function overrideFromPublicModelRow(row, existing) {
  const adapterID = asString(row?.adapterID);
  if (!adapterID) {
    return null;
  }
  const published = row?.published !== false;
  const publicID = normalizeGatewayPublicModelID(row?.publicID);
  const defaultName = defaultGatewayPublicModelName({ displayName: row?.displayName });
  const existingID = existing ? normalizeGatewayPublicModelID(existing.id) : "";
  if (!published) {
    return {
      id: existing ? existingID : "",
      targetAdapterID: adapterID,
      published: false,
    };
  }
  if (publicID && publicID !== defaultName) {
    return {
      id: publicID,
      targetAdapterID: adapterID,
    };
  }
  if (existingID && publicID === existingID) {
    return {
      id: existingID,
      targetAdapterID: adapterID,
    };
  }
  return null;
}

export function buildGatewayPublicModelOverrides(adapters, publicModels, rows) {
  const existing = (Array.isArray(publicModels) ? publicModels : [])
    .map((item) => normalizeGatewayPublicModel(item))
    .filter((item) => item.targetAdapterID);
  const rowList = Array.isArray(rows) ? rows : [];
  const rowByAdapter = new Map(rowList.map((row) => [asString(row.adapterID), row]));
  const handled = new Set();
  const output = [];

  for (const item of existing) {
    const row = rowByAdapter.get(item.targetAdapterID);
    if (row && !handled.has(item.targetAdapterID)) {
      handled.add(item.targetAdapterID);
      const next = overrideFromPublicModelRow(row, item);
      if (next) {
        output.push(next);
      }
      continue;
    }
    if (row && handled.has(item.targetAdapterID)) {
      if (row.published === false) {
        output.push({
          id: normalizeGatewayPublicModelID(item.id),
          targetAdapterID: item.targetAdapterID,
          published: false,
        });
      } else {
        output.push(item);
      }
      continue;
    }
    output.push(item);
  }

  for (const row of rowList) {
    const adapterID = asString(row.adapterID);
    if (!adapterID || handled.has(adapterID)) {
      continue;
    }
    handled.add(adapterID);
    const next = overrideFromPublicModelRow(row, null);
    if (next) {
      output.push(next);
    }
  }

  return output;
}

export function collapseGatewayPublicModelsForPersist(adapters, publicModels) {
  return buildGatewayPublicModelOverrides(
    adapters,
    publicModels,
    listGatewayPublicModelRows(adapters, publicModels),
  );
}

export function countPublishedGatewayModels(adapters, publicModels) {
  return listGatewayPublicModelRows(adapters, publicModels).filter((row) => row.published).length;
}

export const DEFAULT_OUTBOUND_PROXY = Object.freeze({
  enabled: false,
  url: "",
});

export function normalizeOutboundProxy(source) {
  const raw = source && typeof source === "object" && !Array.isArray(source) ? source : {};
  return {
    enabled: asBoolean(raw.enabled),
    url: asString(raw.url),
  };
}

export function validateOutboundProxy(source, prefix = "自定义代理") {
  const proxy = normalizeOutboundProxy(source);
  if (!proxy.enabled) {
    return "";
  }
  if (!proxy.url) {
    return `${prefix} URL 不能为空`;
  }
  let parsed;
  try {
    parsed = new URL(proxy.url);
  } catch (_error) {
    return `${prefix} URL 无效`;
  }
  const protocol = asString(parsed.protocol).toLowerCase();
  if (protocol !== "http:" && protocol !== "https:" && protocol !== "socks5:") {
    return `${prefix} URL 仅支持 http、https 或 socks5`;
  }
  if (!parsed.host) {
    return `${prefix} URL 无效`;
  }
  return "";
}

export function resolveEffectiveOutboundProxy(modelProxy, savedGlobalProxy) {
  const model = normalizeOutboundProxy(modelProxy);
  if (model.enabled) {
    return {
      enabled: true,
      url: model.url,
    };
  }
  const savedGlobal = normalizeOutboundProxy(savedGlobalProxy);
  if (savedGlobal.enabled) {
    return {
      enabled: true,
      url: savedGlobal.url,
    };
  }
  return {
    enabled: false,
    url: "",
  };
}

export function outboundProxyHashFields(modelProxy, savedGlobalProxy) {
  const effective = resolveEffectiveOutboundProxy(modelProxy, savedGlobalProxy);
  return [
    effective.enabled ? "true" : "false",
    effective.enabled ? effective.url : "",
  ];
}

export function describeOutboundProxyInheritance(modelProxy, savedGlobalProxy) {
  const model = normalizeOutboundProxy(modelProxy);
  if (model.enabled) {
    return "当前使用模型自定义代理";
  }
  if (normalizeOutboundProxy(savedGlobalProxy).enabled) {
    return "当前继承已保存的全局自定义代理";
  }
  return "当前继承环境变量/系统代理或直连";
}

function rewriteImportedChannelID(id, idMap) {
  const key = asString(id);
  if (!key) {
    return asString(id);
  }
  return idMap.has(key) ? idMap.get(key) : key;
}

function rememberImportedChannelID(incomingID, assignedID, idMap) {
  const from = asString(incomingID);
  const to = asString(assignedID);
  if (!from || !to) {
    return;
  }
  idMap.set(from, to);
}

function remapImportedProviderFallback(source, idMap) {
  const fb = normalizeProviderFallback(source);
  return {
    ...fb,
    primaryChannelID: rewriteImportedChannelID(fb.primaryChannelID, idMap),
    candidateChannelIDs: fb.candidateChannelIDs.map((id) => rewriteImportedChannelID(id, idMap)),
  };
}

function assignImportedAdapter(currentAdapter, incoming, idMap) {
  const assignedID = asString(currentAdapter.id);
  rememberImportedChannelID(incoming.id, assignedID, idMap);
  return {
    ...incoming,
    id: assignedID,
    sort: currentAdapter.sort,
  };
}

export function mergeImportedModelAdapters(currentAdapters, importedAdapters, { identityKey } = {}) {
  if (typeof identityKey !== "function") {
    return {
      ok: false,
      error: "导入失败：缺少渠道身份计算",
      adapters: [],
      added: 0,
      updated: 0,
    };
  }

  const current = (Array.isArray(currentAdapters) ? currentAdapters : []).map((item) => (
    item && typeof item === "object" ? { ...item } : {}
  ));
  const imported = Array.isArray(importedAdapters) ? importedAdapters : [];
  const identityToIndexes = new Map();
  const nameToIndexes = new Map();

  current.forEach((adapter, index) => {
    const key = identityKey(adapter);
    identityToIndexes.set(key, [...(identityToIndexes.get(key) || []), index]);
    const name = asString(adapter?.displayName);
    if (!name) {
      return;
    }
    nameToIndexes.set(name, [...(nameToIndexes.get(name) || []), index]);
  });

  const used = new Set();
  const idMap = new Map();
  let updated = 0;
  const appended = [];

  for (const raw of imported) {
    const incoming = raw && typeof raw === "object" ? { ...raw } : {};
    const identityHits = identityToIndexes.get(identityKey(incoming)) || [];
    if (identityHits.length > 1) {
      return {
        ok: false,
        error: "导入失败：当前草稿存在重复渠道身份，无法唯一匹配",
        adapters: [],
        added: 0,
        updated: 0,
      };
    }
    if (identityHits.length === 1) {
      const index = identityHits[0];
      if (used.has(index)) {
        return {
          ok: false,
          error: "导入失败：多个导入项匹配到同一模型，已取消合并",
          adapters: [],
          added: 0,
          updated: 0,
        };
      }
      current[index] = assignImportedAdapter(current[index], incoming, idMap);
      used.add(index);
      updated += 1;
      continue;
    }

    const name = asString(incoming.displayName);
    const nameHits = name ? (nameToIndexes.get(name) || []) : [];
    const availableHits = nameHits.filter((index) => !used.has(index));
    if (name && nameHits.length === 1 && used.has(nameHits[0])) {
      return {
        ok: false,
        error: `导入失败：显示名称「${name}」匹配到多个导入项，已取消合并`,
        adapters: [],
        added: 0,
        updated: 0,
      };
    }
    if (name && (availableHits.length > 1 || (nameHits.length > 1 && availableHits.length !== 1))) {
      return {
        ok: false,
        error: `导入失败：显示名称「${name}」无法唯一匹配，已取消合并`,
        adapters: [],
        added: 0,
        updated: 0,
      };
    }
    if (availableHits.length === 1) {
      const index = availableHits[0];
      current[index] = assignImportedAdapter(current[index], incoming, idMap);
      used.add(index);
      updated += 1;
      continue;
    }

    const assignedID = asString(incoming.id);
    rememberImportedChannelID(incoming.id, assignedID, idMap);
    appended.push({
      ...incoming,
      id: assignedID,
      sort: 0,
    });
  }

  const adapters = current.concat(appended);
  const remapped = idMap.size
    ? adapters.map((adapter, index) => {
      if (!used.has(index) && index < current.length) {
        return adapter;
      }
      if (!adapter?.providerFallback) {
        return adapter;
      }
      return {
        ...adapter,
        providerFallback: remapImportedProviderFallback(adapter.providerFallback, idMap),
      };
    })
    : adapters;

  return {
    ok: true,
    error: "",
    adapters: remapped,
    added: appended.length,
    updated,
  };
}
