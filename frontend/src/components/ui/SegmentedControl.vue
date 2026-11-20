<script setup>
defineProps({
  modelValue: { type: String, default: "system" },
  options: { type: Array, required: true },
  label: { type: String, required: true },
});
const emit = defineEmits(["update:modelValue"]);
</script>

<template>
  <div class="appearance-segments" role="group" :aria-label="label">
    <button
      v-for="option in options"
      :key="option.value"
      type="button"
      :aria-pressed="modelValue === option.value"
      @click="emit('update:modelValue', option.value)"
    >{{ option.label }}</button>
  </div>
</template>

<style scoped>
.appearance-segments { display: flex; flex-wrap: wrap; gap: 4px; }
button { padding: 6px 10px; border: 1px solid var(--color-border); border-radius: 6px; background: var(--color-surface); color: var(--color-text-secondary); }
button[aria-pressed="true"] { background: var(--color-accent-soft); color: var(--color-primary); border-color: var(--color-primary); }
button:focus-visible { outline: 2px solid var(--color-primary); outline-offset: 2px; }
</style>
