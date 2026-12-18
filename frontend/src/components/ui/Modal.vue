<script setup>
import Button from "@/components/ui/Button.vue";
import { computed, ref } from "vue";
import { useDialogFocus } from "@/composables/useDialogFocus";
import { renderMarkdown } from "@/utils/markdown";

const props = defineProps({
  visible: { type: Boolean, default: false },
  title: { type: String, default: "提示" },
  content: { type: String, default: "" },
  markdown: { type: Boolean, default: false },
  confirmText: { type: String, default: "确定" },
  cancelText: { type: String, default: "取消" },
  showCancel: { type: Boolean, default: true },
  confirmDisabled: { type: Boolean, default: false },
});

const renderedMarkdown = computed(() => renderMarkdown(props.content));

const emit = defineEmits(["update:visible", "confirm", "cancel"]);
const panelRef = ref(null);
useDialogFocus({
  open: () => props.visible,
  panelRef,
  initialFocus: () => panelRef.value?.querySelector("button:not([disabled])"),
  onEscape: handleCancel,
});

function handleConfirm() {
  emit("confirm");
  emit("update:visible", false);
}

function handleCancel() {
  emit("cancel");
  emit("update:visible", false);
}

function onMaskClick() {
  handleCancel();
}
</script>

<template>
  <Teleport to="body">
    <Transition name="modal-mask">
      <div
        v-show="visible"
        class="modal-mask-layer fixed inset-0 z-999 flex items-center justify-center bg-black/50 p-4 "
        @click.self="onMaskClick"
      >
        <Transition name="modal-content">
          <div
            v-show="visible"
            ref="panelRef"
            role="dialog"
            aria-modal="true"
            :aria-label="String(title)"
            tabindex="-1"
            class="relative z-10 w-full max-w-[360px] overflow-hidden rounded-[8px] border border-[var(--color-border)] bg-[var(--color-surface)] shadow-[var(--shadow-popover)]"
            @click.stop
          >
            <div class="rounded-[7px] p-5">
              <h3 class="mb-3 text-base font-medium text-[var(--color-text)]">
                {{ title }}
              </h3>
              <div
                v-if="markdown"
                class="modal-markdown mb-5 max-h-[55vh] overflow-y-auto break-words text-sm leading-relaxed text-[var(--color-text-secondary)]"
                v-html="renderedMarkdown"
              />
              <p
                v-else
                class="mb-5 max-h-[55vh] overflow-y-auto whitespace-pre-wrap text-sm leading-relaxed text-[var(--color-text-secondary)]"
              >
                {{ content }}
              </p>
              <div class="flex justify-end gap-2">
                <Button v-if="showCancel" variant="default" @click="handleCancel">{{ cancelText }}</Button>
                <Button variant="primary" :disabled="confirmDisabled" @click="handleConfirm">{{ confirmText }}</Button>
              </div>
            </div>
          </div>
        </Transition>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.modal-mask-enter-active,
.modal-mask-leave-active {
  transition: opacity 0.25s ease, backdrop-filter 0.25s ease;
}
.modal-mask-enter-from,
.modal-mask-leave-to {
  opacity: 0;
  backdrop-filter: blur(0);
}

.modal-content-enter-active,
.modal-content-leave-active {
  transition: all 0.25s cubic-bezier(0.34, 1.56, 0.64, 1);
}
.modal-content-enter-from,
.modal-content-leave-to {
  opacity: 0;
  transform: scale(0.9) translateY(-10px);
}

.modal-markdown :deep(> :first-child) {
  margin-top: 0;
}

.modal-markdown :deep(> :last-child) {
  margin-bottom: 0;
}

.modal-markdown :deep(h1),
.modal-markdown :deep(h2),
.modal-markdown :deep(h3),
.modal-markdown :deep(h4),
.modal-markdown :deep(h5),
.modal-markdown :deep(h6) {
  margin: 0 0 8px;
  color: var(--color-text);
  font-weight: 600;
  line-height: 1.4;
}

.modal-markdown :deep(h1) {
  font-size: 16px;
}

.modal-markdown :deep(h2) {
  font-size: 14px;
}

.modal-markdown :deep(h3),
.modal-markdown :deep(h4),
.modal-markdown :deep(h5),
.modal-markdown :deep(h6) {
  font-size: 13px;
}

.modal-markdown :deep(p) {
  margin: 0 0 8px;
}

.modal-markdown :deep(ul),
.modal-markdown :deep(ol) {
  margin: 0 0 8px;
  padding-left: 1.25rem;
}

.modal-markdown :deep(ul) {
  list-style: disc;
}

.modal-markdown :deep(ol) {
  list-style: decimal;
}

.modal-markdown :deep(li) {
  margin: 2px 0;
}

.modal-markdown :deep(li > ul),
.modal-markdown :deep(li > ol) {
  margin: 2px 0 0;
}

.modal-markdown :deep(table) {
  width: 100%;
  margin: 0 0 8px;
  border-collapse: collapse;
  font-size: 12px;
}

.modal-markdown :deep(th),
.modal-markdown :deep(td) {
  padding: 4px 6px;
  border: 1px solid var(--color-border);
  text-align: left;
  vertical-align: top;
}

.modal-markdown :deep(th[align="center"]),
.modal-markdown :deep(td[align="center"]) {
  text-align: center;
}

.modal-markdown :deep(th[align="right"]),
.modal-markdown :deep(td[align="right"]) {
  text-align: right;
}

.modal-markdown :deep(th) {
  background: var(--color-surface-muted);
  color: var(--color-text);
  font-weight: 600;
}

.modal-markdown :deep(blockquote) {
  margin: 0 0 8px;
  padding-left: 10px;
  border-left: 2px solid var(--color-border);
  color: var(--color-text-muted);
}

.modal-markdown :deep(hr) {
  margin: 12px 0;
  border: 0;
  border-top: 1px solid var(--color-border);
}

.modal-markdown :deep(strong) {
  color: var(--color-text);
  font-weight: 600;
}

.modal-markdown :deep(code) {
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--color-surface-muted);
  font-family: var(--font-num);
  font-size: 12px;
}

.modal-markdown :deep(pre) {
  margin: 0 0 8px;
  padding: 10px;
  overflow-x: auto;
  border-radius: 6px;
  background: var(--color-surface-muted);
}

.modal-markdown :deep(pre code) {
  padding: 0;
  background: transparent;
}

.modal-markdown :deep(a) {
  color: var(--color-primary);
  text-decoration: underline;
  word-break: break-all;
}
</style>
