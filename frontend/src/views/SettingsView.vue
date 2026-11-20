<script setup>
import Button from "@/components/ui/Button.vue";
import LocaleSelect from "@/components/LocaleSelect.vue";
import Select from "@/components/ui/Select.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import PalettePicker from "@/components/ui/PalettePicker.vue";
import Switch from "@/components/ui/Switch.vue";
import Input from "@/components/ui/Input.vue";
import { useMessage } from "@/composables/useMessage";
import { showActionError } from "@/composables/useActionError";
import { showModal } from "@/composables/useModal";
import {
  appState,
  clearAllManagedLogs,
  clearClosedLogSessions,
  configSectionDirty,
  configSectionStatusText,
  openLocalLogsDirectory,
  persistScopedUserConfig,
  refreshLoginItemStatus,
  reloadUserConfig,
  setLaunchAtLogin,
  syncLogCaptureStatus,
  toUserError,
} from "@/state/appState";
import { computed, onMounted, ref } from "vue";

const themeOptions = [
  { value: "system", label: "跟随系统" },
  { value: "light", label: "亮色" },
  { value: "dark", label: "暗色" },
];
const settingsPanel = ref("basic");
const settingsSections = [
  { id: "basic", label: "基本设置" },
  { id: "logs", label: "会话与日志" },
  { id: "network", label: "网络与请求" },
  { id: "recovery", label: "数据与恢复" },
];
const observabilityModeOptions = [
  { label: "关闭", value: "off" },
  { label: "基础（推荐）", value: "basic" },
  { label: "完整调试", value: "full" },
];

const message = useMessage();
const settingsSaveLabel = computed(() => (
  appState.configSaving ? "保存中..." : "保存设置"
));


const loginItemEnabled = computed(() => (
  appState.loginItemStatus === "enabled" || appState.loginItemStatus === "requires_approval"
));
const loginItemDescription = computed(() => {
  if (appState.loginItemStatus === "unsupported") {
    return "需要 macOS 13 或更高版本";
  }
  if (appState.loginItemStatus === "requires_approval") {
    return "已注册，但需要在系统设置 › 通用 › 登录项中允许";
  }
  return "登录当前用户后自动启动应用；状态以系统登录项为准";
});

async function handleLoginItemChange(enabled) {
  const result = await setLaunchAtLogin(enabled);
  if (!result.ok) {
    showActionError("登录项设置失败", result.error);
  }
}

async function handleSaveConfig() {
  const result = await persistScopedUserConfig("settings");
  if (!result.ok) {
    showActionError("保存失败", result.error);
    return;
  }
  await syncLogCaptureStatus().catch(() => {});
  message("本页设置已保存", { tone: "success" });
}

async function handleReloadConfig() {
  try {
    await reloadUserConfig();
    await syncLogCaptureStatus().catch(() => {});
  } catch (error) {
    showActionError("重新加载失败", toUserError(error));
  }
}

async function handleOpenLogsDirectory() {
  try {
    await openLocalLogsDirectory();
  } catch (error) {
    await showActionError("打开失败", toUserError(error));
  }
}

function formatBytes(value) {
  const bytes = Math.max(0, Number(value) || 0);
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  if (bytes < 1024 * 1024) {
    return `${Math.round(bytes / 1024)} KB`;
  }
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

async function handleClearAllLogs() {
  const confirmed = await showModal({
    title: "清空全部日志",
    content: "将立即删除全部日志文件，包括当前正在采集的会话与已关闭会话，且不可恢复；清空后日志采集会立即开始新的会话。配置、凭据和业务历史不受影响。",
    confirmText: "确认清空",
  });
  if (!confirmed) {
    return;
  }
  const result = await clearAllManagedLogs();
  if (!result.ok) {
    await showActionError("清空失败", result.error);
    return;
  }
  const lines = [
    `已释放 ${formatBytes(result.freedBytes)}，删除 ${result.removedSessions} 个采集会话和 ${result.removedShards} 个日志文件。`,
  ];
  if (result.failedItems > 0) {
    lines.push(`有 ${result.failedItems} 项日志未能删除，请稍后重试。`);
  }
  if (result.lastError === "collector_restart_failed") {
    lines.push("日志采集未能恢复，请检查采集设置后重试。");
  } else if (result.collecting) {
    lines.push("日志采集已开始新的会话。");
  }
  await showModal({
    title: result.failedItems > 0 ? "清空完成（部分失败）" : "清空完成",
    content: lines.join("\n"),
    showCancel: false,
  });
}

async function handleClearClosedSessions() {
  const confirmed = await showModal({
    title: "清理日志",
    content: "将删除已关闭的采集会话、历史应用与诊断日志，以及活跃会话已轮转的日志。保留正在写入的文件和会话数据。",
    confirmText: "确认清理",
  });
  if (!confirmed) {
    return;
  }
  const result = await clearClosedLogSessions();
  if (!result.ok) {
    await showActionError("清理失败", result.error);
    return;
  }
  await showModal({
    title: "清理完成",
    content: `已释放 ${formatBytes(result.freedBytes)}，删除 ${result.removedSessions} 个已关闭的采集会话及可清理的历史日志。`,
    showCancel: false,
  });
}

onMounted(async () => {
  await Promise.all([
    reloadUserConfig().catch(() => {}),
    syncLogCaptureStatus().catch(() => {}),
    refreshLoginItemStatus(),
  ]);
});
</script>

<template>
  <div class="page-shell page-shell--fill settings-page">
    <div class="settings-body">
      <aside class="settings-rail">
        <div class="type-kicker">系统设置</div>
        <div class="settings-navigation" role="group" aria-label="设置分组">
        <button
          v-for="section in settingsSections"
          :key="section.id"
          type="button"
          :aria-pressed="settingsPanel === section.id"
          :class="settingsPanel === section.id ? 'is-on' : ''"
          @click="settingsPanel = section.id"
        >
          {{ section.label }}
        </button>
        </div>
        <p class="settings-hint">点击即时应用，保存设置后保留</p>
      </aside>
      <div class="settings-detail">
      <div class="settings-document">
      <section v-show="settingsPanel === 'basic'" aria-labelledby="settings-basic-title">
        <header class="settings-heading">
          <div>
            <h1 id="settings-basic-title" class="settings-title">基本设置</h1>
            <p class="settings-description">界面偏好、启动窗口、广告与更新</p>
          </div>
        </header>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">01</span><span class="type-section">外观与语言</span></h2>
          <div class="settings-row">
            <div class="settings-label"><b>界面语言</b><p>多语言界面将在后续版本提供</p></div>
            <div class="settings-control"><LocaleSelect /></div>
          </div>
          <div class="settings-row">
            <div class="settings-label"><b>界面主题</b><p>点击即时应用，保存设置后保留</p></div>
            <div class="settings-control"><SegmentedControl v-model="appState.appearanceTheme" :options="themeOptions" label="界面外观" /></div>
          </div>
          <div class="settings-row">
            <div class="settings-label"><b>界面配色</b><p>点击即时应用，保存设置后保留</p></div>
            <div class="settings-control"><PalettePicker v-model="appState.appearancePalette" :theme="appState.effectiveAppearanceTheme" /></div>
          </div>
        </section>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">02</span><span class="type-section">启动与窗口</span></h2>
            <div v-if="appState.platform === 'darwin'" class="settings-row">
              <div class="settings-label">
                <div class="settings-label-title">登录时启动</div>
                <div class="settings-description">{{ loginItemDescription }}</div>
              </div>
              <Switch
                standalone
                label="登录时启动"
                :enabled="loginItemEnabled"
                :disabled="appState.loginItemBusy || appState.loginItemStatus === 'unsupported'"
                @change="handleLoginItemChange"
              />
            </div>
            <div class="settings-row">
              <div class="settings-label">
                <div class="settings-label-title">关闭窗口后继续运行</div>
                <div class="settings-description">关闭窗口时隐藏到托盘并保持代理运行；关闭此项后，关闭窗口将退出应用</div>
              </div>
              <Switch
                standalone
                label="关闭窗口后继续运行"
                :enabled="!appState.exitOnWindowClose"
                :disabled="appState.configSaving"
                @change="appState.exitOnWindowClose = !$event"
              />
            </div>
            <div v-if="appState.platform === 'darwin'" class="settings-row">
              <div class="settings-label">
                <div class="settings-label-title">在 Dock 中显示图标</div>
                <div class="settings-description">开启后在 Dock 和 Cmd+Tab 中显示应用；点击 Dock 图标可恢复隐藏的窗口</div>
              </div>
              <Switch
                standalone
                label="在 Dock 中显示图标"
                :enabled="appState.showDockIcon"
                :disabled="appState.configSaving"
                @change="appState.showDockIcon = $event"
              />
            </div>
            <div class="settings-row">
              <div class="settings-label">
                <div class="settings-label-title">启动时隐藏主窗口</div>
                <div class="settings-description">启动后只保留托盘入口；可从托盘或 Dock 恢复窗口</div>
              </div>
              <Switch
                standalone
                label="启动时隐藏主窗口"
                :enabled="appState.hideWindowOnStartup"
                :disabled="appState.configSaving"
                @change="appState.hideWindowOnStartup = $event"
              />
            </div>
        </section>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">03</span><span class="type-section">内容与更新</span></h2>
            <div class="settings-row">
              <Switch
                compact
                :show-state="false"
                class="w-full"
                label="广告内容"
                description="内容服务暂未接入，广告位保留但当前不拉取、不显示"
                :enabled="appState.advertisingEnabled"
                disabled
              />
            </div>
            <div class="settings-row">
              <Switch
                compact
                :show-state="false"
                class="w-full"
                label="启动时检查客户端更新"
                description="仅检查版本；下载和安装仍需分别确认"
                :enabled="appState.updateCheckOnStartup"
                :disabled="appState.configSaving"
                @change="appState.updateCheckOnStartup = $event"
              />
            </div>
        </section>
      </section>

      <section v-show="settingsPanel === 'logs'" aria-labelledby="settings-logs-title">
        <header class="settings-heading">
          <div>
            <h1 id="settings-logs-title" class="settings-title">会话与日志</h1>
            <p class="settings-description">采集级别、容量控制与日志维护</p>
          </div>
          <span
            class="status-pill"
            :class="appState.logCaptureStatus.enabled ? 'is-ok' : 'is-off'"
          >
            <i aria-hidden="true" />
            {{ appState.logCaptureStatus.enabled ? "采集中" : "采集未运行" }}
          </span>
        </header>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">01</span><span class="type-section">采集与容量</span></h2>
        <div class="settings-fields">
          <label class="settings-field-row">
            <span class="field-l">日志采集</span>
            <Select
              v-model="appState.observabilityMode"
              :options="observabilityModeOptions"
              placeholder="选择日志等级"
            />
            <span class="field-h">warning/error 始终保存</span>
          </label>
          <label class="settings-field-row">
            <span class="field-l">保留天数</span>
            <input
              v-model.number="appState.observabilityRetentionDays"
              type="number"
              min="1"
              max="90"
              step="1"
              :disabled="appState.configSaving"
              class="h-10 rounded-[10px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3.5 font-mono text-[var(--color-text)] outline-none focus:border-[var(--color-primary)] disabled:opacity-60"
            >
            <span class="field-h">范围 1–90 天</span>
          </label>
          <label class="settings-field-row">
            <span class="field-l">最大空间</span>
            <input
              v-model.number="appState.observabilityMaxDiskMB"
              type="number"
              min="64"
              max="10240"
              step="64"
              :disabled="appState.configSaving"
              class="h-10 rounded-[10px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3.5 font-mono text-[var(--color-text)] outline-none focus:border-[var(--color-primary)] disabled:opacity-60"
            >
            <span class="field-h">范围 64–10240 MB</span>
          </label>
        </div>

        <div
          v-if="appState.observabilityMode === 'full'"
          class="mt-3 rounded-[7px] border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm leading-relaxed text-amber-700 dark:text-amber-300"
        >
          完整调试日志可能包含 Prompt、源码片段、diff 和工具输入输出，仅应在排障期间开启。凭据仍会在写盘前强制清洗。
        </div>

        </section>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">02</span><span class="type-section">状态与目录</span></h2>
        <div class="settings-note">
          <span class="icon-[mdi--folder-outline] text-[15px] shrink-0" aria-hidden="true" />
          <span>
            <span class="mono-chip">{{ appState.logCaptureStatus.logsRoot || "~/.cursor-local-assistant-v2/logs" }}</span>
            达到天数或容量上限时按策略清理旧日志。
          </span>
        </div>
        <div
          v-if="appState.logCaptureStatus.payloadDegraded || appState.logCaptureStatus.lastError || appState.logCaptureStatus.quotaBlocked"
          class="mt-2 text-xs text-[var(--color-warning-text)]"
        >
          采集已降级：{{ appState.logCaptureStatus.lastError || "payload_capture_disabled" }}；丢弃事件
          {{ appState.logCaptureStatus.droppedEvents }} 条{{ appState.logCaptureStatus.quotaBlocked ? "；配额已阻止新日志写入" : "" }}
        </div>
        <div
          v-if="appState.logCaptureStatus.diagnosticDegraded || appState.logCaptureStatus.diagnosticLastError"
          class="mt-2 text-xs text-[var(--color-warning-text)]"
        >
          异常保留已降级：{{ appState.logCaptureStatus.diagnosticLastError || "diagnostic_write_failed" }}；丢弃异常
          {{ appState.logCaptureStatus.diagnosticDropped }} 条
        </div>
        <div
          v-if="appState.logCaptureStatus.appLogDegraded || appState.logCaptureStatus.appLogLastError"
          class="mt-2 text-xs text-[var(--color-warning-text)]"
        >
          应用日志已降级：{{ appState.logCaptureStatus.appLogLastError || "app_log_write_failed" }}；丢弃写入
          {{ appState.logCaptureStatus.appLogDropped }} 条
        </div>

        </section>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">03</span><span class="type-section">日志维护</span></h2>
        <div class="settings-row">
          <div class="settings-label">
            <div class="settings-label-title">日志维护</div>
            <div class="settings-description">刷新采集状态、打开目录或按当前策略清理</div>
          </div>
          <div class="row-inline">
            <Button class="btn-sm" :disabled="appState.logCaptureLoading" @click="syncLogCaptureStatus">
              {{ appState.logCaptureLoading ? "刷新中..." : "刷新状态" }}
            </Button>
            <Button class="btn-sm" @click="handleOpenLogsDirectory">打开目录</Button>
            <Button class="btn-sm btn-risk" :disabled="appState.logCleanupRunning" @click="handleClearClosedSessions">
              {{ appState.logCleanupRunning ? "清理中..." : "清理日志" }}
            </Button>
          </div>
        </div>

        <div class="settings-row">
          <div class="settings-label">
            <div class="settings-label-title text-[var(--color-text-muted)]">立即清空全部日志</div>
            <div class="settings-description">不受保留策略影响，立即删除所有日志，包括当前采集会话；清空后立即开始新会话</div>
          </div>
          <Button
            variant="default"
            class="btn-sm btn-risk"
            :disabled="appState.logClearRunning"
            @click="handleClearAllLogs"
          >
            {{ appState.logClearRunning ? "清空中..." : "清空全部" }}
          </Button>
        </div>
        </section>
      </section>

      <section v-show="settingsPanel === 'network'" aria-labelledby="settings-network-title">
        <header class="settings-heading">
          <div>
            <h1 id="settings-network-title" class="settings-title">网络与请求</h1>
            <p class="settings-description">上游请求与只读 Task 恢复策略</p>
          </div>
        </header>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">01</span><span class="type-section">请求与恢复策略</span></h2>
        <div class="settings-row is-planned" inert>
          <Switch
            compact
            :show-state="false"
            class="w-full"
            label="只读 Task 中断后重启新子代理（等待 typed fixture）"
            description="等待 Cursor 提供可稳定关联的 typed failure fixture；当前配置不触发自动重调度。未来仅适用于只读 Task，总计最多 3 次尝试；新 child 不是原地 resume，Backend 重启后不自动恢复，且可能增加模型费用。"
            :enabled="false"
            disabled
          />
        </div>
        </section>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">02</span><span class="type-section">出站代理</span></h2>
        <div class="settings-row">
          <Switch
            compact
            :show-state="false"
            class="w-full"
            label="自定义出站代理"
            description="启用后，本进程对外请求使用该 HTTP/HTTPS/SOCKS5 代理，不再叠加环境变量或系统代理。关闭后保留地址并继承环境/系统代理；模型仍可单独启用。"
            :enabled="appState.outboundProxy.enabled"
            :disabled="appState.configSaving"
            @change="appState.outboundProxy.enabled = $event"
          />
        </div>
        <label class="settings-field-row">
          <span class="field-l">代理 URL</span>
          <Input
            v-model="appState.outboundProxy.url"
            type="password"
            allow-visibility-toggle
            :disabled="appState.configSaving"
            placeholder="例如：http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
          />
          <span class="field-h">仅在启用时校验协议；支持标准 URL 认证。关闭时保留输入但不使用。</span>
        </label>
        </section>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">03</span><span class="type-section">请求选项 <span class="badge-soon">计划中</span></span></h2>
        <div class="settings-row is-planned" inert>
          <div class="settings-label">
            <div class="text-sm font-medium text-[var(--color-text-muted)]">请求超时（秒）</div>
            <div class="text-xs text-[var(--color-text-muted)]">上游请求的全局超时时间</div>
          </div>
          <input class="h-10 w-20 rounded-[10px] border border-[var(--color-border)] bg-[var(--color-surface-muted)] px-3 text-sm" type="number" value="30" disabled>
        </div>
        <div class="settings-row is-planned" inert>
          <div class="settings-label">
            <div class="text-sm font-medium text-[var(--color-text-muted)]">跳过 SSL 验证</div>
            <div class="text-xs text-[var(--color-text-muted)]">仅用于开发或自签名证书</div>
          </div>
          <button type="button" class="relative inline-flex h-[22px] w-[40px] shrink-0 rounded-full bg-[var(--color-border-strong)] opacity-55" disabled aria-label="跳过 SSL 验证，计划中" />
        </div>
        </section>
      </section>

      <section v-show="settingsPanel === 'recovery'" aria-labelledby="settings-recovery-title">
        <header class="settings-heading">
          <div>
            <h1 id="settings-recovery-title" class="settings-title">数据与恢复</h1>
            <p class="settings-description">低频维护与恢复操作</p>
          </div>
        </header>
        <section class="settings-group">
          <h2 class="settings-group-title"><span class="type-num">01</span><span class="type-section">恢复设置</span></h2>
        <div class="settings-row is-planned" inert>
          <div class="settings-label">
            <div class="flex items-center gap-2 text-sm font-medium text-[var(--color-text-muted)]">
              重置所有设置 <span class="badge-soon">计划中</span>
            </div>
            <div class="text-xs text-[var(--color-text-muted)]">恢复基本设置、日志与网络配置的默认值，不影响模型和接入账号授权</div>
          </div>
          <Button disabled>重置设置</Button>
        </div>
        </section>
      </section>
      </div>
      </div>
    </div>

    <div class="config-action-bar">
      <span
        class="config-action-status"
        :class="configSectionDirty.settings ? 'is-dirty' : ''"
      >
        {{ configSectionStatusText("settings") }}
      </span>
      <div class="config-action-buttons spread">
        <Button variant="text" class="btn-sm" :disabled="appState.configSaving" @click="handleReloadConfig">
          重新加载
        </Button>
        <Button variant="primary" class="btn-sm" :disabled="appState.configSaving || !configSectionDirty.settings" @click="handleSaveConfig">
          {{ settingsSaveLabel }}
        </Button>
      </div>
    </div>
  </div>
</template>
