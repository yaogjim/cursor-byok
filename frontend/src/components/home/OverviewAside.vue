<script setup>
import { computed, onMounted, ref } from "vue";
import Button from "@/components/ui/Button.vue";
import { listRequests, listSubscriptionAccounts } from "@/services/clientApi";
import { appState, toUserError } from "@/state/appState";
import {
  buildOverviewSubscriptionAccounts,
  formatOverviewResetLabel,
  OVERVIEW_RECENT_REQUEST_LIMIT,
  OVERVIEW_SUBSCRIPTION_PROVIDERS,
  takeOverviewRecentRequests,
} from "@/components/home/asideData";
import { formatRequestTime, requestModelLabel } from "@/utils/requestList";

const accounts = ref([]);
const recent = ref([]);
const error = ref("");
const loading = ref(false);
const activeModels = computed(() => (appState.modelAdapters || []).filter((model) => model.enabled));
const proxyAddress = computed(() => appState.netProxyHttps || appState.netProxyHttp || "");
async function refresh() {
  loading.value = true;
  error.value = "";
  const results = await Promise.allSettled([
    ...OVERVIEW_SUBSCRIPTION_PROVIDERS.map((provider) => listSubscriptionAccounts(provider)),
    listRequests({ range: "30d", page: 1, pageSize: OVERVIEW_RECENT_REQUEST_LIMIT }),
  ]);
  accounts.value = buildOverviewSubscriptionAccounts(
    OVERVIEW_SUBSCRIPTION_PROVIDERS.map((provider, index) => ({
      provider,
      value: results[index].status === "fulfilled" ? results[index].value : null,
    })),
  );
  const requests = results[OVERVIEW_SUBSCRIPTION_PROVIDERS.length];
  recent.value = requests.status === "fulfilled" ? takeOverviewRecentRequests(requests.value) : [];
  const failures = results.filter((item) => item.status === "rejected");
  if (failures.length) error.value = failures.map((item) => toUserError(item.reason)).join(" · ");
  loading.value = false;
}
onMounted(refresh);
</script>

<template>
  <section class="home-aside-section">
    <h3 class="type-section">订阅本周用量</h3>
    <p v-if="!accounts.length" class="home-muted">未连接</p>
    <div v-for="account in accounts" :key="`${account.provider}:${account.accountId}`" class="home-quota-row">
      <p>{{ account.provider }} · 已用 <span class="type-num">{{ account.usedPercent }}%</span></p>
      <p class="home-muted">{{ formatOverviewResetLabel(account.resetAt) }}</p>
    </div>
  </section>
  <section class="home-aside-section">
    <h3 class="type-section">最近请求 <small class="home-muted">近 30 天</small></h3>
    <p v-if="!recent.length" class="home-muted">{{ loading ? '加载中…' : '暂无请求' }}</p>
    <div v-for="(request, index) in recent" :key="request.requestId || index" class="home-recent-row">
      <span :class="['failed', 'error'].includes(request.status) ? 'home-request-error' : ''">{{ request.status || request.statusCode || '—' }}</span>
      <strong>{{ requestModelLabel(request) || request.model || '—' }}</strong>
      <span class="home-muted type-num">{{ formatRequestTime(request.at, '30d') }}</span>
    </div>
    <p v-if="error" class="home-request-error" role="status">{{ error }}</p>
    <Button class="btn-sm" :disabled="loading" @click="refresh">刷新右栏</Button>
  </section>
  <section class="home-aside-section">
    <h3 class="type-section">运行信息</h3>
    <dl class="home-runtime">
      <dt>系统代理</dt><dd>{{ appState.netProxyActive ? (appState.netProxyDescription || appState.netProxySource || '已启用') : '未启用' }}<br>{{ proxyAddress }}</dd>
      <dt>活跃模型</dt><dd>{{ activeModels.length }} 个<p v-for="model in activeModels" :key="model.id">{{ model.displayName || model.modelID || model.id }}</p></dd>
    </dl>
  </section>
</template>
