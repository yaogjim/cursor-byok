import { computed, reactive, ref, watchSyncEffect } from "vue";
import { Events, Window } from "@wailsio/runtime";
import dayjs from "dayjs";
import {
  buildClientPreferencesFromState,
  buildObservabilityConfigFromState,
  buildSubagentRescheduleConfigFromState,
  DEFAULT_PROVIDER_FALLBACK,
  LOGICAL_ROUTING_RUNTIME_VERIFY_HINT,
  normalizeObservabilityConfig,
  normalizeSubagentRescheduleConfig,
  normalizeProviderFallback,
  normalizeMaxConcurrentRequests,
  normalizeOutboundProxy,
  outboundProxyHashFields,
  mergeImportedModelAdapters,
  prepareModelAdaptersForPersist,
  shouldTestModelAdapterEndpoint,
  validateOutboundProxy,
  validateProviderFallbackAdapters,
  validateUpstreamCapacityAdapters,
  normalizeGatewayConfig,
  normalizeGatewayPublicModel,
  normalizeModelAdapterEnabled,
  collapseGatewayPublicModelsForPersist,
  gatewayPublicModelInvalid,
  normalizeTheme,
  normalizePalette,
  resolveEffectiveTheme,
} from "@/state/configProjection";
import {
  ACCESS_PATH,
  accessClientConfigScope,
} from "@/router/access";
import {
  checkForUpdates,
  downloadAvailableUpdate,
  exportUserConfig as exportUserConfigFile,
  getAppVersion,
  getPlatform,
  getLoginItemStatus,
  setLoginItemEnabled,
  getHomeMetricsSummary,
  getHomeMetricsReport,
  listRequests,
  listRequestFilterOptions,
  resetHomeMetricsSummary,
  getLogCaptureStatus,
  getModelAdapterTestResults,
  cleanupClosedLogSessions,
  clearAllLogs,
  installReadyUpdate,
  getProxyState,
  importUserConfig as importUserConfigFile,
  readModelAdaptersForImport as readModelAdaptersForImportFile,
  openConfigWindow as openConfig,
  loadUserConfig,
  openLogsDirectory,
  openModelConfig,
  saveUserConfig,
  saveGatewayConfig,
  saveModelAdapters,
  saveCursorConfig,
  saveSystemSettings,
  saveHomeMetrics,
  setAppearanceTheme,
  startProxyService,
  stopProxyService,
  startGatewayService,
  stopGatewayService,
  inspectCursorProxyStart,
  startProxyAfterRestartConfirm,
  testGatewayService,
  testModelAdapter,
  fetchModelAdapterModels,
  copyGatewayToken as copyGatewayTokenApi,
  rotateGatewayToken as rotateGatewayTokenApi,
} from "@/services/clientApi";
import {
  normalizeReasoningEffort,
  SUPPORTED_REASONING_EFFORTS,
} from "@/state/modelAdapterReasoning";
import {
  createEmptyHomeMetrics,
  createEmptyHomeMetricsReport,
  DEFAULT_HOME_METRICS_RANGE,
  normalizeHomeMetrics,
  normalizeHomeMetricsReport,
} from "@/state/homeMetrics";
import {
  applyModelAdapterTypeChange,
  applyOpenAIImageGenerationConstraint,
  isOpenAIImageGenerationCompatible,
  normalizeOpenAIImageGenerationEnabled,
} from "@/state/modelAdapterTypeChange";
import { showModal } from "@/composables/useModal";

export {
  applyModelAdapterTypeChange,
  applyOpenAIImageGenerationConstraint,
  isOpenAIImageGenerationCompatible,
  normalizeOpenAIImageGenerationEnabled,
};

const APP_STATE_STORAGE_KEY = "cursor-client:runtime-state:v2";
const GENERIC_SERVICE_ERROR = "服务错误";
const CURSOR_RESTART_CONFIRMATION_CODE = "cursor_restart_confirmation_required";
const CURSOR_LAUNCH_PARTIAL_CODE = "cursor_launch_partial";
const MAIN_WINDOW_NAME = "main";
const SUPPORTED_MODEL_ADAPTER_TYPES = new Set(["openai", "anthropic"]);
const SUPPORTED_CREDENTIAL_SOURCES = new Set(["static", "codex", "grok"]);
const SUPPORTED_ANTHROPIC_THINKING_EFFORTS = new Set(["low", "medium", "high", "xhigh", "max"]);
export const ANTHROPIC_THINKING_EFFORT_DEFAULT = "xhigh";
export const OPENAI_ENDPOINT_RESPONSES = "/v1/responses";
export const OPENAI_ENDPOINT_CHAT_COMPLETIONS = "/v1/chat/completions";
export const OPENAI_ENDPOINT_CUSTOM = "/custom";
export const CODEX_SUBSCRIPTION_BASE_URL = "https://chatgpt.com/backend-api/codex/responses";
export const GROK_SUBSCRIPTION_BASE_URL = "https://api.x.ai/v1";
export const OPENAI_EXTRA_PARAMS_DEFAULT_JSON = `{
  "service_tier": "priority"
}`;
export const EXTRA_PARAMS_DEFAULT_JSON = `{
}`;
export const CUSTOM_HEADERS_DEFAULT_JSON = `{
}`;
const SUPPORTED_OPENAI_ENDPOINTS = new Set([OPENAI_ENDPOINT_RESPONSES, OPENAI_ENDPOINT_CHAT_COMPLETIONS, OPENAI_ENDPOINT_CUSTOM]);
const SUPPORTED_ROUTE_MODES = new Set(["local", "upstream"]);
const PROXY_STATE_EVENT = "proxy:state";
const PROXY_START_REQUESTED_EVENT = "proxy:start-requested";
const USER_CONFIG_CHANGED_EVENT = "user-config:changed";
const UPDATE_STATE_EVENT = "update:state";
const UPDATE_PROGRESS_EVENT = "update:progress";
const UPDATE_READY_EVENT = "update:ready";
const UPDATE_ERROR_EVENT = "update:error";
const MODEL_ADAPTER_TEST_UPDATED_EVENT = "model-adapter-test:updated";
const SUPPORTED_MODEL_ADAPTER_TEST_STATUSES = new Set(["idle", "running", "success", "error"]);
const HOME_METRICS_MIN_LOADING_MS = 600;

export const ROUTE_MODE_OPTIONS = [
  { label: "本地服务模式", value: "local" },
  { label: "直连 Cursor 模式", value: "upstream" },
];

export const THEME_OPTIONS = [
  { label: "浅色", value: "light" },
  { label: "深色", value: "dark" },
  { label: "跟随系统", value: "system" },
];

function asString(value) {
  if (typeof value === "string") {
    return value.trim();
  }
  if (value instanceof String) {
    return value.toString().trim();
  }
  if (typeof value === "number" || typeof value === "boolean") {
    return String(value);
  }
  return "";
}

function asBoolean(value, fallback = false) {
  if (typeof value === "boolean") {
    return value;
  }
  if (typeof value === "number") {
    return value !== 0;
  }
  const normalized = asString(value).toLowerCase();
  if (!normalized) {
    return fallback;
  }
  return normalized === "true" || normalized === "1" || normalized === "yes";
}

function asArray(value) {
  return Array.isArray(value) ? value : [];
}

function asPositiveIntegerString(value) {
  const text = asString(value);
  if (!text) {
    return "";
  }
  if (!/^\d+$/.test(text)) {
    return "";
  }
  return Number(text) > 0 ? text : "";
}

function asPositiveInteger(value) {
  const text = asPositiveIntegerString(value);
  if (!text) {
    return 0;
  }
  return Number(text);
}

function asNumber(value, fallback = 0) {
  if (typeof value === "number" && Number.isFinite(value)) {
    return value;
  }
  const text = asString(value);
  if (!text) {
    return fallback;
  }
  const parsed = Number(text);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function formatReleaseDate(value) {
  const text = asString(value);
  if (!text) {
    return "未知";
  }
  const parsed = dayjs(text);
  if (!parsed.isValid()) {
    return text;
  }
  return parsed.format("YYYY-MM-DD HH:mm");
}

function normalizeRouteMode(value, fallback = "local") {
  const text = asString(value).toLowerCase();
  if (SUPPORTED_ROUTE_MODES.has(text)) {
    return text;
  }
  return fallback;
}

function normalizeBaseURL(value) {
  const text = asString(value);
  if (!text) {
    return "";
  }
  try {
    const parsed = new URL(text);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return "";
    }
    parsed.protocol = parsed.protocol.toLowerCase();
    parsed.hostname = parsed.hostname.toLowerCase();
    const normalized = parsed.toString().replace(/\/+$/, "");
    return normalized || parsed.toString();
  } catch (_error) {
    return text;
  }
}

function buildModelAdapterIdentityKey(adapter) {
  return [
    normalizeBaseURL(adapter.baseURL),
    asString(adapter.modelID),
    isManagedCredentialSource(adapter.credentialSource)
      ? `credential:${normalizeCredentialSource(adapter.credentialSource)}`
      : asString(adapter.apiKey),
    asString(adapter.displayName),
    adapter.type === "openai" ? normalizeOpenAIEndpoint(adapter.openAIEndpoint) : "",
  ].join("\n");
}

function hashStringFNV32a(value) {
  let hash = 0x811c9dc5;
  for (let index = 0; index < value.length; index += 1) {
    hash ^= value.charCodeAt(index);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash.toString(16).padStart(8, "0");
}

const savedOutboundProxy = ref(normalizeOutboundProxy());

export function getSavedOutboundProxy() {
  return normalizeOutboundProxy(savedOutboundProxy.value);
}

function rememberSavedOutboundProxy(source) {
  savedOutboundProxy.value = normalizeOutboundProxy(source);
}

export function buildModelAdapterTestRequestHash(source) {
  const adapter = normalizeModelAdapter(source);
  return hashStringFNV32a([
    asString(adapter.type),
    normalizeBaseURL(adapter.baseURL),
    asString(adapter.apiKey),
    asString(adapter.credentialSource),
    asString(adapter.modelID),
    adapter.type === "openai" ? asString(adapter.reasoningEffort) : "",
    adapter.type === "openai" ? normalizeOpenAIEndpoint(adapter.openAIEndpoint) : "",
    adapter.type === "openai" ? String(Boolean(adapter.openAIExtraParamsEnabled)) : "false",
    adapter.type === "openai" && adapter.openAIExtraParamsEnabled ? asString(adapter.openAIExtraParamsJSON) : "",
    adapter.type === "openai" ? String(Boolean(adapter.openAIImageGenerationEnabled)) : "false",
    String(Boolean(adapter.customHeadersEnabled)),
    adapter.customHeadersEnabled ? asString(adapter.customHeadersJSON) : "",
    adapter.type === "anthropic" ? String(Boolean(adapter.anthropicExtraParamsEnabled)) : "false",
    adapter.type === "anthropic" && adapter.anthropicExtraParamsEnabled ? asString(adapter.anthropicExtraParamsJSON) : "",
    String(asPositiveInteger(adapter.contextWindowTokens)),
    String(asPositiveInteger(adapter.maxCompletionTokens)),
    String(asPositiveInteger(adapter.anthropicMaxTokens)),
    adapter.type === "anthropic" ? asString(adapter.anthropicThinkingEffort || ANTHROPIC_THINKING_EFFORT_DEFAULT) : "",
    ...outboundProxyHashFields(adapter.outboundProxy, savedOutboundProxy.value),
  ].join("\n"));
}

export function formatDuration(value) {
  const durationMS = Math.max(0, Math.round(asNumber(value)));
  if (durationMS < 1000) {
    return `${durationMS} ms`;
  }
  return `${(durationMS / 1000).toFixed(1)} s`;
}

function normalizeModelAdapterTestStatus(value) {
  const text = asString(value).toLowerCase();
  return SUPPORTED_MODEL_ADAPTER_TEST_STATUSES.has(text) ? text : "idle";
}

export function formatModelAdapterTestSummary(source) {
  const result = source && typeof source === "object" ? source : {};
  const status = normalizeModelAdapterTestStatus(result.status);
  if (status === "running") {
    return "测试中...";
  }
  if (status === "error") {
    return asString(result.error) || "模型测试失败";
  }
  if (status !== "success") {
    return "";
  }
  const roundedTPS = Math.max(0, Math.round(asNumber(result.tokensPerSecond)));
  return `${roundedTPS} t/s | 首字 ${formatDuration(result.firstTextTokenMS)}`;
}

function normalizeModelAdapterTestResult(source) {
  const raw = source && typeof source === "object" ? source : {};
  const status = normalizeModelAdapterTestStatus(raw.status);
  const normalized = {
    adapterID: asString(raw.adapterID),
    requestHash: asString(raw.requestHash),
    status,
    tokensPerSecond: Math.max(0, asNumber(raw.tokensPerSecond)),
    firstTextTokenMS: Math.max(0, Math.round(asNumber(raw.firstTextTokenMS))),
    totalDurationMS: Math.max(0, Math.round(asNumber(raw.totalDurationMS))),
    outputTokens: Math.max(0, Math.round(asNumber(raw.outputTokens))),
    tokensEstimated: asBoolean(raw.tokensEstimated),
    summaryText: asString(raw.summaryText),
    error: asString(raw.error),
    rawResponse: asString(raw.rawResponse),
    testedAt: asString(raw.testedAt),
  };
  if (status === "running" || status === "success") {
    normalized.summaryText = formatModelAdapterTestSummary(normalized);
  }
  if (status === "error" && !normalized.summaryText) {
    normalized.summaryText = normalized.error || "模型测试失败";
  }
  return normalized;
}

function normalizeModelAdapterTestResults(source) {
  const raw = source && typeof source === "object" && !Array.isArray(source)
    ? source.results
    : source;
  return asArray(raw)
    .map((item) => normalizeModelAdapterTestResult(item))
    .filter((item) => item.adapterID);
}

export function createEmptyModelAdapter() {
  return {
    id: "",
    sort: 0,
    enabled: true,
    displayName: "",
    type: "openai",
    baseURL: "",
    apiKey: "",
    credentialSource: "static",
    tooltipData: "备注",
    modelID: "",
    reasoningEffort: "",
    openAIEndpoint: OPENAI_ENDPOINT_CHAT_COMPLETIONS,
    openAIExtraParamsEnabled: false,
    openAIExtraParamsJSON: OPENAI_EXTRA_PARAMS_DEFAULT_JSON,
    openAIImageGenerationEnabled: false,
    customHeadersEnabled: false,
    customHeadersJSON: CUSTOM_HEADERS_DEFAULT_JSON,
    anthropicExtraParamsEnabled: false,
    anthropicExtraParamsJSON: EXTRA_PARAMS_DEFAULT_JSON,
    contextWindowTokens: 0,
    maxCompletionTokens: 0,
    anthropicMaxTokens: 0,
    anthropicThinkingEffort: ANTHROPIC_THINKING_EFFORT_DEFAULT,
    thinkingBudgetTokens: 0,
    maxConcurrentRequests: 0,
    providerFallback: {
      enabled: DEFAULT_PROVIDER_FALLBACK.enabled,
      primaryChannelID: DEFAULT_PROVIDER_FALLBACK.primaryChannelID,
      candidateChannelIDs: [],
      maxHttpAttempts: DEFAULT_PROVIDER_FALLBACK.maxHttpAttempts,
      maxWaitSeconds: DEFAULT_PROVIDER_FALLBACK.maxWaitSeconds,
      maxAttemptsPerChannel: DEFAULT_PROVIDER_FALLBACK.maxAttemptsPerChannel,
      connectTimeoutSeconds: DEFAULT_PROVIDER_FALLBACK.connectTimeoutSeconds,
      firstEventTimeoutSeconds: DEFAULT_PROVIDER_FALLBACK.firstEventTimeoutSeconds,
      streamIdleTimeoutSeconds: DEFAULT_PROVIDER_FALLBACK.streamIdleTimeoutSeconds,
      callTimeoutSeconds: DEFAULT_PROVIDER_FALLBACK.callTimeoutSeconds,
    },
    outboundProxy: normalizeOutboundProxy(),
  };
}

// normalizeOpenAIEndpoint 归一化 endpoint 路径。
// 支持三个预设值：/v1/responses、/v1/chat/completions、/custom（自定义路径）。
// 选 /custom 时，用户需在接口地址栏填写完整请求 URL。
function normalizeOpenAIEndpoint(value) {
  const text = asString(value).toLowerCase();
  if (!text) {
    return OPENAI_ENDPOINT_CHAT_COMPLETIONS;
  }
  return SUPPORTED_OPENAI_ENDPOINTS.has(text) ? text : "";
}

function isValidOpenAIEndpoint(value) {
  return normalizeOpenAIEndpoint(value) !== "";
}

function normalizeCredentialSource(value) {
  const source = asString(value).toLowerCase();
  return SUPPORTED_CREDENTIAL_SOURCES.has(source) ? source : "static";
}

function isManagedCredentialSource(value) {
  const source = normalizeCredentialSource(value);
  return source === "codex" || source === "grok";
}

export { isManagedCredentialSource };

function validateJSONObject(value, label) {
  const text = asString(value);
  if (!text) {
    return `${label}不能为空`;
  }
  try {
    const parsed = JSON.parse(text);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return `${label}必须是 JSON 对象`;
    }
  } catch (_error) {
    return `${label}必须是合法 JSON 对象`;
  }
  return "";
}

function validateHeadersJSON(value) {
  const objectError = validateJSONObject(value, "自定义请求头 JSON");
  if (objectError) {
    return objectError;
  }
  const parsed = JSON.parse(asString(value));
  for (const [key, item] of Object.entries(parsed)) {
    if (!asString(key)) {
      return "自定义请求头名称不能为空";
    }
    if (typeof item !== "string") {
      return `自定义请求头 ${key} 的值必须是字符串`;
    }
  }
  return "";
}

function validateOpenAIExtraParamsJSON(value) {
  return validateJSONObject(value, "额外参数 JSON");
}

function validateAnthropicExtraParamsJSON(value) {
  return validateJSONObject(value, "Anthropic 额外参数 JSON");
}

export function normalizeModelAdapter(source) {
  const raw = source && typeof source === "object" ? source : {};
  const normalizedType = asString(raw.type).toLowerCase();
  const normalizedReasoningEffort = normalizeReasoningEffort(raw.reasoningEffort ?? raw.reasoning_effort);
  const normalizedAnthropicThinkingEffort = asString(
    raw.anthropicThinkingEffort
      ?? raw.anthropic_thinking_effort
      ?? raw.outputConfigEffort
      ?? raw.output_config_effort,
  ).toLowerCase();
  const normalizedOpenAIEndpoint = normalizeOpenAIEndpoint(
    raw.openAIEndpoint ?? raw.openaiEndpoint ?? raw.open_ai_endpoint ?? raw.endpoint,
  );
  const normalizedCredentialSource = normalizeCredentialSource(raw.credentialSource ?? raw.credential_source);
  let normalizedBaseURL = normalizeBaseURL(raw.baseURL || raw.url);
  let effectiveOpenAIEndpoint = normalizedOpenAIEndpoint;
  if (normalizedType === "openai" && normalizedCredentialSource === "codex") {
    normalizedBaseURL = CODEX_SUBSCRIPTION_BASE_URL;
    effectiveOpenAIEndpoint = OPENAI_ENDPOINT_RESPONSES;
  } else if (normalizedType === "openai" && normalizedCredentialSource === "grok") {
    normalizedBaseURL = GROK_SUBSCRIPTION_BASE_URL;
    effectiveOpenAIEndpoint = OPENAI_ENDPOINT_CHAT_COMPLETIONS;
  }
  const openAIExtraParamsEnabled = normalizedType === "openai"
    ? asBoolean(raw.openAIExtraParamsEnabled ?? raw.openaiExtraParamsEnabled ?? raw.open_ai_extra_params_enabled)
    : false;
  const openAIExtraParamsJSON = normalizedType === "openai"
    ? asString(raw.openAIExtraParamsJSON ?? raw.openaiExtraParamsJSON ?? raw.open_ai_extra_params_json) || OPENAI_EXTRA_PARAMS_DEFAULT_JSON
    : "";
  const openAIImageGenerationEnabled = normalizeOpenAIImageGenerationEnabled({
    type: normalizedType,
    credentialSource: normalizedCredentialSource,
    openAIEndpoint: normalizedType === "openai" ? effectiveOpenAIEndpoint : "",
    openAIImageGenerationEnabled: raw.openAIImageGenerationEnabled
      ?? raw.openaiImageGenerationEnabled
      ?? raw.open_ai_image_generation_enabled,
  });
  const customHeadersEnabled = asBoolean(raw.customHeadersEnabled ?? raw.custom_headers_enabled);
  const customHeadersJSON = asString(raw.customHeadersJSON ?? raw.custom_headers_json) || CUSTOM_HEADERS_DEFAULT_JSON;
  const anthropicExtraParamsEnabled = normalizedType === "anthropic"
    ? asBoolean(raw.anthropicExtraParamsEnabled ?? raw.anthropic_extra_params_enabled)
    : false;
  const anthropicExtraParamsJSON = normalizedType === "anthropic"
    ? asString(raw.anthropicExtraParamsJSON ?? raw.anthropic_extra_params_json) || EXTRA_PARAMS_DEFAULT_JSON
    : "";
  return {
    id: asString(raw.id),
    sort: asPositiveInteger(raw.sort),
    enabled: normalizeModelAdapterEnabled(raw.enabled),
    displayName: asString(raw.displayName || raw.name),
    type: SUPPORTED_MODEL_ADAPTER_TYPES.has(normalizedType) ? normalizedType : "",
    baseURL: normalizedBaseURL,
    apiKey: isManagedCredentialSource(normalizedCredentialSource) ? "" : asString(raw.apiKey || raw.key),
    credentialSource: normalizedCredentialSource,
    tooltipData: asString(raw.tooltipData),
    modelID: asString(raw.modelID),
    reasoningEffort: normalizedReasoningEffort,
    openAIEndpoint: normalizedType === "openai" ? effectiveOpenAIEndpoint : "",
    openAIExtraParamsEnabled,
    openAIExtraParamsJSON,
    openAIImageGenerationEnabled,
    customHeadersEnabled,
    customHeadersJSON,
    anthropicExtraParamsEnabled,
    anthropicExtraParamsJSON,
    contextWindowTokens: asPositiveInteger(
      raw.contextWindowTokens ?? raw.context_window_tokens ?? raw.maxInputTokens ?? raw.max_input_tokens,
    ),
    maxCompletionTokens: asPositiveInteger(
      raw.maxCompletionTokens ?? raw.max_completion_tokens ?? raw.max_tokens ?? raw.max_token,
    ),
    anthropicMaxTokens: asPositiveInteger(
      raw.anthropicMaxTokens ?? raw.anthropic_max_tokens ?? raw.max_tokens,
    ),
    anthropicThinkingEffort: normalizedType === "anthropic"
      ? (SUPPORTED_ANTHROPIC_THINKING_EFFORTS.has(normalizedAnthropicThinkingEffort)
        ? normalizedAnthropicThinkingEffort
        : ANTHROPIC_THINKING_EFFORT_DEFAULT)
      : "",
    thinkingBudgetTokens: asPositiveInteger(
      raw.thinkingBudgetTokens ?? raw.thinking_budget_tokens,
    ),
    maxConcurrentRequests: normalizeMaxConcurrentRequests(
      raw.maxConcurrentRequests ?? raw.max_concurrent_requests,
    ),
    providerFallback: normalizeProviderFallback(raw.providerFallback ?? raw.provider_fallback),
    outboundProxy: normalizeOutboundProxy(raw.outboundProxy ?? raw.outbound_proxy),
  };
}

export function normalizeModelAdapters(source) {
  return asArray(source)
    .map((item, sourceIndex) => ({
      adapter: normalizeModelAdapter(item),
      sourceIndex,
    }))
    .sort((left, right) => {
      const leftSort = left.adapter.sort;
      const rightSort = right.adapter.sort;
      if (leftSort <= 0 && rightSort <= 0) {
        return left.sourceIndex - right.sourceIndex;
      }
      if (leftSort <= 0) {
        return 1;
      }
      if (rightSort <= 0) {
        return -1;
      }
      return leftSort - rightSort || left.sourceIndex - right.sourceIndex;
    })
    .map(({ adapter }, index) => ({
      ...adapter,
      sort: index + 1,
    }));
}

export function validateModelAdapters(source, { allAdapters } = {}) {
  const adapters = normalizeModelAdapters(source);
  const seenIdentityKeys = new Set();
  for (const [index, adapter] of adapters.entries()) {
    const prefix = `模型 ${index + 1}`;
    if (!SUPPORTED_MODEL_ADAPTER_TYPES.has(adapter.type)) {
      return `${prefix} 的类型仅支持 OpenAI 或 Anthropic`;
    }
    if (!adapter.baseURL) {
      return `${prefix} 的接口地址不能为空`;
    }
    if (!isManagedCredentialSource(adapter.credentialSource) && !adapter.apiKey) {
      return `${prefix} 的访问密钥不能为空`;
    }
    if (!adapter.displayName) {
      return `${prefix} 的显示名称不能为空`;
    }
    if (!adapter.modelID) {
      return `${prefix} 的模型标识不能为空`;
    }
    if (adapter.contextWindowTokens && (!Number.isInteger(adapter.contextWindowTokens) || adapter.contextWindowTokens <= 0)) {
      return `${prefix} 的上下文窗口必须为正整数`;
    }
    if (adapter.type === "openai" && !SUPPORTED_REASONING_EFFORTS.has(adapter.reasoningEffort)) {
      return `${prefix} 的推理强度仅支持不设置、low、medium、high、xhigh、max`;
    }
    if (adapter.type === "anthropic" && adapter.anthropicMaxTokens && (!Number.isInteger(adapter.anthropicMaxTokens) || adapter.anthropicMaxTokens <= 0)) {
      return `${prefix} 的最大输出 Token 必须为正整数`;
    }
    if (adapter.type === "anthropic" && !SUPPORTED_ANTHROPIC_THINKING_EFFORTS.has(adapter.anthropicThinkingEffort)) {
      return `${prefix} 的 Anthropic 思考强度仅支持 low、medium、high、xhigh、max`;
    }
    if (adapter.type === "openai" && adapter.maxCompletionTokens && (!Number.isInteger(adapter.maxCompletionTokens) || adapter.maxCompletionTokens <= 0)) {
      return `${prefix} 的最大输出 Token 必须为正整数`;
    }
    if (adapter.type === "openai" && !isValidOpenAIEndpoint(adapter.openAIEndpoint)) {
      return `${prefix} 的 OpenAI 端点仅支持 /v1/responses、/v1/chat/completions 或以 / 开头的自定义路径`;
    }
    if (adapter.type === "openai" && adapter.openAIExtraParamsEnabled) {
      const extraParamsError = validateOpenAIExtraParamsJSON(adapter.openAIExtraParamsJSON);
      if (extraParamsError) {
        return `${prefix} 的 ${extraParamsError}`;
      }
    }
    if (adapter.openAIImageGenerationEnabled && !isOpenAIImageGenerationCompatible(adapter)) {
      return `${prefix} 的 OpenAI Responses 原生媒体生成仅支持静态密钥与 /v1/responses 端点`;
    }
    if (adapter.type === "anthropic" && adapter.anthropicExtraParamsEnabled) {
      const extraParamsError = validateAnthropicExtraParamsJSON(adapter.anthropicExtraParamsJSON);
      if (extraParamsError) {
        return `${prefix} 的 ${extraParamsError}`;
      }
    }
    if (adapter.customHeadersEnabled) {
      const customHeadersError = validateHeadersJSON(adapter.customHeadersJSON);
      if (customHeadersError) {
        return `${prefix} 的 ${customHeadersError}`;
      }
    }
    const proxyError = validateOutboundProxy(adapter.outboundProxy, `${prefix} 的自定义代理`);
    if (proxyError) {
      return proxyError;
    }
    if (!adapter.tooltipData) {
      return `${prefix} 的悬停提示不能为空`;
    }
    if (adapter.thinkingBudgetTokens && (!Number.isInteger(adapter.thinkingBudgetTokens) || adapter.thinkingBudgetTokens <= 0)) {
      return `${prefix} 的思考预算 Token 必须为正整数`;
    }
    const dedupeKey = buildModelAdapterIdentityKey(adapter);
    if (seenIdentityKeys.has(dedupeKey)) {
      return `模型渠道重复，请检查 url、modelID、apiKey、displayName、endpoint 组合`;
    }
    seenIdentityKeys.add(dedupeKey);
  }
  // ── providerFallback 引用 / 预算校验（使用 backend 已返回的完整 adapter id）──
  // allAdapters 可由调用方传入完整列表（如单条编辑时），用于跨渠道引用完整性检查。
  const refAdapters = allAdapters ? normalizeModelAdapters(allAdapters) : adapters;
  const fallbackError = validateProviderFallbackAdapters(adapters, { allAdapters: refAdapters });
  if (fallbackError) {
    return fallbackError;
  }
  return validateUpstreamCapacityAdapters(adapters, { allAdapters: refAdapters });
}

function canUseLocalStorage() {
  return typeof window !== "undefined" && typeof window.localStorage !== "undefined";
}

function delay(ms) {
  return new Promise((resolve) => {
    window.setTimeout(resolve, Math.max(0, ms));
  });
}

function loadCachedState() {
  if (!canUseLocalStorage()) {
    return {};
  }

  try {
    const raw = window.localStorage.getItem(APP_STATE_STORAGE_KEY);
    if (!raw) {
      return {};
    }
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") {
      return {};
    }
    return parsed;
  } catch (_error) {
    return {};
  }
}

function normalizeConfig(source) {
  const raw = source && typeof source === "object" ? source : {};
  const homeMetrics = raw.homeMetrics && typeof raw.homeMetrics === "object" ? raw.homeMetrics : {};
  const appearance = raw.appearance && typeof raw.appearance === "object" ? raw.appearance : {};
  const advertising = raw.advertising && typeof raw.advertising === "object" ? raw.advertising : {};
  const updates = raw.updates && typeof raw.updates === "object" ? raw.updates : {};
  return {
    observability: normalizeObservabilityConfig(raw.observability, raw.log),
    backendListenAddr: asString(raw.configBackendListenAddr) || asString(raw.backendListenAddr),
    proxyListenAddr: asString(raw.configProxyListenAddr) || asString(raw.proxyListenAddr),
    modelAdapters: normalizeModelAdapters(raw.modelAdapters),
    routing: {
      mode: normalizeRouteMode(raw.routing?.mode),
    },
    homeMetrics: {
      includeCacheWriteInHitRate: asBoolean(homeMetrics.includeCacheWriteInHitRate),
    },
    appearance: {
      theme: normalizeTheme(appearance.theme),
      palette: normalizePalette(appearance.palette),
    },
    advertising: {
      enabled: asBoolean(advertising.enabled),
    },
    desktop: {
      exitOnWindowClose: asBoolean(raw.desktop?.exitOnWindowClose),
      showDockIcon: asBoolean(raw.desktop?.showDockIcon),
      hideWindowOnStartup: asBoolean(raw.desktop?.hideWindowOnStartup),
    },
    updates: {
      checkOnStartup: asBoolean(updates.checkOnStartup, true),
    },
    subagentReschedule: normalizeSubagentRescheduleConfig(raw.subagentReschedule),
    lastAgentModelHash: asString(raw.lastAgentModelHash),
    gateway: normalizeGatewayConfig(raw.gateway),
    outboundProxy: normalizeOutboundProxy(raw.outboundProxy ?? raw.outbound_proxy),
  };
}

function applyHomeMetrics(raw) {
  appState.homeMetrics = normalizeHomeMetrics(raw);
  appState.homeMetricsError = "";
}

function serializeConfigPayload(normalized) {
  return {
    observability: normalized.observability,
    backendListenAddr: normalized.backendListenAddr,
    proxyListenAddr: normalized.proxyListenAddr,
    modelAdapters: normalized.modelAdapters.map((adapter) => ({ ...adapter })),
    routing: normalized.routing,
    homeMetrics: normalized.homeMetrics,
    appearance: normalized.appearance,
    advertising: normalized.advertising,
    desktop: normalized.desktop,
    updates: normalized.updates,
    subagentReschedule: normalized.subagentReschedule,
    lastAgentModelHash: normalized.lastAgentModelHash,
    gateway: {
      enabled: normalized.gateway.enabled,
      listenAddr: normalized.gateway.listenAddr,
      tokenConfigured: normalized.gateway.tokenConfigured,
      publicModels: normalized.gateway.publicModels,
    },
    outboundProxy: normalizeOutboundProxy(normalized.outboundProxy),
  };
}

function buildConfigPayload(source) {
  return serializeConfigPayload(normalizeConfig(source));
}

function buildConfigPayloadFromState(source = appState) {
  const preferences = buildClientPreferencesFromState(source);
  return serializeConfigPayload(normalizeConfig({
    observability: buildObservabilityConfigFromState(source),
    backendListenAddr: source.configBackendListenAddr || source.backendListenAddr,
    proxyListenAddr: source.configProxyListenAddr || source.proxyListenAddr,
    modelAdapters: source.modelAdapters,
    routing: {
      mode: source.routingMode,
    },
    homeMetrics: {
      includeCacheWriteInHitRate: source.includeCacheWriteInHitRate,
    },
    appearance: preferences.appearance,
    advertising: preferences.advertising,
    desktop: {
      exitOnWindowClose: asBoolean(source.exitOnWindowClose),
      showDockIcon: asBoolean(source.showDockIcon),
      hideWindowOnStartup: asBoolean(source.hideWindowOnStartup),
    },
    updates: preferences.updates,
    subagentReschedule: buildSubagentRescheduleConfigFromState(source),
    lastAgentModelHash: source.lastAgentModelHash,
    gateway: {
      enabled: source.gatewayEnabled,
      listenAddr: source.gatewayListenAddr,
      tokenConfigured: source.gatewayTokenConfigured,
      publicModels: source.gatewayPublicModels,
    },
    outboundProxy: source.outboundProxy,
  }));
}

const CONFIG_SECTION_SCOPES = ["cursor", "gateway", "models", "settings"];
const ROUTE_PATH_TO_CONFIG_SCOPE = {
  "/cursor": "cursor",
  "/gateway": "gateway",
  "/models": "models",
  "/settings": "settings",
};

const savedConfigSectionSnapshots = reactive({
  cursor: "",
  gateway: "",
  models: "",
  settings: "",
});

function snapshotCursorSection(source = appState) {
  return JSON.stringify({
    routingMode: normalizeRouteMode(source.routingMode),
  });
}

function snapshotGatewaySection(source = appState) {
  return JSON.stringify({
    enabled: Boolean(source.gatewayEnabled),
    listenAddr: asString(source.gatewayListenAddr),
    publicModels: asArray(source.gatewayPublicModels).map((item) => (
      normalizeGatewayPublicModel(item)
    )),
  });
}

function snapshotSettingsSection(source = appState) {
  return JSON.stringify({
    observabilityMode: asString(source.observabilityMode),
    observabilityRetentionDays: Number(source.observabilityRetentionDays) || 0,
    observabilityMaxDiskMB: Number(source.observabilityMaxDiskMB) || 0,
    appearanceTheme: normalizeTheme(source.appearanceTheme),
    appearancePalette: normalizePalette(source.appearancePalette),
    advertisingEnabled: Boolean(source.advertisingEnabled),
    exitOnWindowClose: Boolean(source.exitOnWindowClose),
    showDockIcon: Boolean(source.showDockIcon),
    hideWindowOnStartup: Boolean(source.hideWindowOnStartup),
    updateCheckOnStartup: Boolean(source.updateCheckOnStartup),
    subagentRescheduleEnabled: Boolean(source.subagentRescheduleEnabled),
    outboundProxy: normalizeOutboundProxy(source.outboundProxy),
  });
}

function snapshotModelsSection(source = appState) {
  return JSON.stringify(normalizeModelAdapters(source.modelAdapters));
}

function snapshotConfigSection(scope, source = appState) {
  if (scope === "cursor") {
    return snapshotCursorSection(source);
  }
  if (scope === "gateway") {
    return snapshotGatewaySection(source);
  }
  if (scope === "models") {
    return snapshotModelsSection(source);
  }
  if (scope === "settings") {
    return snapshotSettingsSection(source);
  }
  return "";
}

function applyConfigSectionSnapshot(scope, raw) {
  const parsed = typeof raw === "string" ? JSON.parse(raw) : raw;
  if (scope === "cursor") {
    appState.routingMode = normalizeRouteMode(parsed.routingMode);
    return;
  }
  if (scope === "gateway") {
    appState.gatewayEnabled = Boolean(parsed.enabled);
    appState.gatewayListenAddr = asString(parsed.listenAddr);
    appState.gatewayPublicModels = asArray(parsed.publicModels).map((item) => (
      normalizeGatewayPublicModel(item)
    ));
    return;
  }
  if (scope === "models") {
    appState.modelAdapters = normalizeModelAdapters(parsed);
    return;
  }
  if (scope === "settings") {
    appState.observabilityMode = asString(parsed.observabilityMode);
    appState.observabilityRetentionDays = Number(parsed.observabilityRetentionDays) || 0;
    appState.observabilityMaxDiskMB = Number(parsed.observabilityMaxDiskMB) || 0;
    appState.appearanceTheme = normalizeTheme(parsed.appearanceTheme);
    appState.appearancePalette = normalizePalette(parsed.appearancePalette);
    appState.advertisingEnabled = Boolean(parsed.advertisingEnabled);
    appState.exitOnWindowClose = Boolean(parsed.exitOnWindowClose);
    appState.showDockIcon = Boolean(parsed.showDockIcon);
    appState.hideWindowOnStartup = Boolean(parsed.hideWindowOnStartup);
    appState.updateCheckOnStartup = Boolean(parsed.updateCheckOnStartup);
    appState.subagentRescheduleEnabled = Boolean(parsed.subagentRescheduleEnabled);
    appState.outboundProxy = normalizeOutboundProxy(parsed.outboundProxy);
  }
}

function captureConfigSectionSnapshot(scope) {
  if (!CONFIG_SECTION_SCOPES.includes(scope)) {
    return;
  }
  savedConfigSectionSnapshots[scope] = snapshotConfigSection(scope);
  if (scope === "settings") {
    rememberSavedOutboundProxy(appState.outboundProxy);
  }
}

function captureAllConfigSectionSnapshots() {
  for (const scope of CONFIG_SECTION_SCOPES) {
    captureConfigSectionSnapshot(scope);
  }
}

export function isConfigSectionDirty(scope) {
  if (!CONFIG_SECTION_SCOPES.includes(scope)) {
    return false;
  }
  if (scope === "models" && appState.modelsEditorDraftDirty) {
    return true;
  }
  return snapshotConfigSection(scope) !== savedConfigSectionSnapshots[scope];
}

export function setModelsEditorDraftDirty(value) {
  appState.modelsEditorDraftDirty = Boolean(value);
}

export function configSectionStatusText(scope) {
  if (appState.configSaving) {
    return "保存中";
  }
  if (isConfigSectionDirty(scope)) {
    return "有未保存更改";
  }
  return "已保存";
}

export function routePathToConfigScope(path, query) {
  const normalized = asString(path);
  if (normalized === ACCESS_PATH) {
    return accessClientConfigScope(query?.client);
  }
  return ROUTE_PATH_TO_CONFIG_SCOPE[normalized] || "";
}

export function isRouteConfigDirty(pathOrRoute, query) {
  const path = pathOrRoute && typeof pathOrRoute === "object"
    ? pathOrRoute.path
    : pathOrRoute;
  const routeQuery = pathOrRoute && typeof pathOrRoute === "object"
    ? pathOrRoute.query
    : query;
  const scope = routePathToConfigScope(path, routeQuery);
  return Boolean(scope && isConfigSectionDirty(scope));
}

export function isAccessTabDirty() {
  return isConfigSectionDirty("cursor") || isConfigSectionDirty("gateway");
}

export function discardConfigSectionDraft(scope) {
  if (!CONFIG_SECTION_SCOPES.includes(scope)) {
    return;
  }
  if (scope === "models") {
    appState.modelsEditorDraftDirty = false;
  }
  const saved = savedConfigSectionSnapshots[scope];
  if (!saved) {
    return;
  }
  applyConfigSectionSnapshot(scope, saved);
}

function mergeServerModelAdapterIDs(preservedSnapshot, serverAdapters) {
  let draft;
  try {
    draft = JSON.parse(preservedSnapshot);
  } catch (_error) {
    return preservedSnapshot;
  }
  if (!Array.isArray(draft)) {
    return preservedSnapshot;
  }
  // 保存期间用户可能新增/改动了渠道；服务端生成的渠道 ID 是权威字段。
  // 先让草稿里已有的 ID 认领服务端位置，再按位置补齐仍为空的新渠道，
  // 避免把别人的 ID 错配给插入到中间的草稿项。
  const server = asArray(serverAdapters);
  const merged = draft.map((item) => (item && typeof item === "object" ? { ...item } : {}));
  const claimed = new Set();
  for (const item of merged) {
    const id = asString(item.id);
    if (!id) {
      continue;
    }
    const index = server.findIndex((entry) => asString(entry?.id) === id);
    if (index >= 0) {
      claimed.add(index);
    }
  }
  for (const [index, item] of merged.entries()) {
    if (asString(item.id) || index >= server.length || claimed.has(index)) {
      continue;
    }
    const id = asString(server[index]?.id);
    if (!id) {
      continue;
    }
    item.id = id;
    claimed.add(index);
  }
  return JSON.stringify(merged);
}

function applyConfigToState(config, { modelAdaptersOnly = false, savedScope = "", preserveSavedScopeDraft = false } = {}) {
  const normalized = normalizeConfig(config);
  rememberSavedOutboundProxy(normalized.outboundProxy);
  if (modelAdaptersOnly) {
    const modelsSaved = savedScope === "all" || savedScope === "models";
    const preserveModelsDraft = (!modelsSaved && isConfigSectionDirty("models"))
      || (modelsSaved && preserveSavedScopeDraft);
    let preservedModels = preserveModelsDraft ? snapshotConfigSection("models") : "";
    appState.modelAdapters = normalized.modelAdapters;
    const serverModelsSnapshot = snapshotConfigSection("models");
    if (preservedModels) {
      if (modelsSaved) {
        preservedModels = mergeServerModelAdapterIDs(preservedModels, normalized.modelAdapters);
      }
      savedConfigSectionSnapshots.models = serverModelsSnapshot;
      applyConfigSectionSnapshot("models", preservedModels);
    } else {
      savedConfigSectionSnapshots.models = serverModelsSnapshot;
    }
    return normalized;
  }
  const preserved = {};
  for (const scope of CONFIG_SECTION_SCOPES) {
    if (scope === savedScope) {
      if (preserveSavedScopeDraft) {
        preserved[scope] = snapshotConfigSection(scope);
      }
      continue;
    }
    if (savedScope === "all") {
      continue;
    }
    if (isConfigSectionDirty(scope)) {
      preserved[scope] = snapshotConfigSection(scope);
    }
  }
  if (preserved.models && savedScope === "models") {
    preserved.models = mergeServerModelAdapterIDs(preserved.models, normalized.modelAdapters);
  }
  appState.modelAdapters = normalized.modelAdapters;
  appState.observabilityMode = normalized.observability.mode;
  appState.observabilityRetentionDays = normalized.observability.retentionDays;
  appState.observabilityMaxDiskMB = normalized.observability.maxDiskMB;
  appState.lastAgentModelHash = normalized.lastAgentModelHash;
  appState.configBackendListenAddr = normalized.backendListenAddr;
  appState.configProxyListenAddr = normalized.proxyListenAddr;
  appState.routingMode = normalized.routing.mode;
  appState.includeCacheWriteInHitRate = normalized.homeMetrics.includeCacheWriteInHitRate;
  appState.appearanceTheme = normalized.appearance.theme;
  appState.appearancePalette = normalized.appearance.palette;
  appState.advertisingEnabled = normalized.advertising.enabled;
  appState.exitOnWindowClose = normalized.desktop.exitOnWindowClose;
  appState.showDockIcon = normalized.desktop.showDockIcon;
  appState.hideWindowOnStartup = normalized.desktop.hideWindowOnStartup;
  appState.updateCheckOnStartup = normalized.updates.checkOnStartup;
  appState.subagentRescheduleEnabled = normalized.subagentReschedule.enabled;
  appState.gatewayEnabled = normalized.gateway.enabled;
  appState.gatewayListenAddr = normalized.gateway.listenAddr;
  appState.gatewayTokenConfigured = normalized.gateway.tokenConfigured;
  appState.gatewayPublicModels = normalized.gateway.publicModels.map((item) => ({ ...item }));
  appState.outboundProxy = normalizeOutboundProxy(normalized.outboundProxy);
  // 先按回读值记录各分区基线，再恢复仍在编辑中的草稿；
  // 这样草稿与服务端已保存值的差异会继续体现为脏态。
  const serverSnapshots = {};
  for (const scope of CONFIG_SECTION_SCOPES) {
    if (preserved[scope]) {
      serverSnapshots[scope] = snapshotConfigSection(scope);
    }
  }
  for (const scope of CONFIG_SECTION_SCOPES) {
    if (preserved[scope]) {
      savedConfigSectionSnapshots[scope] = serverSnapshots[scope];
      applyConfigSectionSnapshot(scope, preserved[scope]);
      continue;
    }
    captureConfigSectionSnapshot(scope);
  }
  return normalized;
}

async function loadPersistedUserConfig() {
  return normalizeConfig(await loadUserConfig());
}

async function persistConfigPayload(config, { modelAdaptersOnly = false, savedScope = "all" } = {}) {
  if (appState.configSaving) {
    return { ok: false, error: "已有配置操作正在进行，请稍后再试" };
  }
  const normalized = normalizeConfig(config);
  const prepared = prepareModelAdaptersForPersist(
    normalized.modelAdapters,
    (adaptersWithIds) => validateModelAdapters(adaptersWithIds),
  );
  if (!prepared.ok) {
    return {
      ok: false,
      error: prepared.error,
    };
  }
  const payload = serializeConfigPayload({
    ...normalized,
    modelAdapters: prepared.payloadAdapters,
  });
  // 保存期间用户仍可能继续编辑；先记录本次实际提交的分区草稿，回读后再判断是否被改过。
  const appliedScope = modelAdaptersOnly ? "models" : savedScope;
  const draftBeforeSave = appliedScope === "all" ? "" : snapshotConfigSection(appliedScope);

  appState.configSaving = true;
  try {
    if (modelAdaptersOnly) {
      await saveModelAdapters(payload);
    } else {
      await saveUserConfig(payload);
    }
    const persisted = await loadPersistedUserConfig();
    const preserveSavedScopeDraft = appliedScope !== "all"
      && snapshotConfigSection(appliedScope) !== draftBeforeSave;
    applyConfigToState(persisted, {
      modelAdaptersOnly,
      savedScope: appliedScope,
      preserveSavedScopeDraft,
    });
    return {
      ok: true,
      error: "",
    };
  } catch (error) {
    return {
      ok: false,
      error: toUserError(error),
    };
  } finally {
    appState.configSaving = false;
  }
}

async function persistScopedConfig(scope) {
  if (appState.configSaving) {
    return { ok: false, error: "已有配置操作正在进行，请稍后再试" };
  }
  const payload = buildConfigPayloadFromState();
  if (scope === "gateway") {
    const publicModels = collapseGatewayPublicModelsForPersist(
      appState.modelAdapters,
      appState.gatewayPublicModels,
    );
    payload.gateway = {
      ...payload.gateway,
      publicModels,
    };
    const invalid = asArray(publicModels).some((item) => (
      gatewayPublicModelInvalid(item, appState.modelAdapters)
    ));
    if (invalid) {
      return { ok: false, error: "公开名称不能为空，长度最多 128，取消公开时可以不填名称" };
    }
  }
  if (scope === "models") {
    const prepared = prepareModelAdaptersForPersist(
      normalizeModelAdapters(appState.modelAdapters),
      (adaptersWithIds) => validateModelAdapters(adaptersWithIds),
    );
    if (!prepared.ok) {
      return { ok: false, error: prepared.error };
    }
    payload.modelAdapters = prepared.payloadAdapters;
  }
  if (scope === "settings") {
    const proxyError = validateOutboundProxy(appState.outboundProxy, "全局自定义代理");
    if (proxyError) {
      return { ok: false, error: proxyError };
    }
  }
  const runners = {
    cursor: saveCursorConfig,
    gateway: saveGatewayConfig,
    models: saveModelAdapters,
    settings: saveSystemSettings,
  };
  const runner = runners[scope];
  if (!runner) {
    return { ok: false, error: "未知配置范围" };
  }
  const draftBeforeSave = snapshotConfigSection(scope);
  appState.configSaving = true;
  try {
    await runner(payload);
    const persisted = await loadPersistedUserConfig();
    const preserveSavedScopeDraft = snapshotConfigSection(scope) !== draftBeforeSave;
    applyConfigToState(persisted, { savedScope: scope, preserveSavedScopeDraft });
    return { ok: true, error: "" };
  } catch (error) {
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.configSaving = false;
  }
}

function applyProxyState(raw) {
  const state = raw && typeof raw === "object" ? raw : {};
  appState.backendRunning = asBoolean(state.backendRunning);
  appState.proxyRunning = asBoolean(state.proxyRunning ?? state.running);
  appState.serviceRunning = appState.proxyRunning;
  appState.serviceLastError = asString(state.lastError);
  appState.backendListenAddr = asString(state.backendListenAddr);
  appState.proxyListenAddr = asString(state.proxyListenAddr || state.listenAddr);
  appState.serviceListenAddr = appState.proxyListenAddr;
  appState.cursorSettingsApplied = asBoolean(state.cursorSettingsApplied);
  appState.netProxySource = asString(state.netProxySource);
  appState.netProxyActive = asBoolean(state.netProxyActive);
  appState.netProxyUsingSystem = asBoolean(state.netProxyUsingSystem);
  appState.netProxyUsingEnv = asBoolean(state.netProxyUsingEnv);
  appState.netProxyUsingCustomProxy = asBoolean(
    state.netProxyUsingCustomProxy ?? state.netProxyUsingCustom ?? state.usingCustomProxy,
  );
  appState.netProxyHttp = asString(state.netProxyHttp);
  appState.netProxyHttps = asString(state.netProxyHttps);
  appState.netProxyPacIgnored = asBoolean(state.netProxyPacIgnored);
  appState.netProxyDescription = asString(state.netProxyDescription);
  appState.gatewayRunning = asBoolean(state.gatewayRunning);
  appState.gatewayRuntimeListenAddr = asString(state.gatewayListenAddr);
  appState.gatewayLastError = asString(state.gatewayLastError);
}

function handleProxyStateEvent(event) {
  if (event?.data && typeof event.data === "object") {
    applyProxyState(event.data);
    return;
  }
  void syncServiceState().catch(() => {});
}

function shouldHandleProxyStartRequested(windowName) {
  return asString(windowName) === MAIN_WINDOW_NAME;
}

async function currentWindowName() {
  try {
    if (Window && typeof Window.Name === "function") {
      return asString(await Window.Name());
    }
  } catch (_error) {
    return "";
  }
  return "";
}

async function handleProxyStartRequestedEvent() {
  const name = await currentWindowName();
  if (!shouldHandleProxyStartRequested(name)) {
    return { ok: false, ignored: true };
  }
  return startService();
}

function handleUserConfigChangedEvent(event) {
  if (event?.data && typeof event.data === "object") {
    applyConfigToState(event.data);
    return;
  }
  void reloadUserConfig().catch(() => {});
}

function applyModelAdapterTestResults(source) {
  const next = {};
  for (const result of normalizeModelAdapterTestResults(source)) {
    next[result.adapterID] = result;
  }
  appState.modelAdapterTestResults = next;
  return next;
}

function handleModelAdapterTestUpdatedEvent(event) {
  if (event?.data) {
    applyModelAdapterTestResults(event.data);
    return;
  }
  void refreshModelAdapterTestResults().catch(() => {});
}

function normalizeUpdateState(value) {
  const text = asString(value).toLowerCase();
  if (["idle", "checking", "available", "downloading", "ready", "installing", "error"].includes(text)) {
    return text;
  }
  return "idle";
}

function applyUpdateSnapshot(raw) {
  const data = raw && typeof raw === "object" ? raw : {};
  const nextState = normalizeUpdateState(data.state ?? appState.updateState);
  appState.updateState = nextState;

  const version = asString(data.version);
  if (version) {
    appState.updateVersion = version;
  } else if (nextState === "idle") {
    appState.updateVersion = "";
  }

  const releaseDate = asString(data.releaseDate);
  if (releaseDate) {
    appState.updateReleaseDate = releaseDate;
  } else if (nextState === "idle") {
    appState.updateReleaseDate = "";
  }

  if (typeof data.releaseNotes === "string") {
    appState.updateReleaseNotes = data.releaseNotes.replace(/\r\n/g, "\n");
  } else if (nextState === "idle") {
    appState.updateReleaseNotes = "";
  }

  if (typeof data.mandatory === "boolean") {
    appState.updateMandatory = data.mandatory;
  } else if (nextState === "idle") {
    appState.updateMandatory = false;
  }

  if (typeof data.error === "string") {
    appState.updateError = data.error.trim();
  } else if (nextState !== "error") {
    appState.updateError = "";
  }

  if (typeof data.phase === "string") {
    appState.updateErrorPhase = data.phase.trim();
  } else if (nextState !== "error") {
    appState.updateErrorPhase = "";
  }

  if (typeof data.message === "string") {
    appState.updateMessage = data.message.trim();
  } else if (!data.prompt) {
    appState.updateMessage = "";
  }

  if (typeof data.downloaded === "number") {
    appState.updateProgressDownloaded = data.downloaded;
  } else if (nextState !== "downloading") {
    appState.updateProgressDownloaded = 0;
  }

  if (typeof data.total === "number") {
    appState.updateProgressTotal = data.total;
  } else if (nextState !== "downloading") {
    appState.updateProgressTotal = 0;
  }

  if (typeof data.percentage === "number") {
    appState.updateProgressPercent = Math.max(0, Math.min(100, data.percentage));
  } else if (nextState !== "downloading") {
    appState.updateProgressPercent = 0;
  }
}

function openUpdatePrompt(kind, payload = {}) {
  appState.updatePromptKind = asString(kind) || "idle";
  appState.updatePromptVisible = true;
  appState.updatePromptBusy = false;
  if (typeof payload.message === "string") {
    appState.updateMessage = payload.message.trim();
  }
  if (typeof payload.error === "string") {
    appState.updateError = payload.error.trim();
  }
}

function handleUpdateStateEvent(event) {
  const data = event?.data && typeof event.data === "object" ? event.data : {};
  applyUpdateSnapshot(data);
  if (asBoolean(data.prompt)) {
    openUpdatePrompt(asString(data.promptKind) || "idle", data);
  }
}

function handleUpdateProgressEvent(event) {
  const data = event?.data && typeof event.data === "object" ? event.data : {};
  applyUpdateSnapshot({
    ...data,
    state: "downloading",
  });
}

function handleUpdateReadyEvent(event) {
  const data = event?.data && typeof event.data === "object" ? event.data : {};
  applyUpdateSnapshot({
    ...data,
    state: "ready",
  });
  if (data.prompt !== false) {
    openUpdatePrompt("ready", data);
  }
}

function handleUpdateErrorEvent(event) {
  const data = event?.data && typeof event.data === "object" ? event.data : {};
  applyUpdateSnapshot({
    ...data,
    state: "error",
  });
  if (asBoolean(data.prompt)) {
    openUpdatePrompt("error", data);
  }
}

function extractErrorMessage(error) {
  if (typeof error === "string") {
    return error.trim();
  }
  if (error && typeof error === "object") {
    return asString(error.message) || asString(error.error);
  }
  return "";
}

const cachedState = loadCachedState();
const cachedConfig = normalizeConfig(cachedState);

export const appState = reactive({
  appVersion: "",
  modelAdapters: cachedConfig.modelAdapters,
  modelAdapterTestResults: {},
  configBackendListenAddr: cachedConfig.backendListenAddr,
  configProxyListenAddr: cachedConfig.proxyListenAddr,
  routingMode: cachedConfig.routing.mode,
  includeCacheWriteInHitRate: cachedConfig.homeMetrics.includeCacheWriteInHitRate,
  appearanceTheme: cachedConfig.appearance.theme,
  appearancePalette: cachedConfig.appearance.palette,
  effectiveAppearanceTheme: resolveEffectiveTheme(cachedConfig.appearance.theme, false),
  advertisingEnabled: cachedConfig.advertising.enabled,
  exitOnWindowClose: cachedConfig.desktop.exitOnWindowClose,
  showDockIcon: cachedConfig.desktop.showDockIcon,
  hideWindowOnStartup: cachedConfig.desktop.hideWindowOnStartup,
  platform: "",
  loginItemStatus: "",
  loginItemBusy: false,
  updateCheckOnStartup: cachedConfig.updates.checkOnStartup,
  subagentRescheduleEnabled: cachedConfig.subagentReschedule.enabled,
  outboundProxy: normalizeOutboundProxy(cachedConfig.outboundProxy),

  serviceRunning: asBoolean(cachedState.serviceRunning),
  backendRunning: asBoolean(cachedState.backendRunning),
  proxyRunning: asBoolean(cachedState.proxyRunning),
  serviceBusy: false,
  gatewayBusy: false,
  serviceLastError: asString(cachedState.serviceLastError),
  serviceListenAddr: asString(cachedState.serviceListenAddr),
  backendListenAddr: asString(cachedState.backendListenAddr),
  proxyListenAddr: asString(cachedState.proxyListenAddr),
  cursorSettingsApplied: asBoolean(cachedState.cursorSettingsApplied),
  netProxySource: asString(cachedState.netProxySource),
  netProxyActive: asBoolean(cachedState.netProxyActive),
  netProxyUsingSystem: asBoolean(cachedState.netProxyUsingSystem),
  netProxyUsingEnv: asBoolean(cachedState.netProxyUsingEnv),
  netProxyUsingCustomProxy: asBoolean(
    cachedState.netProxyUsingCustomProxy ?? cachedState.netProxyUsingCustom ?? cachedState.usingCustomProxy,
  ),
  netProxyHttp: asString(cachedState.netProxyHttp),
  netProxyHttps: asString(cachedState.netProxyHttps),
  netProxyPacIgnored: asBoolean(cachedState.netProxyPacIgnored),
  netProxyDescription: asString(cachedState.netProxyDescription),

  configSaving: false,
  modelsEditorDraftDirty: false,
  observabilityMode: cachedConfig.observability.mode,
  observabilityRetentionDays: cachedConfig.observability.retentionDays,
  observabilityMaxDiskMB: cachedConfig.observability.maxDiskMB,
  logCaptureStatus: {
    enabled: false,
    mode: cachedConfig.observability.mode,
    sessionId: "",
    sessionPath: "",
    logsRoot: "",
    payloadDegraded: false,
    droppedEvents: 0,
    lastError: "",
    quotaBlocked: false,
    diagnosticEnabled: false,
    diagnosticDegraded: false,
    diagnosticDropped: 0,
    diagnosticLastError: "",
    appLogEnabled: false,
    appLogDegraded: false,
    appLogDropped: 0,
    appLogLastError: "",
  },
  logCaptureLoading: false,
  logCleanupRunning: false,
  logClearRunning: false,
  lastAgentModelHash: cachedConfig.lastAgentModelHash,
  gatewayEnabled: cachedConfig.gateway.enabled,
  gatewayListenAddr: cachedConfig.gateway.listenAddr,
  gatewayTokenConfigured: cachedConfig.gateway.tokenConfigured,
  gatewayPublicModels: cachedConfig.gateway.publicModels.map((item) => ({ ...item })),
  gatewayRunning: asBoolean(cachedState.gatewayRunning),
  gatewayRuntimeListenAddr: asString(cachedState.gatewayRuntimeListenAddr),
  gatewayLastError: asString(cachedState.gatewayLastError),
  homeMetrics: createEmptyHomeMetrics(),
  homeMetricsLoading: false,
  homeMetricsResetting: false,
  homeMetricsError: "",
  homeMetricsRange: DEFAULT_HOME_METRICS_RANGE,
  homeMetricsReport: createEmptyHomeMetricsReport(DEFAULT_HOME_METRICS_RANGE),
  homeMetricsReportLoading: false,
  homeMetricsReportError: "",
  homeActivityDaily: [],
  homeActivityLoading: false,
  homeActivityError: "",
  homeRecentSummary: {},
  homeRecentSummaryLoading: false,
  requestListRange: "today",
  requestListProvider: "",
  requestListModel: "",
  requestListStatus: "",
  requestListPage: 1,
  requestListPageSize: 50,
  requestListResult: {
    items: [],
    total: 0,
    page: 1,
    pageSize: 50,
    summary: {
      requests: 0,
      inputTokens: 0,
      outputTokens: 0,
      cacheReadTokens: 0,
      cacheWriteTokens: 0,
    },
  },
  requestListOptions: { providers: [], models: [] },
  requestListLoading: false,
  requestListError: "",

  updateState: "idle",
  updateMandatory: false,
  updateVersion: "",
  updateReleaseDate: "",
  updateReleaseNotes: "",
  updateProgressDownloaded: 0,
  updateProgressTotal: 0,
  updateProgressPercent: 0,
  updateError: "",
  updateErrorPhase: "",
  updateMessage: "",
  updatePromptVisible: false,
  updatePromptKind: "idle",
  updatePromptBusy: false,
});

captureAllConfigSectionSnapshots();

export const configSectionDirty = reactive({
  cursor: computed(() => isConfigSectionDirty("cursor")),
  gateway: computed(() => isConfigSectionDirty("gateway")),
  models: computed(() => isConfigSectionDirty("models")),
  settings: computed(() => isConfigSectionDirty("settings")),
  access: computed(() => isAccessTabDirty()),
});

export function applyAppearanceTheme(value) {
  const effective = resolveEffectiveTheme(value, readSystemPrefersDark());
  if (appState.effectiveAppearanceTheme !== effective) {
    appState.effectiveAppearanceTheme = effective;
  }
  if (typeof document !== "undefined") {
    document.documentElement.dataset.theme = effective;
  }
  syncNativeWindowBackground(effective, normalizePalette(appState.appearancePalette));
}

export function applyAppearancePalette(value) {
  const palette = normalizePalette(value);
  if (typeof document !== "undefined") {
    document.documentElement.dataset.palette = palette;
  }
  syncNativeWindowBackground(appState.effectiveAppearanceTheme, palette);
}

function readSystemPrefersDark() {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return false;
  }
  try {
    return Boolean(window.matchMedia("(prefers-color-scheme: dark)").matches);
  } catch (_error) {
    return false;
  }
}

let lastSyncedNativeTheme = "";

function syncNativeWindowBackground(effective, palette) {
  const key = `${effective}/${palette}`;
  if (key === lastSyncedNativeTheme) {
    return;
  }
  lastSyncedNativeTheme = key;
  setAppearanceTheme(effective, palette).catch(() => {});
}

function bindSystemThemeMedia() {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return;
  }
  let media;
  try {
    media = window.matchMedia("(prefers-color-scheme: dark)");
  } catch (_error) {
    return;
  }
  const onChange = () => {
    if (normalizeTheme(appState.appearanceTheme) === "system") {
      applyAppearanceTheme(appState.appearanceTheme);
    }
  };
  if (typeof media.addEventListener === "function") {
    media.addEventListener("change", onChange);
    return;
  }
  if (typeof media.addListener === "function") {
    media.addListener(onChange);
  }
}

watchSyncEffect(() => {
  applyAppearanceTheme(appState.appearanceTheme);
});
watchSyncEffect(() => {
  applyAppearancePalette(appState.appearancePalette);
});
bindSystemThemeMedia();

watchSyncEffect(() => {
  if (!canUseLocalStorage()) {
    return;
  }
  try {
    window.localStorage.setItem(
      APP_STATE_STORAGE_KEY,
      JSON.stringify({
        ...buildConfigPayloadFromState(),
        serviceRunning: appState.serviceRunning,
        backendRunning: appState.backendRunning,
        proxyRunning: appState.proxyRunning,
        serviceLastError: appState.serviceLastError,
        serviceListenAddr: appState.serviceListenAddr,
        configBackendListenAddr: appState.configBackendListenAddr,
        configProxyListenAddr: appState.configProxyListenAddr,
        backendListenAddr: appState.backendListenAddr,
        proxyListenAddr: appState.proxyListenAddr,
        cursorSettingsApplied: appState.cursorSettingsApplied,
        netProxySource: appState.netProxySource,
        netProxyActive: appState.netProxyActive,
        netProxyUsingSystem: appState.netProxyUsingSystem,
        netProxyUsingEnv: appState.netProxyUsingEnv,
        netProxyUsingCustomProxy: appState.netProxyUsingCustomProxy,
        netProxyHttp: appState.netProxyHttp,
        netProxyHttps: appState.netProxyHttps,
        netProxyPacIgnored: appState.netProxyPacIgnored,
        netProxyDescription: appState.netProxyDescription,
        gatewayRunning: appState.gatewayRunning,
        gatewayRuntimeListenAddr: appState.gatewayRuntimeListenAddr,
        gatewayLastError: appState.gatewayLastError,
      }),
    );
  } catch (_error) {
    // ignore local persistence failures
  }
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(PROXY_STATE_EVENT, handleProxyStateEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(PROXY_START_REQUESTED_EVENT, handleProxyStartRequestedEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(USER_CONFIG_CHANGED_EVENT, handleUserConfigChangedEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(MODEL_ADAPTER_TEST_UPDATED_EVENT, handleModelAdapterTestUpdatedEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(UPDATE_STATE_EVENT, handleUpdateStateEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(UPDATE_PROGRESS_EVENT, handleUpdateProgressEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(UPDATE_READY_EVENT, handleUpdateReadyEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(UPDATE_ERROR_EVENT, handleUpdateErrorEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

export const appViewState = reactive({
  serviceStatusText: computed(() => {
    if (appState.proxyRunning && appState.backendRunning) {
      return "服务运行中";
    }
    if (appState.backendRunning) {
      return "后端已启动，代理未启动";
    }
    return "服务未启动";
  }),
  serviceStatusClass: computed(() =>
    appState.serviceRunning ? "text-[var(--color-success-text)]" : "text-[var(--color-warning-text)]",
  ),
  serviceButtonText: computed(() => {
    if (appState.serviceBusy) {
      return appState.serviceRunning ? "关闭中..." : "启动中...";
    }
    return appState.serviceRunning ? "关闭服务" : "启动服务";
  }),
});

function localizeUpdateMessage(msg) {
  if (!msg) return "";
  if (/当前已是最新版本/.test(msg)) {
    const match = msg.match(/v?([0-9]+\.[0-9]+\.[0-9]+)/);
    const version = match ? match[1] : appState.appVersion || "...";
    return `当前已是最新版本（v${version}）。`;
  }
  return msg;
}

function localizeReadyContent() {
  const version = appState.updateVersion || appState.appVersion || "...";
  const date = formatReleaseDate(appState.updateReleaseDate);
  const notes = appState.updateReleaseNotes || "";
  const kind = appState.updatePromptKind;

  const actionHint = (() => {
    if (kind === "available") return appState.updateMandatory
      ? "该版本为必要更新，但下载仍需确认。"
      : "确认后才会开始下载；安装仍需再次确认。";
    if (kind === "ready") return "确认后将重启并安装此更新。";
    return "";
  })();

  return [
    `版本：v${version}`,
    "",
    `发布时间：${date}`,
    actionHint,
    "",
    "---",
    "",
    notes || "无更新说明",
  ].join("\n");
}

export const updateViewState = reactive({
  footerDownloading: computed(() => appState.updateState === "downloading"),
  footerBusy: computed(() => ["checking", "installing"].includes(appState.updateState)),
  footerVersionLabel: computed(() => `v${appState.appVersion || "..."}`),
  footerProgressText: computed(() => `${Math.round(appState.updateProgressPercent || 0)}%`),
  footerProgressStyle: computed(() => ({
    width: `${Math.max(0, Math.min(100, appState.updateProgressPercent || 0))}%`,
  })),
  promptTitle: computed(() => {
    switch (appState.updatePromptKind) {
      case "available":
        return appState.updateMandatory ? "发现必要更新" : "发现新版本";
      case "ready":
        return "更新已下载";
      case "error":
        return "更新失败";
      default:
        return "检查更新";
    }
  }),
  promptContent: computed(() => {
    switch (appState.updatePromptKind) {
      case "available":
      case "ready":
        return localizeReadyContent();
      case "error":
        return appState.updateError || localizeUpdateMessage(appState.updateMessage) || GENERIC_SERVICE_ERROR;
      default:
        return localizeUpdateMessage(appState.updateMessage) || localizeUpdateMessage(`当前已是最新版本（v${appState.appVersion || "..."}）。`);
    }
  }),
  promptMarkdown: computed(() => (
    appState.updatePromptKind === "available" || appState.updatePromptKind === "ready"
  )),
  promptConfirmText: computed(() => {
    if (appState.updatePromptKind === "available") {
      return "下载更新";
    }
    if (appState.updatePromptKind === "ready") {
      return "立即重启更新";
    }
    if (appState.updatePromptKind === "error") {
      if (appState.updateErrorPhase === "download") {
        return "重试下载";
      }
      if (appState.updateErrorPhase === "install") {
        return "重试安装";
      }
      return "重新检查";
    }
    return "确定";
  }),
  promptCancelText: computed(() => {
    if (appState.updatePromptKind === "available") {
      return "暂不下载";
    }
    if (appState.updatePromptKind === "ready") {
      return "稍后";
    }
    if (appState.updatePromptKind === "error") {
      return "关闭";
    }
    return "取消";
  }),
  promptShowCancel: computed(() => ["available", "ready", "error"].includes(appState.updatePromptKind)),
});

export function getModelAdapterTestResultByID(adapterID) {
  const id = asString(adapterID);
  if (!id) {
    return null;
  }
  return appState.modelAdapterTestResults[id] ?? null;
}

export function getModelAdapterTestResult(adapter) {
  const normalized = normalizeModelAdapter(adapter);
  if (normalized.id && appState.modelAdapterTestResults[normalized.id]) {
    return appState.modelAdapterTestResults[normalized.id];
  }
  const requestHash = buildModelAdapterTestRequestHash(normalized);
  return Object.values(appState.modelAdapterTestResults).find((result) => result.requestHash === requestHash) ?? null;
}

export function isModelAdapterTestResultRunning(adapter) {
  return getModelAdapterTestResult(adapter)?.status === "running";
}

export function isModelAdapterTestResultStale(adapter, result) {
  if (!result || !result.requestHash) {
    return false;
  }
  return result.requestHash !== buildModelAdapterTestRequestHash(adapter);
}

export async function refreshModelAdapterTestResults() {
  const results = await getModelAdapterTestResults();
  applyModelAdapterTestResults(results);
  return Object.values(appState.modelAdapterTestResults);
}

export function startModelAdapterTest(adapter) {
  const normalized = normalizeModelAdapter(adapter);
  if (!shouldTestModelAdapterEndpoint(normalized)) {
    return Promise.reject(new Error(LOGICAL_ROUTING_RUNTIME_VERIFY_HINT));
  }
  const validationError = validateModelAdapters([normalized]);
  if (validationError) {
    return Promise.resolve(recordLocalModelAdapterTestFailure(normalized, validationError));
  }
  return testModelAdapter(normalized).then((rawResult) => {
    const result = normalizeModelAdapterTestResult(rawResult);
    if (result.adapterID) {
      appState.modelAdapterTestResults = {
        ...appState.modelAdapterTestResults,
        [result.adapterID]: result,
      };
    }
    return result;
  });
}

function recordLocalModelAdapterTestFailure(adapter, error) {
  const requestHash = buildModelAdapterTestRequestHash(adapter);
  const adapterID = asString(adapter.id) || `pending:${requestHash}`;
  const result = normalizeModelAdapterTestResult({
    adapterID,
    requestHash,
    status: "error",
    error: asString(error) || "模型测试失败",
  });
  appState.modelAdapterTestResults = {
    ...appState.modelAdapterTestResults,
    [result.adapterID]: result,
  };
  return result;
}

export async function runModelAdapterTest(adapter) {
  return startModelAdapterTest(adapter);
}

export async function refreshLoginItemStatus() {
  try {
    appState.loginItemStatus = await getLoginItemStatus();
  } catch (_error) {
    appState.loginItemStatus = "unsupported";
  }
}

export async function setLaunchAtLogin(enabled) {
  if (appState.loginItemBusy) {
    return { ok: false, error: "登录项操作正在进行，请稍后再试" };
  }
  appState.loginItemBusy = true;
  try {
    appState.loginItemStatus = await setLoginItemEnabled(enabled);
    return { ok: true, error: "" };
  } catch (error) {
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.loginItemBusy = false;
  }
}

export async function persistUserConfig() {
  const currentConfig = await loadPersistedUserConfig();
  return persistConfigPayload({
    ...currentConfig,
    observability: buildObservabilityConfigFromState(appState),
    modelAdapters: normalizeModelAdapters(appState.modelAdapters),
    routing: {
      mode: appState.routingMode,
    },
    homeMetrics: {
      ...currentConfig.homeMetrics,
      includeCacheWriteInHitRate: appState.includeCacheWriteInHitRate,
    },
    appearance: {
      theme: normalizeTheme(appState.appearanceTheme),
      palette: normalizePalette(appState.appearancePalette),
    },
    advertising: {
      enabled: asBoolean(appState.advertisingEnabled),
    },
    desktop: {
      exitOnWindowClose: asBoolean(appState.exitOnWindowClose),
      showDockIcon: asBoolean(appState.showDockIcon),
      hideWindowOnStartup: asBoolean(appState.hideWindowOnStartup),
    },
    updates: {
      checkOnStartup: asBoolean(appState.updateCheckOnStartup),
    },
    outboundProxy: appState.outboundProxy,
    gateway: {
      enabled: appState.gatewayEnabled,
      listenAddr: appState.gatewayListenAddr,
      tokenConfigured: appState.gatewayTokenConfigured,
      publicModels: collapseGatewayPublicModelsForPersist(
        appState.modelAdapters,
        appState.gatewayPublicModels,
      ),
    },
  });
}

export async function persistScopedUserConfig(scope) {
  return persistScopedConfig(scope);
}

export async function exportUserConfigToFile(path) {
  return exportUserConfigFile(path);
}

export async function importUserConfigFromFile(path) {
  if (appState.serviceRunning || appState.backendRunning || appState.proxyRunning) {
    throw new Error("服务运行中不能导入完整配置，请先停止服务");
  }
  if (appState.configSaving) {
    throw new Error("已有配置操作正在进行，请稍后再试");
  }
  appState.configSaving = true;
  try {
    const imported = normalizeConfig(await importUserConfigFile(path));
    applyConfigToState(imported);
    return imported;
  } finally {
    appState.configSaving = false;
  }
}

export async function readModelAdaptersForImportFromFile(path) {
  return asArray(await readModelAdaptersForImportFile(path));
}

export function applyImportedModelAdapters(source) {
  const current = normalizeModelAdapters(appState.modelAdapters);
  const incoming = normalizeModelAdapters(source);
  const merged = mergeImportedModelAdapters(current, incoming, {
    identityKey: buildModelAdapterIdentityKey,
  });
  if (!merged.ok) {
    return merged;
  }
  const error = validateModelAdapters(merged.adapters);
  if (error) {
    return {
      ok: false,
      error,
      adapters: current,
      added: 0,
      updated: 0,
    };
  }
  appState.modelAdapters = normalizeModelAdapters(merged.adapters);
  return {
    ok: true,
    error: "",
    added: merged.added,
    updated: merged.updated,
    adapters: appState.modelAdapters,
  };
}

export async function saveIncludeCacheWriteInHitRate(value) {
  if (appState.configSaving) {
    return { ok: false, error: "已有配置操作正在进行，请稍后再试" };
  }
  const previousValue = appState.includeCacheWriteInHitRate;
  const nextValue = asBoolean(value);
  appState.includeCacheWriteInHitRate = nextValue;
  appState.configSaving = true;
  try {
    await saveHomeMetrics(buildConfigPayloadFromState());
    const persisted = await loadPersistedUserConfig();
    applyConfigToState(persisted, { savedScope: "" });
    return { ok: true, error: "" };
  } catch (error) {
    appState.includeCacheWriteInHitRate = previousValue;
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.configSaving = false;
  }
}

export async function saveRoutingMode(mode) {
  const currentConfig = await loadPersistedUserConfig();
  return persistConfigPayload({
    ...currentConfig,
    routing: {
      mode: normalizeRouteMode(mode),
    },
  });
}

export async function reloadUserConfig(options = {}) {
  const config = await loadPersistedUserConfig();
  applyConfigToState(config, options);
  return config;
}

function rewriteAdapterFallbackChannelIDs(adapter, remap) {
  const map = remap && typeof remap === "object" ? remap : {};
  if (Object.keys(map).length === 0) {
    return adapter;
  }
  const rewrite = (value) => map[asString(value)] || asString(value);
  const fallback = normalizeProviderFallback(adapter.providerFallback);
  return {
    ...adapter,
    providerFallback: {
      ...fallback,
      primaryChannelID: rewrite(fallback.primaryChannelID),
      candidateChannelIDs: fallback.candidateChannelIDs.map(rewrite),
    },
  };
}

function applyChannelIDRemapToPageState(remap) {
  if (!remap || Object.keys(remap).length === 0) {
    return;
  }
  appState.modelAdapters = normalizeModelAdapters(appState.modelAdapters)
    .map((adapter) => rewriteAdapterFallbackChannelIDs(adapter, remap));
  appState.gatewayPublicModels = asArray(appState.gatewayPublicModels).map((item) => {
    const normalized = normalizeGatewayPublicModel(item);
    if (remap[normalized.targetAdapterID]) {
      normalized.targetAdapterID = remap[normalized.targetAdapterID];
    }
    return normalized;
  });
}

export async function saveModelAdapterAt(index, adapter) {
  if (appState.configSaving) {
    return { ok: false, error: "已有配置操作正在进行，请稍后再试" };
  }
  appState.configSaving = true;
  try {
    const targetInput = normalizeModelAdapter(adapter);
    const requestedID = asString(targetInput.id);
    const pageBefore = normalizeModelAdapters(appState.modelAdapters);
    if (requestedID) {
      const pageMatches = pageBefore.filter((item) => asString(item.id) === requestedID);
      if (pageMatches.length > 1) {
        return { ok: false, error: "页面存在重复的模型标识，无法唯一定位目标模型" };
      }
    }

    const currentConfig = await loadPersistedUserConfig();
    const diskAdapters = normalizeModelAdapters(currentConfig.modelAdapters);
    let diskTargetIndex = -1;
    if (requestedID) {
      const diskMatches = [];
      diskAdapters.forEach((item, itemIndex) => {
        if (asString(item.id) === requestedID) {
          diskMatches.push(itemIndex);
        }
      });
      if (diskMatches.length === 0) {
        return { ok: false, error: "目标模型配置已不存在，请刷新后重试" };
      }
      if (diskMatches.length > 1) {
        return { ok: false, error: "磁盘存在重复的模型标识，无法唯一定位目标模型" };
      }
      diskTargetIndex = diskMatches[0];
    }

    const mergedAdapters = diskTargetIndex >= 0
      ? diskAdapters.map((item, itemIndex) => (
          itemIndex === diskTargetIndex
            ? { ...targetInput, id: requestedID, sort: item.sort }
            : item
        ))
      : [
          ...diskAdapters,
          { ...targetInput, id: "", sort: diskAdapters.length + 1 },
        ];

    const normalized = normalizeConfig({
      ...currentConfig,
      modelAdapters: mergedAdapters,
    });
    const prepared = prepareModelAdaptersForPersist(
      normalized.modelAdapters,
      (adaptersWithIds) => validateModelAdapters(adaptersWithIds),
    );
    if (!prepared.ok) {
      return { ok: false, error: prepared.error };
    }
    const payload = serializeConfigPayload({
      ...normalized,
      modelAdapters: prepared.payloadAdapters,
    });
    await saveModelAdapters(payload);
    const persisted = await loadPersistedUserConfig();

    const targetKey = buildModelAdapterIdentityKey(targetInput);
    const persistedAdapters = normalizeModelAdapters(persisted.modelAdapters);
    const expectedIndex = diskTargetIndex >= 0 ? diskTargetIndex : persistedAdapters.length - 1;
    let savedTarget = persistedAdapters[expectedIndex] ?? null;
    if (!savedTarget || buildModelAdapterIdentityKey(savedTarget) !== targetKey) {
      const matches = persistedAdapters.filter((item) => buildModelAdapterIdentityKey(item) === targetKey);
      if (matches.length === 1) {
        savedTarget = matches[0];
      }
    }
    if (!savedTarget) {
      return { ok: false, error: "保存后未能定位目标模型，请刷新后重试" };
    }

    const savedAdapter = normalizeModelAdapter(savedTarget);
    const savedID = asString(savedAdapter.id);
    const remap = requestedID && savedID && requestedID !== savedID
      ? { [requestedID]: savedID }
      : {};
    const currentPage = normalizeModelAdapters(appState.modelAdapters);
    let pageTargetIndex = -1;
    if (requestedID) {
      const matches = [];
      currentPage.forEach((item, itemIndex) => {
        if (asString(item.id) === requestedID) {
          matches.push(itemIndex);
        }
      });
      if (matches.length === 1) {
        pageTargetIndex = matches[0];
      }
    } else {
      const hintIndex = Number.isInteger(index) && index >= 0 && index < currentPage.length ? index : -1;
      if (hintIndex >= 0 && asString(currentPage[hintIndex].id) === "") {
        pageTargetIndex = hintIndex;
      }
    }

    const nextPage = currentPage.map((item) => ({ ...item }));
    if (pageTargetIndex >= 0) {
      const previousSort = nextPage[pageTargetIndex].sort;
      nextPage[pageTargetIndex] = { ...savedAdapter, sort: previousSort };
    } else if (!requestedID) {
      pageTargetIndex = nextPage.length;
      nextPage.push({ ...savedAdapter, sort: nextPage.length + 1 });
    }
    appState.modelAdapters = normalizeModelAdapters(nextPage);
    applyChannelIDRemapToPageState(remap);

    savedConfigSectionSnapshots.models = JSON.stringify(persistedAdapters);
    const persistedGateway = normalizeGatewayConfig(persisted.gateway);
    savedConfigSectionSnapshots.gateway = snapshotGatewaySection({
      gatewayEnabled: persistedGateway.enabled,
      gatewayListenAddr: persistedGateway.listenAddr,
      gatewayPublicModels: persistedGateway.publicModels,
    });
    appState.lastAgentModelHash = asString(persisted.lastAgentModelHash);
    rememberSavedOutboundProxy(persisted.outboundProxy);

    return {
      ok: true,
      error: "",
      index: pageTargetIndex,
      adapter: savedAdapter,
    };
  } catch (error) {
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.configSaving = false;
  }
}

export async function fetchAvailableModelIDs(payload) {
  const source = payload && typeof payload === "object" ? payload : {};
  const credentialSource = normalizeCredentialSource(source.credentialSource);
  const result = await fetchModelAdapterModels({
    type: asString(source.type),
    baseURL: asString(source.baseURL),
    apiKey: isManagedCredentialSource(credentialSource) ? "" : asString(source.apiKey),
    credentialSource,
    customHeadersEnabled: asBoolean(source.customHeadersEnabled),
    customHeadersJSON: asString(source.customHeadersJSON),
    outboundProxy: normalizeOutboundProxy(source.outboundProxy),
  });
  return asArray(result?.models)
    .map((item) => asString(item))
    .filter(Boolean);
}

export function deleteModelAdapterAt(index) {
  const nextAdapters = normalizeModelAdapters(appState.modelAdapters);

  if (index < 0 || index >= nextAdapters.length) {
    return {
      ok: false,
      error: "模型配置不存在，无法删除",
    };
  }

  nextAdapters.splice(index, 1);
  appState.modelAdapters = normalizeModelAdapters(nextAdapters);
  return { ok: true, error: "" };
}

export async function saveModelAdapterOrder(adapterIDs) {
  const orderedIDs = asArray(adapterIDs)
    .map((item) => asString(item))
    .filter(Boolean);
  const currentConfig = await loadPersistedUserConfig();
  const currentAdapters = normalizeModelAdapters(currentConfig.modelAdapters);
  const adaptersByID = new Map(currentAdapters.map((adapter) => [adapter.id, adapter]));
  const uniqueIDs = new Set(orderedIDs);

  if (
    orderedIDs.length !== currentAdapters.length
    || uniqueIDs.size !== currentAdapters.length
    || orderedIDs.some((id) => !adaptersByID.has(id))
  ) {
    return {
      ok: false,
      error: "模型配置已发生变化，请刷新后重试",
    };
  }

  const nextAdapters = orderedIDs.map((id, index) => ({
    ...adaptersByID.get(id),
    sort: index + 1,
  }));
  return persistConfigPayload(
    {
      ...currentConfig,
      modelAdapters: nextAdapters,
    },
    { modelAdaptersOnly: true },
  );
}

function splitDisplayNameSeed(value) {
  const text = asString(value);
  const match = text.match(/^(.*?)(?:\s*[-+](\d+))?$/);
  if (!match) {
    return { base: text || "模型", number: 0 };
  }
  const base = asString(match[1]) || "模型";
  const number = match[2] ? Number(match[2]) : 0;
  return { base, number: Number.isFinite(number) ? number : 0 };
}

function buildNextDisplayName(existingAdapters, sourceName) {
  const { base } = splitDisplayNameSeed(sourceName);
  let next = 1;
  const taken = new Set(
    normalizeModelAdapters(existingAdapters)
      .map((adapter) => adapter.displayName)
      .filter(Boolean),
  );

  while (taken.has(`${base}-${next}`)) {
    next += 1;
  }
  return `${base}-${next}`;
}

export function duplicateModelAdapterAt(index) {
  const nextAdapters = normalizeModelAdapters(appState.modelAdapters);

  if (index < 0 || index >= nextAdapters.length) {
    return {
      ok: false,
      error: "模型配置不存在，无法复制",
    };
  }

  const source = normalizeModelAdapter(nextAdapters[index]);
  const duplicate = {
    ...source,
    id: "",
    displayName: buildNextDisplayName(nextAdapters, source.displayName || source.modelID || "模型"),
  };

  nextAdapters.splice(index + 1, 0, duplicate);
  appState.modelAdapters = normalizeModelAdapters(nextAdapters);
  return { ok: true, error: "" };
}

function normalizeLogCaptureStatus(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    enabled: asBoolean(raw.enabled),
    mode: asString(raw.mode) || "basic",
    sessionId: asString(raw.sessionId ?? raw.session_id),
    sessionPath: asString(raw.sessionPath ?? raw.session_path),
    logsRoot: asString(raw.logsRoot ?? raw.logs_root),
    payloadDegraded: asBoolean(raw.payloadDegraded ?? raw.payload_degraded),
    droppedEvents: Math.max(0, Math.round(asNumber(raw.droppedEvents ?? raw.dropped_events))),
    lastError: asString(raw.lastError ?? raw.last_error),
    quotaBlocked: asBoolean(raw.quotaBlocked ?? raw.quota_blocked),
    diagnosticEnabled: asBoolean(raw.diagnosticEnabled ?? raw.diagnostic_enabled),
    diagnosticDegraded: asBoolean(raw.diagnosticDegraded ?? raw.diagnostic_degraded),
    diagnosticDropped: Math.max(0, Math.round(asNumber(raw.diagnosticDropped ?? raw.diagnostic_dropped))),
    diagnosticLastError: asString(raw.diagnosticLastError ?? raw.diagnostic_last_error),
    appLogEnabled: asBoolean(raw.appLogEnabled ?? raw.app_log_enabled),
    appLogDegraded: asBoolean(raw.appLogDegraded ?? raw.app_log_degraded),
    appLogDropped: Math.max(0, Math.round(asNumber(raw.appLogDropped ?? raw.app_log_dropped))),
    appLogLastError: asString(raw.appLogLastError ?? raw.app_log_last_error),
  };
}

export async function syncLogCaptureStatus() {
  appState.logCaptureLoading = true;
  try {
    const status = normalizeLogCaptureStatus(await getLogCaptureStatus());
    appState.logCaptureStatus = status;
    return status;
  } finally {
    appState.logCaptureLoading = false;
  }
}

export async function clearClosedLogSessions() {
  if (appState.logCleanupRunning) {
    return { ok: false, error: "日志清理正在进行" };
  }
  appState.logCleanupRunning = true;
  try {
    const raw = await cleanupClosedLogSessions();
    await syncLogCaptureStatus();
    return {
      ok: true,
      error: "",
      removedSessions: Math.max(0, Math.round(asNumber(raw?.removedSessions ?? raw?.removed_sessions))),
      freedBytes: Math.max(0, Math.round(asNumber(raw?.freedBytes ?? raw?.freed_bytes))),
    };
  } catch (error) {
    return { ok: false, error: toUserError(error), removedSessions: 0, freedBytes: 0 };
  } finally {
    appState.logCleanupRunning = false;
  }
}

export async function clearAllManagedLogs() {
  if (appState.logClearRunning) {
    return { ok: false, error: "日志清空正在进行" };
  }
  appState.logClearRunning = true;
  try {
    const raw = await clearAllLogs();
    await syncLogCaptureStatus();
    return {
      ok: true,
      error: "",
      removedSessions: Math.max(0, Math.round(asNumber(raw?.removedSessions ?? raw?.removed_sessions))),
      removedShards: Math.max(0, Math.round(asNumber(raw?.removedShards ?? raw?.removed_shards))),
      freedBytes: Math.max(0, Math.round(asNumber(raw?.freedBytes ?? raw?.freed_bytes))),
      failedItems: Math.max(0, Math.round(asNumber(raw?.failedItems ?? raw?.failed_items))),
      collecting: Boolean(raw?.collecting),
      lastError: asString(raw?.lastError ?? raw?.last_error),
    };
  } catch (error) {
    return {
      ok: false,
      error: toUserError(error),
      removedSessions: 0,
      removedShards: 0,
      freedBytes: 0,
      failedItems: 0,
      collecting: false,
      lastError: "",
    };
  } finally {
    appState.logClearRunning = false;
  }
}

export async function syncServiceState() {
  const state = await getProxyState();
  applyProxyState(state);
  return state;
}

// 首页统计的多条查询各自持有序号：切换范围、刷新、重置会并发发起请求，
// 任何过期响应（成功/失败/finally）都不得写入共享状态或产生提示。
let homeMetricsSummarySeq = 0;
let homeMetricsReportSeq = 0;
let homeActivitySeq = 0;
let homeRecentSummarySeq = 0;

export async function syncHomeMetrics() {
  homeMetricsSummarySeq += 1;
  const seq = homeMetricsSummarySeq;
  const startedAt = Date.now();
  appState.homeMetricsLoading = true;
  try {
    const summary = await getHomeMetricsSummary();
    if (seq !== homeMetricsSummarySeq) {
      return {
        ok: true,
        error: "",
        stale: true,
      };
    }
    applyHomeMetrics(summary);
    return {
      ok: true,
      error: "",
    };
  } catch (error) {
    if (seq !== homeMetricsSummarySeq) {
      return {
        ok: false,
        error: "",
        stale: true,
      };
    }
    appState.homeMetricsError = toUserError(error);
    return {
      ok: false,
      error: appState.homeMetricsError,
    };
  } finally {
    if (seq === homeMetricsSummarySeq) {
      const elapsed = Date.now() - startedAt;
      if (elapsed < HOME_METRICS_MIN_LOADING_MS) {
        await delay(HOME_METRICS_MIN_LOADING_MS - elapsed);
      }
      // 等待最小 loading 期间可能有新请求启动；新请求拥有 loading 关闭权。
      if (seq === homeMetricsSummarySeq) {
        appState.homeMetricsLoading = false;
      }
    }
  }
}

export async function syncHomeMetricsReport(range = appState.homeMetricsRange) {
  homeMetricsReportSeq += 1;
  const seq = homeMetricsReportSeq;
  appState.homeMetricsReportLoading = true;
  appState.homeMetricsReportError = "";
  try {
    const report = normalizeHomeMetricsReport(await getHomeMetricsReport(range));
    if (seq !== homeMetricsReportSeq) {
      return {
        ok: true,
        error: "",
        stale: true,
        report: appState.homeMetricsReport,
      };
    }
    appState.homeMetricsRange = report.range;
    appState.homeMetricsReport = report;
    applyHomeMetrics(report.summary);
    return { ok: true, error: "", report };
  } catch (error) {
    if (seq !== homeMetricsReportSeq) {
      return {
        ok: false,
        error: "",
        stale: true,
        report: appState.homeMetricsReport,
      };
    }
    appState.homeMetricsReportError = toUserError(error);
    appState.homeMetricsReport = createEmptyHomeMetricsReport(
      asString(range) || appState.homeMetricsRange || "all",
    );
    return { ok: false, error: appState.homeMetricsReportError, report: appState.homeMetricsReport };
  } finally {
    if (seq === homeMetricsReportSeq) {
      appState.homeMetricsReportLoading = false;
    }
  }
}

// 首页活动网格（全部时间）独立于主报表与近期摘要，避免任何一条查询取消其它查询。
export async function syncHomeActivity() {
  homeActivitySeq += 1;
  const seq = homeActivitySeq;
  appState.homeActivityLoading = true;
  appState.homeActivityError = "";
  try {
    const report = normalizeHomeMetricsReport(await getHomeMetricsReport("all"));
    if (seq !== homeActivitySeq) {
      return { ok: true, error: "", stale: true };
    }
    appState.homeActivityDaily = report.daily;
    return { ok: true, error: "", daily: report.daily };
  } catch (error) {
    if (seq !== homeActivitySeq) {
      return { ok: false, error: "", stale: true };
    }
    appState.homeActivityDaily = [];
    appState.homeActivityError = toUserError(error);
    return { ok: false, error: appState.homeActivityError };
  } finally {
    if (seq === homeActivitySeq) {
      appState.homeActivityLoading = false;
    }
  }
}

// 首页近 30 天摘要（右栏成本）使用独立序号与状态。
export async function syncHomeRecentSummary() {
  homeRecentSummarySeq += 1;
  const seq = homeRecentSummarySeq;
  appState.homeRecentSummaryLoading = true;
  try {
    const report = normalizeHomeMetricsReport(await getHomeMetricsReport("30d"));
    if (seq !== homeRecentSummarySeq) {
      return { ok: true, error: "", stale: true };
    }
    appState.homeRecentSummary = normalizeHomeMetrics(report.summary);
    return { ok: true, error: "", summary: appState.homeRecentSummary };
  } catch (error) {
    if (seq !== homeRecentSummarySeq) {
      return { ok: false, error: "", stale: true };
    }
    appState.homeRecentSummary = {};
    return { ok: false, error: toUserError(error) };
  } finally {
    if (seq === homeRecentSummarySeq) {
      appState.homeRecentSummaryLoading = false;
    }
  }
}

function numberOrZero(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? number : 0;
}

function normalizeRequestListRow(row) {
  const source = row && typeof row === "object" ? row : {};
  const hitRate = source.cacheHitRate;
  return {
    at: asString(source.at),
    requestId: asString(source.requestId),
    conversationId: asString(source.conversationId),
    modelCallId: asString(source.modelCallId),
    requestModel: asString(source.requestModel),
    requestModelName: asString(source.requestModelName),
    provider: asString(source.provider),
    model: asString(source.model),
    inputTokens: numberOrZero(source.inputTokens),
    outputTokens: numberOrZero(source.outputTokens),
    cacheReadTokens: numberOrZero(source.cacheReadTokens),
    cacheWriteTokens: numberOrZero(source.cacheWriteTokens),
    cacheHitRate: typeof hitRate === "number" && Number.isFinite(hitRate) ? hitRate : null,
    ttftMs: numberOrZero(source.ttftMs),
    durationMs: numberOrZero(source.durationMs),
    statusCode: numberOrZero(source.statusCode),
    errorCategory: asString(source.errorCategory),
    status: asString(source.status),
  };
}

function normalizeRequestListResult(result) {
  const source = result && typeof result === "object" ? result : {};
  const summary = source.summary && typeof source.summary === "object" ? source.summary : {};
  const items = Array.isArray(source.items) ? source.items.map(normalizeRequestListRow) : [];
  return {
    items,
    total: numberOrZero(source.total),
    page: Math.max(1, Math.trunc(numberOrZero(source.page)) || 1),
    pageSize: Math.max(1, Math.trunc(numberOrZero(source.pageSize)) || appState.requestListPageSize),
    summary: {
      requests: numberOrZero(summary.requests),
      inputTokens: numberOrZero(summary.inputTokens),
      outputTokens: numberOrZero(summary.outputTokens),
      cacheReadTokens: numberOrZero(summary.cacheReadTokens),
      cacheWriteTokens: numberOrZero(summary.cacheWriteTokens),
    },
  };
}

// 快速切换筛选会并发发起查询；用序号丢弃过期响应，避免旧结果覆盖新结果或提前结束 loading。
let requestListSeq = 0;

export async function syncRequestList() {
  requestListSeq += 1;
  const seq = requestListSeq;
  appState.requestListLoading = true;
  appState.requestListError = "";
  try {
    const result = normalizeRequestListResult(await listRequests({
      range: appState.requestListRange,
      provider: appState.requestListProvider,
      model: appState.requestListModel,
      status: appState.requestListStatus,
      page: appState.requestListPage,
      pageSize: appState.requestListPageSize,
    }));
    if (seq !== requestListSeq) {
      return { ok: true, error: "", stale: true, result: appState.requestListResult };
    }
    appState.requestListResult = result;
    appState.requestListLoading = false;
    return { ok: true, error: "", result };
  } catch (error) {
    if (seq !== requestListSeq) {
      return { ok: false, error: "", stale: true, result: appState.requestListResult };
    }
    appState.requestListError = toUserError(error);
    appState.requestListLoading = false;
    return { ok: false, error: appState.requestListError, result: appState.requestListResult };
  }
}

export async function syncRequestListFilterOptions() {
  try {
    const options = await listRequestFilterOptions(appState.requestListRange);
    const source = options && typeof options === "object" ? options : {};
    appState.requestListOptions = {
      providers: Array.isArray(source.providers) ? source.providers.map(asString).filter(Boolean) : [],
      models: Array.isArray(source.models) ? source.models.map(asString).filter(Boolean) : [],
    };
  } catch (_error) {
    appState.requestListOptions = { providers: [], models: [] };
  }
}

// 任一筛选条件变化都回到第一页，避免停留在越界页看到空列表。
export async function updateRequestListFilters(patch = {}) {
  const source = patch && typeof patch === "object" ? patch : {};
  if ("range" in source) {
    appState.requestListRange = asString(source.range) || appState.requestListRange;
  }
  if ("provider" in source) {
    appState.requestListProvider = asString(source.provider);
  }
  if ("model" in source) {
    appState.requestListModel = asString(source.model);
  }
  if ("status" in source) {
    appState.requestListStatus = asString(source.status);
  }
  appState.requestListPage = 1;
  await syncRequestListFilterOptions();
  return syncRequestList();
}

export async function setRequestListPage(page) {
  appState.requestListPage = Math.max(1, Math.trunc(Number(page)) || 1);
  return syncRequestList();
}

export async function resetHomeMetrics() {
  if (appState.homeMetricsResetting) {
    return { ok: false, error: "统计重置正在进行" };
  }
  appState.homeMetricsResetting = true;
  try {
    await resetHomeMetricsSummary();
    const summary = await syncHomeMetrics();
    const report = await syncHomeMetricsReport();
    if (summary.stale || report.stale) {
      return {
        ok: true,
        error: "",
        stale: true,
        report: appState.homeMetricsReport,
      };
    }
    return report;
  } catch (error) {
    appState.homeMetricsError = toUserError(error);
    return {
      ok: false,
      error: appState.homeMetricsError,
    };
  } finally {
    appState.homeMetricsResetting = false;
  }
}

export async function startService() {
  if (appState.serviceBusy) {
    return { ok: false, error: "服务状态更新中，请稍后再试" };
  }
  if (isConfigSectionDirty("cursor")) {
    return { ok: false, error: "请先保存本页" };
  }
  appState.serviceBusy = true;
  try {
    let inspection = null;
    try {
      inspection = await inspectCursorProxyStart();
    } catch (_error) {
      inspection = null;
    }
    if (inspection?.manualAction) {
      await syncServiceState().catch(() => {});
      return { ok: false, error: inspection.message || "请手动退出 Cursor 后重试以应用配置" };
    }
    if (inspection?.needsRestart) {
      const confirmed = await confirmCursorRestartOnce();
      if (!confirmed) {
        return { ok: false, cancelled: true, error: "已取消，保持当前设置与运行状态" };
      }
      return await finishStartProxy(() => startProxyAfterRestartConfirm());
    }
    try {
      return await finishStartProxy(() => startProxyService());
    } catch (error) {
      if (errorHasCode(error, CURSOR_RESTART_CONFIRMATION_CODE)) {
        const confirmed = await confirmCursorRestartOnce();
        if (!confirmed) {
          await syncServiceState().catch(() => {});
          return { ok: false, cancelled: true, error: "已取消，保持当前设置与运行状态" };
        }
        return await finishStartProxy(() => startProxyAfterRestartConfirm());
      }
      throw error;
    }
  } catch (error) {
    await syncServiceState().catch(() => {});
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.serviceBusy = false;
  }
}

async function finishStartProxy(runner) {
  try {
    const state = await runner();
    applyProxyState(state);
    return { ok: true, error: "" };
  } catch (error) {
    await syncServiceState().catch(() => {});
    if (errorHasCode(error, CURSOR_LAUNCH_PARTIAL_CODE)) {
      return { ok: false, partial: true, error: toUserError(error) };
    }
    throw error;
  }
}

function confirmCursorRestartOnce() {
  return showModal({
    title: "重启 Cursor",
    content: "保存工作后重启 Cursor，以应用代理配置。",
    confirmText: "重启",
    cancelText: "取消",
  });
}

function errorHasCode(error, code) {
  return toUserError(error).includes(code);
}

export async function stopService() {
  if (appState.serviceBusy) {
    return { ok: false, error: "服务状态更新中，请稍后再试" };
  }
  appState.serviceBusy = true;
  try {
    const state = await stopProxyService();
    applyProxyState(state);
    return { ok: true, error: "" };
  } catch (error) {
    await syncServiceState().catch(() => {});
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.serviceBusy = false;
  }
}

export async function startGateway() {
  if (appState.gatewayBusy) {
    return { ok: false, error: "Gateway 状态更新中，请稍后再试" };
  }
  if (isConfigSectionDirty("gateway")) {
    return { ok: false, error: "请先保存本页" };
  }
  appState.gatewayBusy = true;
  try {
    const state = await startGatewayService();
    applyProxyState(state);
    return { ok: true, error: "" };
  } catch (error) {
    await syncServiceState().catch(() => {});
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.gatewayBusy = false;
  }
}

export async function stopGateway() {
  if (appState.gatewayBusy) {
    return { ok: false, error: "Gateway 状态更新中，请稍后再试" };
  }
  appState.gatewayBusy = true;
  try {
    const state = await stopGatewayService();
    applyProxyState(state);
    return { ok: true, error: "" };
  } catch (error) {
    await syncServiceState().catch(() => {});
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.gatewayBusy = false;
  }
}

export async function testGateway() {
  if (!appState.gatewayRunning) {
    return { ok: false, error: "Gateway 未运行" };
  }
  try {
    const result = await testGatewayService();
    return { ok: true, result, error: "" };
  } catch (error) {
    await syncServiceState().catch(() => {});
    return { ok: false, error: toUserError(error) };
  }
}

export async function toggleService() {
  if (appState.serviceRunning) {
    return stopService();
  }
  return startService();
}

export async function openLocalLogsDirectory() {
  await openLogsDirectory();
}

export async function openConfigWindow() {
  await openConfig();
}

export async function openModelConfigWindow() {
  await openModelConfig();
}

export async function checkForAppUpdates() {
  await checkForUpdates();
}

export function dismissUpdatePrompt() {
  appState.updatePromptVisible = false;
  appState.updatePromptBusy = false;
}

export async function confirmUpdatePrompt() {
  if (appState.updatePromptBusy) {
    return;
  }

  // error：按失败阶段直接重试，避免用户反复点“检查更新”
  if (appState.updatePromptKind === "error") {
    await retryFailedUpdateAction();
    return;
  }

  // idle：仅关闭提示
  if (!["available", "ready"].includes(appState.updatePromptKind)) {
    dismissUpdatePrompt();
    return;
  }

  appState.updatePromptBusy = true;
  try {
    if (appState.updatePromptKind === "available") {
      // 第一次确认：只下载，不安装
      await downloadAvailableUpdate();
      dismissUpdatePrompt();
      return;
    }
    // 第二次确认：重启安装
    await installReadyUpdate();
  } catch (error) {
    appState.updatePromptBusy = false;
    const message = toUserError(error);
    appState.updateError = message;
    openUpdatePrompt("error", { error: message });
  }
}

async function retryFailedUpdateAction() {
  const phase = asString(appState.updateErrorPhase) || "check";
  appState.updatePromptBusy = true;
  try {
    if (phase === "download") {
      await downloadAvailableUpdate();
      dismissUpdatePrompt();
      return;
    }
    if (phase === "install") {
      await installReadyUpdate();
      return;
    }
    await checkForUpdates();
    dismissUpdatePrompt();
  } catch (error) {
    appState.updatePromptBusy = false;
    const message = toUserError(error);
    appState.updateError = message;
    openUpdatePrompt("error", { error: message, phase });
  }
}

export function toUserError(error) {
  const message = extractErrorMessage(error);
  return message || GENERIC_SERVICE_ERROR;
}

export async function copyGatewayToken() {
  return copyGatewayTokenApi();
}

export async function rotateGatewayToken() {
  const token = await rotateGatewayTokenApi();
  appState.gatewayTokenConfigured = true;
  return token;
}

export async function bootstrapAppState() {
  try {
    await reloadUserConfig();
  } catch (_error) {
    // keep cached config if loading fails
  }
  await refreshModelAdapterTestResults().catch(() => {});
  try {
    appState.appVersion = await getAppVersion();
  } catch (_error) {
    appState.appVersion = "";
  }
  try {
    appState.platform = await getPlatform();
  } catch (_error) {
    appState.platform = "";
  }
  await refreshLoginItemStatus();
  await syncServiceState().catch(() => {});
  await syncHomeMetricsReport().catch(() => {});
}
