<script setup>
import { activityLevel, buildActivityCells, isActivityEmpty } from "@/state/homeMetrics";
import { formatCompactInteger } from "@/utils/numberFormat";
import { computed } from "vue";
const props = defineProps({
  activityDaily: { type: Array, default: () => [] },
  activityLoading: { type: Boolean, default: false },
  activityError: { type: String, default: "" },
});
const emit = defineEmits(["retry"]);
const activityEmpty = computed(() => isActivityEmpty(props.activityDaily));
const activityCells = computed(() => buildActivityCells(props.activityDaily));
const activityMax = computed(() => Math.max(0, ...activityCells.value.map((cell) => Number(cell.value) || 0)));
const weekdayLabels = ["日", "一", "二", "三", "四", "五", "六"];
const MIN_LABEL_WEEKS = 4;
const monthLabels = computed(() => {
  const labels = [];
  let lastMonth = "";
  let lastWeek = -Infinity;
  let extendedYear = "";
  for (const [index, cell] of activityCells.value.entries()) {
    if (cell.weekday !== 0) continue;
    const month = cell.date.slice(0, 7);
    if (month === lastMonth) continue;
    lastMonth = month;
    const weekIndex = Math.floor(index / 7);
    if (weekIndex - lastWeek < MIN_LABEL_WEEKS) continue;
    const year = cell.date.slice(0, 4);
    const monthText = `${Number(cell.date.slice(5, 7))}月`;
    const firstOrJanuary = labels.length === 0 || cell.date.slice(5, 7) === "01";
    let text = monthText;
    if (firstOrJanuary && extendedYear !== year) {
      text = `${year}年${monthText}`;
      extendedYear = year;
    }
    labels.push({ date: cell.date, text, weekIndex });
    lastWeek = weekIndex;
  }
  return labels;
});
const WEEK_COLUMN_PX = 15;
const trackWidth = computed(() => `${Math.max(1, Math.ceil(activityCells.value.length / 7)) * WEEK_COLUMN_PX - 3}px`);
const heatLevelClass = {
  0: "bg-[var(--color-surface-muted)]",
  1: "bg-emerald-200 dark:bg-emerald-900",
  2: "bg-emerald-300 dark:bg-emerald-800",
  3: "bg-emerald-400 dark:bg-emerald-700",
  4: "bg-emerald-500 dark:bg-emerald-600",
  5: "bg-emerald-600 dark:bg-emerald-500",
};
function heatClass(value) {
  return heatLevelClass[activityLevel(value, activityMax.value)] || heatLevelClass[0];
}
</script>

<template>
  <section class="home-heatmap">
    <h3 class="card-title">近 52 周活跃度</h3>
    <div v-if="activityError" class="mt-3 flex items-center justify-between gap-3 rounded border border-[var(--color-error-border)] bg-[var(--color-error-bg)] px-3 py-2 text-xs text-[var(--color-error-text)]">
      <span>{{ activityError }}</span>
      <button type="button" class="shrink-0 rounded-[6px] border border-[var(--color-error-border)] bg-[var(--color-surface)] px-2 py-1 text-xs text-[var(--color-error-text)] disabled:cursor-not-allowed disabled:opacity-55" :disabled="activityLoading" @click="emit('retry')">重试</button>
    </div>
    <div v-else-if="activityLoading" class="mt-5 text-sm text-[var(--color-text-muted)]">加载中...</div>
    <div v-else-if="activityEmpty" class="mt-5 text-sm text-[var(--color-text-muted)]">暂无近 52 周活跃度数据</div>
    <div v-else class="mt-1.5 overflow-x-auto">
      <div class="flex min-w-max gap-2">
        <div class="flex flex-col justify-between py-[2px] text-[10px] leading-none text-[var(--color-text-muted)]">
          <span v-for="label in weekdayLabels" :key="label">{{ label }}</span>
        </div>
        <div class="heat-column">
          <div class="grid grid-flow-col grid-rows-7 gap-x-[3px] gap-y-[2px]" role="img" aria-label="近 52 周每日调用次数">
            <div v-for="cell in activityCells" :key="cell.date" class="h-3 w-3 rounded-[2px]" :class="heatClass(cell.value)" :title="`${cell.date}: ${formatCompactInteger(cell.value)} 次调用`" />
          </div>
          <div class="heat-month-track" :style="{ width: trackWidth }" aria-hidden="true">
            <span
              v-for="month in monthLabels"
              :key="month.date"
              class="heat-month"
              :style="{ left: `${month.weekIndex * WEEK_COLUMN_PX}px` }"
            >{{ month.text }}</span>
          </div>
          <div class="heat-legend mt-2 flex items-center justify-end gap-1 text-[10px] text-[var(--color-text-muted)]">
            <span>少</span>
            <i class="h-3 w-3 rounded-[2px] bg-[var(--color-surface-muted)]" />
            <i class="h-3 w-3 rounded-[2px] bg-emerald-200" />
            <i class="h-3 w-3 rounded-[2px] bg-emerald-400" />
            <i class="h-3 w-3 rounded-[2px] bg-emerald-600" />
            <span>多</span>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>
