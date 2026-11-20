// 相对路径导入纯状态模块，保证可在 node 测试中直接加载（无 Vite 别名、无 window 依赖）。
import { normalizeSubscriptionAccount } from "../../state/subscriptionAccounts.js";
import { formatRequestTime } from "../../utils/requestList.js";

export const OVERVIEW_SUBSCRIPTION_PROVIDERS = ["codex", "grok"];
export const OVERVIEW_RECENT_REQUEST_LIMIT = 4;

function readAccountList(value) {
  if (Array.isArray(value)) {
    return value;
  }
  const accounts = value?.accounts;
  return Array.isArray(accounts) ? accounts : Array.isArray(value?.Accounts) ? value.Accounts : [];
}

function hasUsedPercent(raw) {
  if (!raw || typeof raw !== "object") {
    return false;
  }
  const rawPercent = raw.usedPercent ?? raw.UsedPercent;
  if (rawPercent === undefined || rawPercent === null || rawPercent === "") {
    return false;
  }
  return Number.isFinite(Number(rawPercent));
}

// entries: [{ provider, value }]，value 为该 provider 的 ListSubscriptionAccounts 原始返回。
export function buildOverviewSubscriptionAccounts(entries) {
  const list = Array.isArray(entries) ? entries : [];
  const accounts = [];
  for (const entry of list) {
    const provider = typeof entry?.provider === "string" ? entry.provider.trim() : "";
    for (const raw of readAccountList(entry?.value)) {
      if (!hasUsedPercent(raw)) {
        continue;
      }
      const account = normalizeSubscriptionAccount(raw);
      if (account.state !== "ready") {
        continue;
      }
      accounts.push({ ...account, provider: provider || account.provider });
    }
  }
  return accounts.sort((left, right) => Number(right.active) - Number(left.active));
}

// 与请求列表同一时间格式（MM-DD HH:mm，本地时间），避免浏览器区域设置造成口径不一致。
export function formatOverviewResetLabel(value) {
  const time = formatRequestTime(value, "30d");
  return time === "—" ? "重置时间未知" : `重置 ${time}`;
}

// 后端已按时间倒序返回；这里只做当页截取，不重排，避免掩盖真实顺序。
export function takeOverviewRecentRequests(value, limit = OVERVIEW_RECENT_REQUEST_LIMIT) {
  const items = Array.isArray(value?.items) ? value.items : Array.isArray(value) ? value : [];
  return items.slice(0, Math.max(0, Number(limit) || 0));
}
