<script setup>
import GatewayCard from "@/components/GatewayCard.vue";
import SubscriptionAuthPanel from "@/components/SubscriptionAuthPanel.vue";
import CursorView from "@/views/CursorView.vue";
import UnsupportedClientPanel from "@/views/UnsupportedClientPanel.vue";
import { listSubscriptionAccounts } from "@/services/clientApi";
import { appState, configSectionDirty } from "@/state/appState";
import { groupModelsBySource } from "@/state/modelSourceGrouping";
import { normalizeSubscriptionAccountList } from "@/state/subscriptionAccounts";
import {
  accessRouteLocation,
  parseAccessClient,
} from "@/router/access";
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();

const activeClient = computed(() => parseAccessClient(route.query.client));

const SUBSCRIPTION_PROVIDERS = ["codex", "grok"];
const ACCOUNT_STATE_LABELS = {
  ready: "已连接",
  auth_required: "需要重新授权",
  quota_exhausted: "配额已用尽",
  pending: "等待授权",
  error: "异常",
  missing: "未配置",
};

const subscriptionAccounts = ref({ codex: [], grok: [] });
const subscriptionLoadState = ref({ codex: "idle", grok: "idle" });
let subscriptionLoadGeneration = 0;

async function loadSubscriptionAccounts() {
  const generation = ++subscriptionLoadGeneration;
  subscriptionLoadState.value = {
    ...subscriptionLoadState.value,
    ...Object.fromEntries(SUBSCRIPTION_PROVIDERS.map((provider) => [provider, "loading"])),
  };
  await Promise.all(SUBSCRIPTION_PROVIDERS.map(async (provider) => {
    try {
      const accounts = normalizeSubscriptionAccountList(await listSubscriptionAccounts(provider));
      if (generation !== subscriptionLoadGeneration) {
        return;
      }
      subscriptionAccounts.value = { ...subscriptionAccounts.value, [provider]: accounts };
      subscriptionLoadState.value = { ...subscriptionLoadState.value, [provider]: "ready" };
    } catch {
      if (generation !== subscriptionLoadGeneration) {
        return;
      }
      subscriptionLoadState.value = { ...subscriptionLoadState.value, [provider]: "error" };
    }
  }));
}

onMounted(loadSubscriptionAccounts);

watch(activeClient, (client) => {
  if (client === "codex" || client === "grok") {
    void loadSubscriptionAccounts();
  }
});

// 只读读取订阅账号；失败或尚未返回时不给状态点，避免把未知状态画成可用或失效。
function subscriptionRailState(provider) {
  const loadState = subscriptionLoadState.value[provider];
  if (loadState === "idle" || loadState === "loading") {
    return { status: "available", statusLabel: "", meta: "读取状态" };
  }
  if (loadState === "error") {
    return { status: "available", statusLabel: "", meta: "状态未知" };
  }
  const accounts = subscriptionAccounts.value[provider] || [];
  if (accounts.length === 0) {
    return { status: "stopped", statusLabel: "未配置", meta: "未配置" };
  }
  const account = accounts.find((item) => item.active) || accounts[0];
  const state = account.state;
  if (state === "ready") {
    return { status: "running", statusLabel: "已连接", meta: "已连接" };
  }
  if (state === "auth_required" || state === "error" || state === "quota_exhausted") {
    return {
      status: "error",
      statusLabel: ACCOUNT_STATE_LABELS[state],
      meta: ACCOUNT_STATE_LABELS[state],
    };
  }
  const stateLabel = ACCOUNT_STATE_LABELS[state] || "未配置";
  return { status: "stopped", statusLabel: stateLabel, meta: stateLabel };
}

const gatewayStatus = computed(() => {
  if (!appState.gatewayEnabled) {
    return "disabled";
  }
  if (appState.gatewayLastError && !appState.gatewayRunning) {
    return "error";
  }
  if (appState.gatewayRunning) {
    return "running";
  }
  return "stopped";
});

const cursorStatus = computed(() => {
  if (appState.serviceLastError && !appState.serviceRunning) {
    return "error";
  }
  if (appState.serviceRunning) {
    return "running";
  }
  return "stopped";
});

const gatewayMeta = computed(() => {
  if (!appState.gatewayEnabled) {
    return "Gateway · 未启用";
  }
  if (appState.gatewayRunning) {
    return "Gateway · 运行中";
  }
  return "Gateway · 已启用";
});

const cursorMeta = computed(() => {
  if (appState.serviceRunning) {
    return "深度集成 · 运行中";
  }
  return "深度集成 · 未启动";
});

function statusLabelOf(status) {
  if (status === "running") {
    return "运行中";
  }
  if (status === "error") {
    return "异常";
  }
  if (status === "disabled") {
    return "未启用";
  }
  return "未启动";
}

const clients = computed(() => {
  const codex = subscriptionRailState("codex");
  const grok = subscriptionRailState("grok");
  return [
    {
      id: "gateway",
      name: "共享入口",
      meta: gatewayMeta.value,
      status: gatewayStatus.value,
      statusLabel: statusLabelOf(gatewayStatus.value),
      supported: true,
      dirty: Boolean(configSectionDirty.gateway),
      icon: "icon-[mdi--web]",
      iconClass: "is-gateway",
    },
    {
      id: "cursor",
      name: "Cursor 接入",
      meta: cursorMeta.value,
      status: cursorStatus.value,
      statusLabel: statusLabelOf(cursorStatus.value),
      supported: true,
      dirty: Boolean(configSectionDirty.cursor),
      icon: "icon-[mdi--cursor-default-click-outline]",
      iconClass: "is-cursor",
    },
    {
      id: "codex",
      name: "ChatGPT 订阅",
      meta: codex.meta,
      status: codex.status,
      statusLabel: codex.statusLabel,
      supported: true,
      dirty: false,
      icon: "icon-[bxl--openai]",
      iconClass: "is-codex",
    },
    {
      id: "grok",
      name: "xAI 订阅",
      meta: grok.meta,
      status: grok.status,
      statusLabel: grok.statusLabel,
      supported: true,
      dirty: false,
      icon: "icon-[simple-icons--x]",
      iconClass: "is-grok",
    },
    {
      id: "anthropic",
      name: "Claude 订阅",
      meta: "暂不支持",
      status: "unsupported",
      statusLabel: "暂不支持",
      supported: false,
      dirty: false,
      icon: "icon-[logos--claude-icon]",
      iconClass: "is-anthropic",
    },
  ];
});

const clientGroups = computed(() => {
  const byID = new Map(clients.value.map((item) => [item.id, item]));
  return [
    {
      id: "outbound",
      title: "对外提供服务",
      note: "本工具把模型提供给别人使用。",
      items: [byID.get("gateway"), byID.get("cursor")],
    },
    {
      id: "sources",
      title: "接入模型来源",
      note: "给本工具提供模型，接入后出现在模型页。",
      items: [byID.get("codex"), byID.get("grok"), byID.get("anthropic")],
    },
  ];
});

const isConfigClient = computed(
  () => activeClient.value === "gateway" || activeClient.value === "cursor",
);

const sourceGroups = computed(() => groupModelsBySource(appState.modelAdapters));
const activeSourceGroup = computed(
  () => sourceGroups.value.find((group) => group.id === activeClient.value) || null,
);
const activeSourceCount = computed(() => activeSourceGroup.value?.count ?? 0);
const activeSourceLabel = computed(() => activeSourceGroup.value?.label ?? "");

const configSectionCopy = computed(() => (
  activeClient.value === "gateway"
    ? "共享入口的启用、监听地址与公开模型。"
    : "Cursor 接入的本地服务、路由与配置写入。"
));

function selectClient(client) {
  const next = parseAccessClient(client);
  const selected = clients.value.find((item) => item.id === next);
  if (!selected?.supported || next === activeClient.value) {
    return;
  }
  void router.replace(accessRouteLocation(next));
}
</script>

<template>
  <div class="page-shell page-shell--fill gap-3 text-[var(--color-text)]">
    <div class="page-title-row">
      <div class="page-title-block">
        <h2 class="page-title">接入中心</h2>
      </div>
    </div>

    <div class="access-split min-h-0 flex-1">
      <aside class="access-master" aria-label="接入方式">
        <div
          v-for="group in clientGroups"
          :key="group.id"
          class="access-rail-group"
        >
          <h2 class="type-section access-rail-title">{{ group.title }}</h2>
          <p class="access-rail-note">{{ group.note }}</p>
          <button
            v-for="item in group.items"
            :key="item.id"
            type="button"
            class="access-client"
            :class="activeClient === item.id ? 'is-active' : ''"
            :aria-pressed="activeClient === item.id"
            :disabled="!item.supported"
            :aria-disabled="!item.supported ? 'true' : undefined"
            :title="!item.supported ? item.meta : undefined"
            @click="selectClient(item.id)"
          >
            <span class="access-client-icon" :class="item.iconClass" aria-hidden="true">
              <span :class="item.icon" />
            </span>
            <span class="access-client-info">
              <span class="access-client-name">
                <span class="truncate">{{ item.name }}</span>
                <span
                  v-if="item.dirty"
                  class="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--color-warning-text)]"
                  aria-label="有未保存更改"
                />
              </span>
              <span class="access-client-meta truncate">{{ item.meta }}</span>
            </span>
            <span
              v-if="item.status !== 'available' && item.status !== 'unsupported'"
              class="status-pill is-dot"
              :class="{
                'is-ok': item.status === 'running',
                'is-err': item.status === 'error',
                'is-off': item.status !== 'running' && item.status !== 'error',
              }"
              :aria-label="item.statusLabel"
            >
              <i aria-hidden="true" />
            </span>
          </button>
          <div
            v-if="group.id === 'sources'"
            class="access-rail-readonly"
          >
            <span class="access-client-icon is-static" aria-hidden="true">API</span>
            <span class="access-client-info">
              <span class="access-client-name">
                <span class="truncate">API 密钥</span>
              </span>
              <span class="access-client-meta truncate">在模型页管理</span>
            </span>
            <RouterLink class="access-rail-link" to="/models">到模型页查看</RouterLink>
          </div>
        </div>
      </aside>

      <section
        class="access-detail min-h-0 overflow-hidden"
        :class="activeClient === 'cursor' ? 'is-embedded-pane' : ''"
        :aria-label="`${activeClient} 配置`"
      >
        <div v-if="isConfigClient" class="access-sections access-sections--fill">
          <section class="access-section access-section--fill">
            <div class="access-section-head">
              <span class="access-section-index type-num">01</span>
              <h2 class="access-section-title">配置</h2>
            </div>
            <p class="access-section-sub">{{ configSectionCopy }}</p>
            <div class="access-section-body access-section-body--fill">
              <GatewayCard v-if="activeClient === 'gateway'" />
              <CursorView v-else embedded />
            </div>
          </section>
        </div>

        <div v-else-if="activeClient === 'codex' || activeClient === 'grok'" class="access-sections">
          <section class="access-section">
            <div class="access-section-head">
              <span class="access-section-index type-num">01</span>
              <h2 class="access-section-title">账号</h2>
            </div>
            <p class="access-section-sub">凭据只保存在本机，不会上传。</p>
            <div class="access-section-body">
              <SubscriptionAuthPanel
                :key="activeClient"
                :provider="activeClient"
              />
            </div>
          </section>

          <section class="access-section">
            <div class="access-section-head">
              <span class="access-section-index type-num">02</span>
              <h2 class="access-section-title">模型关联</h2>
            </div>
            <p class="access-section-sub">
              订阅下模型在模型页按来源分组，新增/下线需在模型页确认。
            </p>
            <RouterLink class="access-section-link" to="/models">到模型页查看</RouterLink>
          </section>

          <section class="access-section">
            <div class="access-section-head">
              <span class="access-section-index type-num">03</span>
              <h2 class="access-section-title">已接入模型</h2>
            </div>
            <p v-if="activeSourceCount > 0" class="access-section-sub">
              {{ activeSourceLabel }} → {{ activeSourceCount }} 个模型
            </p>
            <p v-else class="access-section-sub">暂无模型</p>
          </section>
        </div>

        <UnsupportedClientPanel v-else :client="activeClient" />
      </section>
    </div>
  </div>
</template>
