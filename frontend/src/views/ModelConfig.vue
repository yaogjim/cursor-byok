<script setup>
import Button from "@/components/ui/Button.vue";
import Card from "@/components/ui/Card.vue";
import ContentModal from "@/components/ui/ContentModal.vue";
import Switch from "@/components/ui/Switch.vue";
import ModelAdapterTestCard from "@/components/ModelAdapterTestCard.vue";
import ModelEditor from "@/components/ModelEditor.vue";
import { useMessage } from "@/composables/useMessage";
import { showActionError } from "@/composables/useActionError";
import { showModal } from "@/composables/useModal";
import { useConfigTransfer } from "@/composables/useConfigTransfer";
import Sortable from "sortablejs";
import {
  appState,
  configSectionDirty,
  configSectionStatusText,
  createEmptyModelAdapter,
  deleteModelAdapterAt,
  duplicateModelAdapterAt,
  getModelAdapterTestResult,
  getModelAdapterTestResultByID,
  persistScopedUserConfig,
  reloadUserConfig,
  runModelAdapterTest,
  startModelAdapterTest,
  toUserError,
} from "@/state/appState";
import {
  LOGICAL_ROUTING_RUNTIME_VERIFY_HINT,
  selectAdaptersForEndpointTest,
} from "@/state/configProjection";
import {
  filterModelAdapters,
  modelProviderKey,
  modelProviderLabel,
  modelProviderMeta,
  modelProviderTabs,
} from "@/state/modelCatalog";
import {
  filterModels,
  groupModelsBySource,
  isModelSourceUnavailable,
  MODEL_SOURCES,
} from "@/state/modelSourceGrouping";
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

const BATCH_TEST_CONCURRENCY = 10;
const message = useMessage();

const typeTabs = computed(() => modelProviderTabs(appState.modelAdapters));

const viewAxis = ref("source");
const activeSource = ref("all");
const activeType = ref("all");
const searchQuery = ref("");
const layoutMode = ref("list");
const batchTesting = ref(false);
const batchStopping = ref(false);
const batchTotal = ref(0);
const batchCompleted = ref(0);
const editorOpen = ref(false);
const editorIndex = ref(-1);
const editorAdapter = ref(null);
const editorSession = ref(0);
const modelGrid = ref(null);
const modelList = ref(null);
const batchActiveCalls = new Set();
let batchStopRequested = false;
let sortable = null;

const filteredAdapters = computed(() => (
  filterModelAdapters(appState.modelAdapters, {
    type: activeType.value,
    query: searchQuery.value,
  })
));
// 来源 rail 的计数随搜索变化；搜索无命中时仍保留三个来源项。
const searchFilteredAdapters = computed(() => (
  filterModelAdapters(appState.modelAdapters, {
    type: "all",
    query: searchQuery.value,
  })
));
const sourceGroups = computed(() => groupModelsBySource(searchFilteredAdapters.value));
const railItems = computed(() => [
  { id: "all", label: "全部", count: searchFilteredAdapters.value.length },
  ...sourceGroups.value.map((group) => ({ id: group.id, label: group.label, count: group.count })),
]);
// 按厂商视图沿用原有平铺清单；按来源视图按 rail 选中项展示分组。
const displayedGroups = computed(() => {
  if (viewAxis.value === "vendor") {
    return [{ id: "vendor", label: "", count: filteredAdapters.value.length, models: filteredAdapters.value }];
  }
  if (activeSource.value === "all") {
    return sourceGroups.value.filter((group) => group.count > 0);
  }
  return sourceGroups.value.filter((group) => group.id === activeSource.value);
});
const hasVisibleModels = computed(() => (
  displayedGroups.value.some((group) => group.models.length > 0)
));
// 拖拽只服务全局顺序：按来源视图、厂商筛选与搜索状态下禁用。
const dragSortDisabled = computed(() => (
  appState.configSaving
  || batchTesting.value
  || Boolean(searchQuery.value.trim())
  || viewAxis.value !== "vendor"
  || activeType.value !== "all"
));
const filteredAdapterOrderKey = computed(() =>
  filteredAdapters.value.map((adapter) => adapter.id).join("\n"),
);
const batchButtonText = computed(() => {
  if (batchStopping.value) {
    return "停止中...";
  }
  if (!batchTesting.value) {
    return "全部测试";
  }
  return `停止测试 ${batchCompleted.value}/${batchTotal.value}`;
});
const endpointTestPlan = computed(() => selectAdaptersForEndpointTest(appState.modelAdapters));
const hasTestableModelAdapters = computed(() => endpointTestPlan.value.toTest.length > 0);
const testAllUnavailableText = computed(() => {
  if (hasTestableModelAdapters.value) {
    return "";
  }
  if ((appState.modelAdapters || []).length === 0) {
    return "当前没有可测试的物理模型";
  }
  return "当前没有可测试的物理渠道；逻辑路由 alias 自身不会调用虚拟 endpoint。";
});
const editorTitle = computed(() => (editorIndex.value >= 0 ? "编辑模型配置" : "新增模型配置"));
const modelsFooterStatus = computed(() => {
  const count = (appState.modelAdapters || []).length;
  return `${configSectionStatusText("models")} · 共 ${count} 个模型`;
});
const emptyStateText = computed(() => {
  if (searchQuery.value.trim()) {
    return "没有匹配当前搜索的模型。";
  }
  if (viewAxis.value === "source" && activeSource.value !== "all") {
    const label = MODEL_SOURCES.find((source) => source.id === activeSource.value)?.label;
    return `当前还没有配置任何「${label || activeSource.value}」模型。`;
  }
  return activeType.value === "all"
    ? "当前还没有配置任何模型。"
    : `当前还没有配置任何 ${modelProviderLabel(activeType.value)} 模型。`;
});

function sourceAvatar(id) {
  return { all: "全", codex: "C", grok: "X", static: "K" }[id] || "·";
}

watch(
  typeTabs,
  (tabs) => {
    if (
      activeType.value === "all"
      || tabs.some((tab) => tab.value === activeType.value && tab.count > 0)
    ) {
      return;
    }
    activeType.value = "all";
  },
  { immediate: true },
);


const {
  configTransferBusy,
  handleExportConfig,
  handleImportModelAdapters,
} = useConfigTransfer({ message, showActionError });

function maskSecret(value) {
  const text = String(value || "").trim();
  if (!text) {
    return "-";
  }
  if (text.length <= 8) {
    return `${"*".repeat(Math.max(text.length - 2, 0))}${text.slice(-2)}`;
  }
  return `${text.slice(0, 4)}****${text.slice(-4)}`;
}

function providerStyle(adapter) {
  return { "--provider-color": modelProviderMeta(adapter).color };
}

function formatHost(value) {
  const text = String(value || "").trim();
  if (!text) {
    return "-";
  }
  try {
    const parsed = new URL(text);
    return parsed.host || text;
  } catch {
    return text.replace(/^https?:\/\//, "");
  }
}

function openEditor(index = -1) {
  if (appState.configSaving || batchTesting.value) {
    return;
  }
  editorIndex.value = index;
  editorAdapter.value = index >= 0
    ? appState.modelAdapters[index]
    : {
        ...createEmptyModelAdapter(),
        type: activeType.value === "anthropic" ? "anthropic" : "openai",
      };
  editorSession.value += 1;
  editorOpen.value = true;
}

function closeEditor() {
  if (appState.configSaving) {
    return;
  }
  editorOpen.value = false;
}

function handleEditorSaved(adapter) {
  if (activeType.value !== "all" && adapter) {
    activeType.value = modelProviderKey(adapter);
  }
}

function destroySortable() {
  if (!sortable) {
    return;
  }
  sortable.destroy();
  sortable = null;
}

function syncSortable() {
  if (viewAxis.value !== "vendor") {
    destroySortable();
    return;
  }
  const element = layoutMode.value === "list" ? modelList.value : modelGrid.value;
  if (!element) {
    destroySortable();
    return;
  }
  if (!sortable || sortable.el !== element) {
    destroySortable();
    sortable = Sortable.create(element, {
      animation: 160,
      dataIdAttr: "data-model-id",
      draggable: ".model-sort-item",
      handle: ".model-sort-handle",
      ghostClass: "opacity-40",
      chosenClass: "!border-[#10AD5D]",
      dragClass: "cursor-grabbing",
      onEnd: (event) => {
        void handleModelSort(event);
      },
    });
  }
  sortable.option(
    "disabled",
    dragSortDisabled.value,
  );
  sortable.sort(filteredAdapters.value.map((adapter) => adapter.id), false);
}

function handleModelSort(event) {
  const oldIndex = event.oldDraggableIndex ?? event.oldIndex;
  const newIndex = event.newDraggableIndex ?? event.newIndex;
  if (
    !Number.isInteger(oldIndex)
    || !Number.isInteger(newIndex)
    || oldIndex === newIndex
  ) {
    syncSortable();
    return;
  }

  const reorderedTypeAdapters = filteredAdapters.value.slice();
  const [movedAdapter] = reorderedTypeAdapters.splice(oldIndex, 1);
  if (!movedAdapter || newIndex < 0 || newIndex > reorderedTypeAdapters.length) {
    syncSortable();
    return;
  }
  reorderedTypeAdapters.splice(newIndex, 0, movedAdapter);

  const previousAdapters = appState.modelAdapters.slice();
  let nextAdapters = reorderedTypeAdapters;
  if (activeType.value !== "all") {
    let typeIndex = 0;
    nextAdapters = previousAdapters.map((adapter) => {
      if (modelProviderKey(adapter) !== activeType.value) {
        return adapter;
      }
      const nextAdapter = reorderedTypeAdapters[typeIndex];
      typeIndex += 1;
      return nextAdapter;
    });
  }
  nextAdapters = nextAdapters
    .map((adapter, index) => ({
      ...adapter,
      sort: index + 1,
    }));

  appState.modelAdapters = nextAdapters;
  void nextTick().then(syncSortable);
}

watch(
  () => [
    modelGrid.value,
    modelList.value,
    layoutMode.value,
    viewAxis.value,
    activeType.value,
    searchQuery.value,
    filteredAdapterOrderKey.value,
    appState.configSaving,
    batchTesting.value,
  ],
  () => {
    void nextTick().then(syncSortable);
  },
  { flush: "post" },
);

async function handleDeleteModelAdapter(index) {
  if (appState.configSaving || batchTesting.value) {
    return;
  }
  const target = appState.modelAdapters[index];
  if (!target) {
    showActionError("删除失败", "模型配置不存在，无法删除");
    return;
  }
  const confirmed = await showModal({
    title: "删除模型配置",
    content: `确定删除「${target.displayName || target.modelID || "模型"}」吗？删除后需要保存本页才会写入配置。`,
    confirmText: "删除",
    cancelText: "取消",
  });
  if (!confirmed) {
    return;
  }
  const result = deleteModelAdapterAt(index);
  if (!result.ok) {
    showActionError("删除失败", result.error);
  }
}

function setAdapterEnabled(adapter, enabled) {
  if (!adapter || appState.configSaving || batchTesting.value) {
    return;
  }
  adapter.enabled = Boolean(enabled);
}

function handleDuplicateModelAdapter(index) {
  if (appState.configSaving || batchTesting.value) {
    return;
  }
  const target = appState.modelAdapters[index];
  if (!target) {
    showActionError("复制失败", "模型配置不存在，无法复制");
    return;
  }
  const result = duplicateModelAdapterAt(index);
  if (!result.ok) {
    showActionError("复制失败", result.error);
  }
}

async function handleSavePage() {
  const result = await persistScopedUserConfig("models");
  if (!result.ok) {
    showActionError("保存失败", result.error);
    return;
  }
  message("本页配置已保存", { tone: "success" });
}

async function handleReloadPage() {
  try {
    await reloadUserConfig({ modelAdaptersOnly: true });
  } catch (error) {
    showActionError("重新加载失败", toUserError(error));
  }
}

function getAdapterTestResult(adapter) {
  return getModelAdapterTestResult(adapter) || getModelAdapterTestResultByID(adapter?.id);
}

function adapterEndpoint(adapter) {
  if (adapter?.type === "openai") {
    return adapter.openAIEndpoint || "/v1/responses";
  }
  return formatHost(adapter?.baseURL);
}

function testStatusMeta(adapter) {
  const result = getAdapterTestResult(adapter);
  const status = String(result?.status || "").trim().toLowerCase();
  if (status === "running") {
    return { label: "测试中", tone: "info" };
  }
  if (status === "success") {
    return { label: result?.summaryText || "通过", tone: "ok" };
  }
  if (status === "error") {
    return { label: result?.summaryText || "失败", tone: "err" };
  }
  return { label: "未测试", tone: "off" };
}

function isAdapterTesting(adapter) {
  return getAdapterTestResult(adapter)?.status === "running";
}

async function handleTestModelAdapter(adapter) {
  if (batchTesting.value) {
    return;
  }
  const plan = selectAdaptersForEndpointTest([adapter]);
  if (plan.skippedLogical.length) {
    message(LOGICAL_ROUTING_RUNTIME_VERIFY_HINT);
    return;
  }
  try {
    await runModelAdapterTest(plan.toTest[0] ?? adapter);
  } catch (_error) {
    // 失败结果会通过事件同步到界面，这里不再额外弹窗打断用户。
  }
}

async function stopBatchTesting() {
  if (!batchTesting.value || batchStopping.value) {
    return;
  }
  batchStopRequested = true;
  batchStopping.value = true;
  await Promise.allSettled(Array.from(batchActiveCalls));
}

async function handleTestAllModelAdapters() {
  if (batchTesting.value) {
    await stopBatchTesting();
    return;
  }
  editorOpen.value = false;
  const snapshot = appState.modelAdapters.slice();
  const plan = selectAdaptersForEndpointTest(snapshot);
  const adapters = plan.toTest.slice();
  if (adapters.length === 0) {
    message(testAllUnavailableText.value);
    return;
  }
  batchStopRequested = false;
  batchTesting.value = true;
  batchStopping.value = false;
  batchTotal.value = adapters.length;
  batchCompleted.value = 0;
  let nextIndex = 0;
  try {
    const workers = Array.from({ length: Math.min(BATCH_TEST_CONCURRENCY, adapters.length) }, async () => {
      while (!batchStopRequested) {
        const currentIndex = nextIndex;
        nextIndex += 1;
        if (currentIndex >= adapters.length) {
          return;
        }
        const adapter = adapters[currentIndex];
        const call = startModelAdapterTest(adapter);
        batchActiveCalls.add(call);
        try {
          await call;
        } catch (_error) {
          // 单个失败结果由卡片自行展示，这里继续后续测试。
        } finally {
          batchActiveCalls.delete(call);
          batchCompleted.value += 1;
        }
      }
    });
    await Promise.allSettled(workers);
  } finally {
    batchActiveCalls.clear();
    batchStopRequested = false;
    batchTesting.value = false;
    batchStopping.value = false;
  }
}

onMounted(async () => {
  await reloadUserConfig({ modelAdaptersOnly: true }).catch(() => { });
  await nextTick();
  syncSortable();
});

onBeforeUnmount(() => {
  void stopBatchTesting();
  destroySortable();
});
</script>

<template>
  <div class="page-shell page-shell--fill gap-3 text-[var(--color-text)]">
    <div class="page-title-row">
      <div class="page-title-block">
        <h2 class="page-title">模型管理</h2>
      </div>
    </div>

    <Card :padded="false" class="compact-card min-h-0 flex-1">
      <div class="ui-card-body shrink-0 pb-3">
        <div class="page-toolbar">
          <label class="search-field">
            <span class="icon icon-[mdi--magnify]" aria-hidden="true" />
            <input
              v-model="searchQuery"
              type="search"
              class="h-8 w-full rounded-[8px] border border-[var(--color-border)] bg-[var(--color-surface)] pr-3 text-sm text-[var(--color-text)] outline-none placeholder:text-[var(--color-text-muted)] focus:border-[var(--color-primary)]"
              placeholder="搜索别名、上游 ID 或端点"
              aria-label="搜索模型"
            >
          </label>
          <div class="center-row spread flex-wrap gap-2">
            <div class="model-sync-control">
              <Button
                variant="default"
                class="btn-sm"
                disabled
                aria-disabled="true"
                disabled-reason="检查更新 · 计划中"
              >
                检查更新
              </Button>
              <span class="model-planned-badge">计划中</span>
            </div>
            <Button
              variant="default"
              class="btn-sm"
              :disabled="appState.configSaving || batchTesting || configTransferBusy"
              title="导入模型配置"
              @click="handleImportModelAdapters"
            >
              导入
            </Button>
            <Button
              variant="default"
              class="btn-sm"
              :disabled="appState.configSaving || batchTesting || configTransferBusy"
              title="导出完整配置"
              @click="handleExportConfig"
            >
              导出
            </Button>
            <Button
              variant="default"
              class="btn-sm"
              :disabled="appState.configSaving || configTransferBusy || (!batchTesting && !hasTestableModelAdapters)"
              :title="batchTesting ? '停止后续测试' : (hasTestableModelAdapters ? '测试当前全部模型草稿' : testAllUnavailableText)"
              @click="handleTestAllModelAdapters"
            >
              {{ batchButtonText }}
            </Button>
            <Button variant="primary" class="btn-sm" :disabled="appState.configSaving || batchTesting || configTransferBusy" @click="openEditor()">
              <span class="icon-[mdi--plus] text-[14px]" aria-hidden="true" />
              新增模型
            </Button>
          </div>
        </div>

        <div class="mt-3 flex flex-wrap items-center gap-2">
          <div class="seg" role="group" aria-label="分组维度">
            <button
              type="button"
              :aria-pressed="viewAxis === 'source'"
              :class="viewAxis === 'source' ? 'is-on' : ''"
              @click="viewAxis = 'source'"
            >
              按来源
            </button>
            <button
              type="button"
              :aria-pressed="viewAxis === 'vendor'"
              :class="viewAxis === 'vendor' ? 'is-on' : ''"
              @click="viewAxis = 'vendor'"
            >
              按厂商
            </button>
          </div>
          <div v-if="viewAxis === 'vendor'" class="seg min-w-0 overflow-x-auto" role="tablist" aria-label="按提供商筛选">
            <button
              v-for="tab in typeTabs"
              :key="tab.value"
              type="button"
              role="tab"
              :aria-selected="activeType === tab.value"
              :class="activeType === tab.value ? 'is-on' : ''"
              @click="activeType = tab.value"
            >
              <span
                v-if="tab.value !== 'all'"
                class="model-provider-dot"
                :style="{ '--provider-color': tab.color }"
                aria-hidden="true"
              />
              {{ tab.label }}
              <span class="opacity-55">{{ tab.count }}</span>
            </button>
          </div>
          <div class="seg spread ml-auto" role="group" aria-label="模型视图">
            <button
              type="button"
              title="列表视图"
              aria-label="列表视图"
              :aria-pressed="layoutMode === 'list'"
              :class="layoutMode === 'list' ? 'is-on' : ''"
              @click="layoutMode = 'list'"
            >
              <span class="icon-[mdi--format-list-bulleted] text-[14px]" aria-hidden="true" />
            </button>
            <button
              type="button"
              title="栅格视图"
              aria-label="栅格视图"
              :aria-pressed="layoutMode === 'grid'"
              :class="layoutMode === 'grid' ? 'is-on' : ''"
              @click="layoutMode = 'grid'"
            >
              <span class="icon-[mdi--view-grid-outline] text-[14px]" aria-hidden="true" />
            </button>
          </div>
        </div>
      </div>

      <div class="model-layout" :class="{ 'model-layout--single': viewAxis === 'vendor' }">
        <nav v-if="viewAxis === 'source'" class="model-rail" aria-label="按来源筛选">
          <h3 class="type-kicker">来源</h3>
          <button
            v-for="item in railItems"
            :key="item.id"
            type="button"
            class="model-rail-item"
            :class="activeSource === item.id ? 'is-on' : ''"
            :aria-pressed="activeSource === item.id"
            @click="activeSource = item.id"
          >
            <span class="model-rail-avatar" aria-hidden="true">{{ sourceAvatar(item.id) }}</span>
            <span class="model-rail-name">{{ item.label }} <b class="type-num">{{ item.count }}</b></span>
          </button>
        </nav>
        <div class="model-main">
          <div
            v-if="!hasVisibleModels"
            class="compact-card-body flex items-center justify-center text-sm text-[var(--color-text-secondary)]"
          >
            {{ emptyStateText }}
          </div>
          <div
            v-else
            class="compact-card-body compact-card-body--flush"
            :class="layoutMode === 'grid' ? '!p-4' : ''"
          >
            <div v-show="layoutMode === 'list'">
              <div v-if="viewAxis === 'vendor'" class="model-row model-head" aria-hidden="true">
                <div>别名 / 上游 ID</div>
                <div>提供商</div>
                <div>测试状态</div>
                <div>端点</div>
                <div>操作</div>
              </div>
              <div :key="`list-${viewAxis}`" ref="modelList">
                <template v-for="group in displayedGroups" :key="group.id">
                  <div v-if="viewAxis === 'source'" class="model-group-head">
                    <h3 class="model-group-title">{{ group.label }}</h3>
                    <span class="model-group-count type-num">{{ group.count }} 个</span>
                    <span
                      v-if="isModelSourceUnavailable(group.models, appState.modelAdapterTestResults)"
                      class="model-group-warning"
                      role="status"
                    >不可用 · 请在接入页确认凭据</span>
                  </div>
                  <div
                    v-for="adapter in group.models"
                    :key="adapter.id || `${adapter.baseURL}-${adapter.modelID}-${adapter.displayName}`"
                    class="model-row model-sort-item group"
                    :class="adapter.enabled === false ? 'opacity-55' : ''"
                    :data-model-id="adapter.id"
                  >
                    <div class="flex min-w-0 items-start gap-2">
                      <button
                        type="button"
                        class="model-sort-handle mt-0.5 center-row h-[28px] w-[28px] shrink-0 touch-none cursor-grab justify-center rounded-[6px] text-[var(--color-text-muted)] outline-none hover:bg-[var(--color-surface-muted)] hover:text-[var(--color-text)] disabled:cursor-not-allowed disabled:opacity-30"
                        :disabled="dragSortDisabled"
                        aria-label="拖拽排序"
                        title="拖拽排序"
                        @click.stop
                      >
                        <span class="icon-[icon-park-outline--drag] text-[18px]" />
                      </button>
                      <Switch
                        standalone
                        compact
                        label="启用模型"
                        :show-state="false"
                        :enabled="adapter.enabled !== false"
                        :disabled="appState.configSaving || batchTesting"
                        @change="setAdapterEnabled(adapter, $event)"
                      />
                      <div class="min-w-0">
                        <div class="truncate font-semibold">{{ adapter.displayName }}</div>
                        <div class="truncate font-mono text-[11px] text-[var(--color-text-muted)]">{{ adapter.modelID }}</div>
                      </div>
                    </div>
                    <div
                      class="model-provider-chip"
                      :style="providerStyle(adapter)"
                    >
                      <i aria-hidden="true" />
                      {{ modelProviderMeta(adapter).label }}
                    </div>
                    <div>
                      <span
                        class="inline-flex h-[26px] items-center rounded-full px-2.5 text-[11px] font-semibold"
                        :class="{
                          'bg-[var(--color-success-bg)] text-[var(--color-success-text)]': testStatusMeta(adapter).tone === 'ok',
                          'bg-[var(--color-error-bg)] text-[var(--color-error-text)]': testStatusMeta(adapter).tone === 'err',
                          'bg-[var(--color-info-bg)] text-[var(--color-info-text)]': testStatusMeta(adapter).tone === 'info',
                          'bg-[var(--color-surface-muted)] text-[var(--color-text-muted)]': testStatusMeta(adapter).tone === 'off',
                        }"
                      >
                        {{ testStatusMeta(adapter).label }}
                      </span>
                    </div>
                    <div>
                      <span class="rounded-[6px] bg-[var(--color-surface-muted)] px-2 py-0.5 font-mono text-[11px] text-[var(--color-text-secondary)]">
                        {{ adapterEndpoint(adapter) }}
                      </span>
                    </div>
                    <div class="center-row flex-nowrap justify-end gap-1">
                      <Button
                        variant="default"
                        class="btn-sm"
                        :disabled="appState.configSaving || batchTesting || isAdapterTesting(adapter)"
                        @click="handleTestModelAdapter(adapter)"
                      >
                        {{ isAdapterTesting(adapter) ? "测试中..." : "测试" }}
                      </Button>
                      <Button variant="default" class="btn-sm" :disabled="appState.configSaving || batchTesting" @click="openEditor(appState.modelAdapters.indexOf(adapter))">编辑</Button>
                      <Button variant="text" class="btn-sm" :disabled="appState.configSaving || batchTesting" @click="handleDuplicateModelAdapter(appState.modelAdapters.indexOf(adapter))">复制</Button>
                      <Button variant="text" class="btn-sm !text-[var(--color-error-text)]" :disabled="appState.configSaving || batchTesting" @click="handleDeleteModelAdapter(appState.modelAdapters.indexOf(adapter))">删除</Button>
                    </div>
                  </div>
                </template>
              </div>
            </div>

            <div
              :key="`grid-${viewAxis}`"
              v-show="layoutMode === 'grid'"
              ref="modelGrid"
              class="grid gap-4 pb-1 [grid-template-columns:repeat(auto-fill,minmax(280px,1fr))]"
            >
              <template v-for="group in displayedGroups" :key="group.id">
                <div v-if="viewAxis === 'source'" class="model-group-head model-group-head--grid">
                  <h3 class="model-group-title">{{ group.label }}</h3>
                  <span class="model-group-count type-num">{{ group.count }} 个</span>
                  <span
                    v-if="isModelSourceUnavailable(group.models, appState.modelAdapterTestResults)"
                    class="model-group-warning"
                    role="status"
                  >不可用 · 请在接入页确认凭据</span>
                </div>
                <Card
                  v-for="adapter in group.models"
                  :key="adapter.id || `${adapter.baseURL}-${adapter.modelID}-${adapter.displayName}`"
                  class="model-card model-sort-item group relative flex flex-col"
                  :class="adapter.enabled === false ? 'opacity-55' : ''"
                  :data-model-id="adapter.id"
                >
                  <button
                    type="button"
                    class="model-sort-handle absolute left-2 top-2 z-10 center-row h-[30px] w-[30px] shrink-0 touch-none cursor-grab justify-center rounded-[6px] border border-transparent bg-transparent text-transparent opacity-0 outline-none transition-[opacity,color,border-color,background-color] focus-visible:border-[#10AD5D] focus-visible:bg-[#333333] focus-visible:text-white focus-visible:opacity-100 active:cursor-grabbing group-hover:border-[#454545] group-hover:bg-[#333333] group-hover:text-white group-hover:opacity-100 disabled:cursor-not-allowed disabled:opacity-30"
                    :disabled="dragSortDisabled"
                    aria-label="拖拽排序"
                    title="拖拽排序"
                    @click.stop
                  >
                    <span class="icon-[icon-park-outline--drag] text-[20px]" />
                  </button>
                  <div class="model-card-body flex flex-1 flex-col gap-2.5">
                    <div class="flex items-start justify-between gap-3">
                      <div class="min-w-0 flex-1">
                        <div class="truncate text-base font-bold text-[var(--color-text)]" :title="adapter.displayName">{{ adapter.displayName }}</div>
                        <div class="mt-0.5 truncate text-[11.5px] text-[var(--color-text-muted)]" :title="adapter.modelID">{{ adapter.modelID }}</div>
                      </div>
                      <Switch
                        standalone
                        compact
                        label="启用模型"
                        :show-state="false"
                        :enabled="adapter.enabled !== false"
                        :disabled="appState.configSaving || batchTesting"
                        @change="setAdapterEnabled(adapter, $event)"
                      />
                    </div>

                    <div class="flex min-w-0 items-center justify-between gap-2">
                      <span
                        class="model-provider-chip"
                        :style="providerStyle(adapter)"
                      >
                        <i aria-hidden="true" />
                        <span>{{ modelProviderMeta(adapter).label }}</span>
                      </span>
                      <span
                        class="truncate whitespace-nowrap rounded-[6px] bg-[var(--color-surface-muted)] px-2 py-0.5 font-mono text-[11px] text-[var(--color-text-secondary)]"
                        :title="adapterEndpoint(adapter)"
                      >
                        {{ adapterEndpoint(adapter) }}
                      </span>
                    </div>

                    <ModelAdapterTestCard
                      inline
                      title="测试"
                      empty-text="未测试"
                      :result="getAdapterTestResult(adapter)"
                    />
                  </div>

                  <div class="model-card-foot center-row shrink-0 justify-end gap-1.5 border-t border-[var(--color-border)]">
                    <Button
                      variant="default"
                      class="btn-sm"
                      :disabled="appState.configSaving || batchTesting || isAdapterTesting(adapter)"
                      @click="handleTestModelAdapter(adapter)"
                    >
                      {{ isAdapterTesting(adapter) ? "测试中..." : "测试" }}
                    </Button>
                    <Button variant="default" class="btn-sm" :disabled="appState.configSaving || batchTesting" @click="openEditor(appState.modelAdapters.indexOf(adapter))">编辑</Button>
                    <Button variant="text" class="btn-sm" :disabled="appState.configSaving || batchTesting" @click="handleDuplicateModelAdapter(appState.modelAdapters.indexOf(adapter))">复制</Button>
                    <Button variant="text" class="btn-sm !text-[var(--color-error-text)]" :disabled="appState.configSaving || batchTesting"
                      @click="handleDeleteModelAdapter(appState.modelAdapters.indexOf(adapter))">删除</Button>
                  </div>
                </Card>
              </template>
            </div>
          </div>
        </div>
      </div>
      <div class="config-action-bar">
        <span
          class="config-action-status"
          :class="configSectionDirty.models ? 'is-dirty' : ''"
        >
          {{ modelsFooterStatus }}
        </span>
        <div class="config-action-buttons spread">
          <Button
            variant="text"
            class="btn-sm"
            :disabled="appState.configSaving || batchTesting || configTransferBusy"
            @click="handleReloadPage"
          >
            重新加载
          </Button>
          <Button
            v-if="configSectionDirty.models"
            variant="primary"
            class="btn-sm"
            :disabled="appState.configSaving || batchTesting || configTransferBusy"
            @click="handleSavePage"
          >
            {{ appState.configSaving ? "保存中..." : "保存模型配置" }}
          </Button>
        </div>
      </div>
    </Card>
  </div>

  <ContentModal
    :open="editorOpen"
    :title="editorTitle"
    size="xl"
    headerless
    :close-disabled="appState.configSaving"
    @close="closeEditor"
  >
    <ModelEditor
      v-if="editorOpen && editorAdapter"
      :key="editorSession"
      :index="editorIndex"
      :adapter="editorAdapter"
      :title="editorTitle"
      :close-disabled="appState.configSaving"
      @saved="handleEditorSaved"
      @close="closeEditor"
    />
  </ContentModal>
</template>
