<script setup>
import HomeTrendChart from "@/components/charts/HomeTrendChart.vue";
import RequestListPanel from "@/components/RequestListPanel.vue";
import {
  HOME_METRICS_RANGE_OPTIONS,
  isTrendEmpty,
} from "@/state/homeMetrics";
import { computed } from "vue";

const props = defineProps({
  report: { type: Object, required: true },
  range: { type: String, default: "24h" },
  view: { type: String, default: "trend" },
  loading: { type: Boolean, default: false },
  error: { type: String, default: "" },
  requestList: { type: Object, default: () => ({}) },
  requestOptions: { type: Object, default: () => ({ providers: [], models: [] }) },
  requestRange: { type: String, default: "today" },
  requestProvider: { type: String, default: "" },
  requestModel: { type: String, default: "" },
  requestStatus: { type: String, default: "" },
  requestLoading: { type: Boolean, default: false },
  requestError: { type: String, default: "" },
});

const emit = defineEmits([
  "retry",
  "range-change",
  "request-range-change",
  "request-provider-change",
  "request-model-change",
  "request-status-change",
  "request-previous-page",
  "request-next-page",
  "request-retry",
]);

const rangeOptions = HOME_METRICS_RANGE_OPTIONS;
const isRequestView = computed(() => props.view === "requests");
const panelTitle = computed(() => {
  if (props.view === "requests") {
    return "请求明细";
  }
  return "Token 使用趋势";
});
const granularityLabel = computed(() => (props.report?.granularity === "hour" ? "按小时" : "按日"));
const trendEmpty = computed(() => isTrendEmpty(props.report));

const emptyTrendText = computed(() => (
  props.report?.granularity === "hour" ? "暂无小时数据" : "暂无按日趋势"
));

const metaText = computed(() => {
  const parts = [`时间基准：${props.report?.timezone || "UTC"}`];
  if (props.report?.dataVersion) {
    parts.push(`dataVersion ${props.report.dataVersion}`);
  }
  return parts.join(" · ");
});

</script>

<template>
  <div>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <div class="flex flex-wrap items-center gap-2">
          <h3 class="card-title">{{ panelTitle }}</h3>
          <span
            v-if="view === 'trend'"
            class="status-pill is-info"
          >
            {{ granularityLabel }}
          </span>
        </div>
        <div v-if="!isRequestView" class="page-sub !mt-0">{{ metaText }}</div>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <div v-if="!isRequestView" class="seg" role="group" aria-label="时间范围">
          <button
            v-for="item in rangeOptions"
            :key="item.value"
            type="button"
            :class="range === item.value ? 'is-on' : ''"
            @click="emit('range-change', item.value)"
          >
            {{ item.label }}
          </button>
        </div>
      </div>
    </div>

    <RequestListPanel
      v-if="isRequestView"
      :result="requestList"
      :options="requestOptions"
      :range="requestRange"
      :provider="requestProvider"
      :model="requestModel"
      :status="requestStatus"
      :loading="requestLoading"
      :error="requestError"
      @range-change="emit('request-range-change', $event)"
      @provider-change="emit('request-provider-change', $event)"
      @model-change="emit('request-model-change', $event)"
      @status-change="emit('request-status-change', $event)"
      @retry="emit('request-retry')"
      @previous-page="emit('request-previous-page')"
      @next-page="emit('request-next-page')"
    />

    <div v-else>
      <div
        v-if="error"
        class="mt-3 flex items-center justify-between gap-3 rounded border border-[var(--color-error-border)] bg-[var(--color-error-bg)] px-3 py-2 text-xs text-[var(--color-error-text)]"
      >
        <span>{{ error }}</span>
        <button
          type="button"
          class="shrink-0 rounded-[6px] border border-[var(--color-error-border)] bg-[var(--color-surface)] px-2 py-1 text-xs text-[var(--color-error-text)] disabled:cursor-not-allowed disabled:opacity-55"
          :disabled="loading"
          @click="emit('retry')"
        >
          重试
        </button>
      </div>
      <div v-else-if="loading" class="mt-5 text-sm text-[var(--color-text-muted)]">加载中...</div>
      <div v-else-if="trendEmpty" class="mt-5 text-sm text-[var(--color-text-muted)]">{{ emptyTrendText }}</div>
      <div v-else class="mt-4">
        <HomeTrendChart :report="report" />
      </div>
    </div>
  </div>
</template>