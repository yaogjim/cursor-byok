<script setup>
import { APPEARANCE_PALETTES } from "@/state/configProjection";
defineProps({
  modelValue: { type: String, default: "xuanshi" },
  theme: { type: String, default: "light" },
});
const emit = defineEmits(["update:modelValue"]);
</script>

<template>
  <div class="palette-picker" role="group" aria-label="界面配色">
    <button
      v-for="palette in APPEARANCE_PALETTES"
      :key="palette.id"
      type="button"
      :aria-pressed="modelValue === palette.id"
      @click="emit('update:modelValue', palette.id)"
    >
      <span class="palette-swatch" aria-hidden="true">
        <span :style="{ background: palette[theme].paper }" />
        <span :style="{ background: palette[theme].accent }" />
      </span>
      {{ palette.label }}
    </button>
  </div>
</template>

<style scoped>
.palette-picker { display: flex; flex-wrap: wrap; gap: 6px; }
button { display: inline-flex; align-items: center; gap: 6px; padding: 6px 10px; border: 1px solid var(--color-border); border-radius: 6px; background: var(--color-surface); color: var(--color-text-secondary); }
button[aria-pressed="true"] { color: var(--color-primary); border-color: var(--color-primary); background: var(--color-accent-soft); }
button:focus-visible { outline: 2px solid var(--color-primary); outline-offset: 2px; }
.palette-swatch { display: inline-flex; border: 1px solid var(--color-border); border-radius: 3px; overflow: hidden; }
.palette-swatch span { width: 10px; height: 16px; }
</style>
