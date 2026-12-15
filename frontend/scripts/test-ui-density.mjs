import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  buildGatewayPublicModelOverrides,
  listGatewayPublicModelRows,
} from "../src/state/configProjection.js";

const read = (relativePath) => readFileSync(new URL(`../src/${relativePath}`, import.meta.url), "utf8");

// ── 公开模型：清空输入回到默认名，不留下空覆盖 ──
{
  const adapters = [{ id: "ad-1", displayName: "gpt-x", enabled: true }];
  const stored = [{ id: "alias", targetAdapterID: "ad-1" }];
  const rows = listGatewayPublicModelRows(adapters, stored);
  assert.equal(rows[0].hasCustom, true, "自定义名称行标记 hasCustom");
  assert.equal(rows[0].effectiveID, "alias", "自定义名称行对外名称");
  const cleared = rows.map((row) => ({ ...row, publicID: "" }));
  assert.deepEqual(
    buildGatewayPublicModelOverrides(adapters, stored, cleared),
    [],
    "清空对外名称后回到默认名，不产生空覆盖",
  );
  const defaults = listGatewayPublicModelRows(adapters, []);
  assert.equal(defaults[0].hasCustom, false, "默认行不带自定义标记");
  assert.equal(defaults[0].publicID, "gpt-x", "默认行 publicID 为模型名称");
}

// ── P2 外观与配色：可访问控件接入现有设置保存作用域 ──
const settingsAppearance = read("views/SettingsView.vue");
assert(settingsAppearance.includes("<SegmentedControl"), "外观使用分段按钮");
assert(settingsAppearance.includes('v-model="appState.appearanceTheme"'), "外观绑定主题");
assert(settingsAppearance.includes("<PalettePicker"), "设置页提供配色选择");
assert(settingsAppearance.includes('v-model="appState.appearancePalette"'), "配色绑定状态");
const segmentedAppearance = read("components/ui/SegmentedControl.vue");
const paletteAppearance = read("components/ui/PalettePicker.vue");
for (const source of [segmentedAppearance, paletteAppearance]) {
  assert(source.includes('type="button"'), "使用原生按钮支持键盘");
  assert(source.includes('role="group"'), "控件提供分组语义");
  assert(source.includes("aria-label"), "控件有可访问名称");
  assert(source.includes("aria-pressed"), "选中项使用 aria-pressed");
}
for (const id of ["xuanshi", "nuanbai", "lengbai", "zhongxing"]) {
  assert(read("state/configProjection.js").includes(`id: "${id}"`), `提供配色 ${id}`);
}

// ── 总览：卡内启停回归、禁用原因、文案精炼、紧凑布局 ──
const home = read("views/Home.vue");
for (const token of ["startService", "stopService", "startGateway", "stopGateway"]) {
  assert(home.includes(token), `Home 需接回 ${token}`);
}
for (const label of ["启动服务", "停止服务", "启动 Gateway", "停止 Gateway"]) {
  assert(home.includes(label), `Home 需保留「${label}」`);
}
assert(home.includes("请先保存 Cursor 配置"), "Cursor 启动禁用原因");
assert(home.includes("需先启用并保存配置"), "Gateway 启动禁用原因");
assert(home.includes("disabled-reason"), "禁用原因走 Button disabledReason");
assert(home.includes("打开 Cursor"), "保留打开 Cursor");
assert(home.includes("配置 →") && home.includes("去配置 →"), "保留配置入口");
assert(home.includes("home-service-card"), "总览服务卡片使用局部紧凑类");
assert(!home.includes("接入页启动"), "总览不再使用接入页启动按钮");
assert(!home.includes("深度集成"), "删除 Cursor 旧副标题");
assert(!home.includes("供外部 AI 客户端使用"), "删除 Gateway 旧副标题");
assert(!home.includes("需先在接入页把 Gateway 配置为启用并保存"), "删除 Gateway 常驻说明行");
assert(!home.includes("未配置启用"), "删除未配置启用提示");

// ── P5 总览：服务行、主指标与独立右栏 ──
assert(home.includes('class="home-svc-line"') && !home.includes('home-aside') && !home.includes('OverviewAside'), "P11 总览保留服务行，完全移除右栏接线");
assert(/\.home-view-tabs button:nth-child\(2\)\s*\{[^}]*margin-left:\s*auto/.test(read('style/global.css')), "P11 三个分析 Tab 靠右");
const overviewMetrics = read("components/home/OverviewMetrics.vue");
assert.deepEqual([...overviewMetrics.matchAll(/value: "(overview|trend|activity|requests)", label:/g)].map(m => m[1]), ["overview", "trend", "requests"], "P12 仅保留总览、趋势、请求三 Tab");
assert(!home.includes('OverviewAside'), "P11 不再加载订阅用量、最近请求和运行信息右栏");
assert(home.includes('components/home/OverviewMetrics.vue') && home.includes('<OverviewMetrics'), "指标组件接入真实首页");
assert(overviewMetrics.includes('class="home-hero"') && overviewMetrics.includes('class="home-kpis"'), "Hero 与四指标分层");
for (const binding of ['selectedCacheHitRate', 'validTurnsTotal', 'invalidTurnsTotal', 'providerCallsTotal', 'requestTokensTotal', 'estimatedTokenCost.total', 'saveIncludeCacheWriteInHitRate', '<CacheHitRateChart', 'emit(\'refresh\')', 'emit(\'reset\')', '<slot name="analytics"']) {
  assert(overviewMetrics.includes(binding), `重排保留指标与操作 ${binding}`);
}
assert(!overviewMetrics.includes('缓存节省'), "按裁定不显示缺少价格来源的节省金额");
const asideData = read("components/home/asideData.js");
assert(asideData.includes('account.state !== "ready"') && asideData.includes("hasUsedPercent") && asideData.includes("Number(right.active) - Number(left.active)"), "订阅必须存在百分比、ready 且 active 优先");
assert(asideData.includes("OVERVIEW_RECENT_REQUEST_LIMIT = 4") && asideData.includes(".slice(0,"), "最近请求截取最新4条");
assert(!home.includes('home-body'), "P11 移除首页双栏容器");
assert(/#home-view-panel\s*\{[^}]*min-height:\s*0[^}]*overflow:\s*auto/.test(read('style/global.css')), "P11 长列表在统计面板内部滚动，不撑高首页");

// ── 公开模型行：三列、名称列、输入框占位与禁用 ──
const gatewayCard = read("components/GatewayCard.vue");
assert(gatewayCard.includes("public-model-row"), "公开模型行使用专用三列布局类");
assert(gatewayCard.includes("hasCustom"), "名称列区分默认名与自定义名");
assert(gatewayCard.includes("默认："), "默认名显示为占位");
assert(gatewayCard.includes("留空使用默认名"), "区段标题说明默认与覆盖规则");
assert(!gatewayCard.includes("对外名称 {{ row.effectiveID }}"), "删除旧的外名称辅助行");
assert(gatewayCard.includes(":title=\"row.displayName || row.adapterID\""), "名称超长保留 title");
assert(
  gatewayCard.includes(":disabled=\"appState.configSaving || !row.published\""),
  "未公开或保存中禁用输入框",
);

// ── 模型列表：移除浮层菜单，改为行内操作 ──
const modelConfig = read("views/ModelConfig.vue");
assert(!modelConfig.includes("model-more-menu"), "模型列表移除更多操作浮层");
assert(!modelConfig.includes("mdi--dots-vertical"), "移除 ⋮ 图标");
assert(modelConfig.includes("复制") && modelConfig.includes("删除"), "复制与删除回到行内");
assert((modelConfig.match(/handleDuplicateModelAdapter/g) || []).length >= 3, "列表与卡片都保留复制入口");
assert(modelConfig.includes("inline"), "卡片视图使用 inline 状态行");
assert(modelConfig.includes("model-card"), "卡片使用局部密度类");

// ── P6 模型页：来源 rail、两轴切换、禁用同步入口与分组 ──
const sourceGrouping = read("state/modelSourceGrouping.js");
assert(sourceGrouping.includes("MODEL_SOURCES") && sourceGrouping.includes("ChatGPT 订阅") && sourceGrouping.includes("xAI 订阅") && sourceGrouping.includes("API 密钥"), "来源维度包含三个可用来源");
assert(!sourceGrouping.includes("Claude"), "来源维度不包含 Claude 分组");
assert(modelConfig.includes("model-rail") && modelConfig.includes("model-layout"), "模型页使用来源 rail 与左右分栏");
assert(modelConfig.includes("按来源") && modelConfig.includes("按厂商"), "模型页提供按来源/按厂商切换");
assert(modelConfig.includes('aria-label="分组维度"') && (modelConfig.match(/:aria-pressed="viewAxis/g) || []).length === 2, "切换控件用 aria-pressed 表达选中");
assert(modelConfig.includes("railItems") && modelConfig.includes("model-rail-item"), "rail 列出全部与三个来源");
assert(modelConfig.includes("groupModelsBySource") && modelConfig.includes("filterModels"), "模型页消费来源分组与两轴筛选纯函数");
assert(modelConfig.includes("model-group-head") && modelConfig.includes("model-group-title"), "按来源视图显示分组标题");
assert(modelConfig.includes("不可用 · 请在接入页确认凭据") && modelConfig.includes("isModelSourceUnavailable"), "失效来源仅在分组标题提示且使用本地测试结果");
assert(!modelConfig.includes("凭据已过期"), "不得把本地测试失败命名为凭据过期");
assert(modelConfig.includes("检查更新") && modelConfig.includes("计划中"), "保留禁用同步入口并标注计划中");
assert(/检查更新[\s\S]{0,120}?计划中/.test(modelConfig), "计划中标记紧邻检查更新");
assert(modelConfig.includes('aria-disabled="true"'), "禁用同步入口暴露 aria-disabled");
assert(!modelConfig.includes("Claude 订阅"), "模型页不显示 Claude 来源");
assert(modelConfig.includes("dragSortDisabled"), "拖拽禁用条件集中定义");
assert((modelConfig.match(/dragSortDisabled/g) || []).length >= 3, "两个拖拽手柄与 Sortable 都消费同一禁用条件");
assert(/if \(viewAxis\.value !== "vendor"\)/.test(modelConfig), "仅按厂商视图启用 Sortable");
const modelMedia1080 = read("style/global.css").slice(read("style/global.css").indexOf("@media (max-width: 1080px)"));
assert(/\.model-layout\s*\{[^}]*200px/.test(read("style/global.css")), "桌面来源 rail 宽 200px");
assert(/\.model-rail\s*\{[^}]*border-right/.test(read("style/global.css")), "来源 rail 使用分隔线");
assert(modelMedia1080.includes(".model-layout") && modelMedia1080.includes("160px"), "窄窗来源 rail 收窄 160px");
assert(/\.model-group-head\s*\{/.test(read("style/global.css")), "分组标题样式");

// ── 总览启停配色：启动深绿主按钮、停止红字风险样式（用户 2026-11-18 决策） ──
assert(
  home.includes(':variant="cursorStartDisabled ? \'default\' : \'primary\'"'),
  "总览启动保持深绿主按钮",
);
assert(home.includes("btn-sm btn-risk"), "总览停止保持红字风险样式");

// ── 测试状态卡：inline 模式与完整卡并存 ──
const testCard = read("components/ModelAdapterTestCard.vue");
assert(testCard.includes("inline"), "测试卡提供 inline 模式");
assert(testCard.includes("v-if=\"inline\""), "inline 模式单独渲染");
assert(testCard.includes("查看详情"), "失败状态提供查看详情入口");
assert(
  testCard.includes('rawResponseText.value ? "失败 · 查看详情" : "失败"'),
  "仅在有原始返回时承诺查看详情",
);
assert(
  /if \(props\.stale\) \{\s*return "bg-\[var\(--color-warning-text\)\]"/.test(testCard),
  "需重测状态点使用 warning 色",
);
assert(testCard.includes("rawResponse"), "inline 仍保留原始返回工具提示");
assert(testCard.includes("stale"), "inline 仍标记需重测");
assert(!testCard.includes('return "需重测";'), "需重测不再覆盖 inline 摘要");
assert(testCard.includes('v-if="stale"'), "需重测以标记形式与摘要并存");
assert(testCard.includes("inlineSurface"), "inline 支持浅底状态行");

// ── 编辑弹窗：标题栏开关、字段分组、底部固定栏 ──
const contentModal = read("components/ui/ContentModal.vue");
const editor = read("components/ModelEditor.vue");
assert(contentModal.includes("headerless"), "ContentModal 支持由内容组件自绘标题栏");
assert(modelConfig.includes("headerless"), "编辑弹窗使用 headerless 标题栏");
for (const group of ["连接", "模型", "高级"]) {
  assert(editor.includes(group), `字段分组包含「${group}」`);
}
assert(editor.includes("保存后生效"), "底部左侧保留启用状态文案");
assert(editor.includes("headerless") || editor.includes("model-editor-header"), "编辑器渲染标题栏");
for (const binding of [
  "draft.baseURL",
  "draft.apiKey",
  "draft.displayName",
  "draft.modelID",
  "draft.openAIEndpoint",
  "draft.reasoningEffort",
  "maxCompletionTokensInput",
  "draft.openAIExtraParamsJSON",
  "draft.customHeadersJSON",
  "draft.outboundProxy.url",
  "draft.providerFallback.enabled",
  "draft.tooltipData",
]) {
  assert(editor.includes(binding), `字段绑定保留：${binding}`);
}
assert(editor.includes("inline"), "编辑器测试结果使用 inline 单行");
assert(editor.includes("inline-surface"), "编辑器测试结果带浅底状态行");
assert(!editor.includes(':show-metrics="true"'), "编辑器不再渲染大指标块");
assert(editor.includes(':stale="modelTestResultStale"'), "编辑器仍传递需重测状态");

// ── P3 外壳：Paper 顶栏、边距、断点与可访问降级 ──
const shellLayout = read("layouts/MainLayout.vue");
assert(shellLayout.includes("app-brand-version"), "品牌区显示真实版本行");
assert(shellLayout.includes("appState.appVersion"), "版本号来自真实状态");
assert(shellLayout.includes("app-tabbar-r"), "顶栏右侧状态与刷新区保留");
assert(shellLayout.includes("handleRefreshState"), "顶栏保留刷新入口");
assert(shellLayout.includes("app-tab-dirty"), "脏标记保留在导航");
assert(!shellLayout.includes("icon-[mdi--home-outline]"), "主导航按定稿只保留文字标签");
const shellCss = read("style/global.css");
const pageShellStart = shellCss.indexOf(".page-shell {");
const pageShellRule = shellCss.slice(pageShellStart, shellCss.indexOf("}", pageShellStart));
assert(pageShellRule.includes("max-width: var(--content-max)"), "内容区读取共享最大宽令牌");
assert(/\bmargin:\s*0;/.test(pageShellRule), "页面内容左对齐，不再整壳居中");
assert(!shellCss.includes("max-width: 1320px"), "移除旧整壳居中上限");
assert(/\.page-shell--fill\s*\{[^}]*max-width:\s*none/.test(shellCss), "全宽双栏壳不被 1040px 裁切");
assert(shellCss.includes("--page-pad-x: 32px"), "桌面横向边距 32px");
assert(shellCss.includes("--content-max: 1040px"), "定义内容最大宽 1040px");
const media1080Start = shellCss.indexOf("@media (max-width: 1080px)");
const media1080 = shellCss.slice(media1080Start, shellCss.indexOf("@media (max-width: 760px)", media1080Start));
assert(media1080.includes("--page-pad-x: 24px"), "≤1080 横向边距 24px");
assert(media1080.includes("clip-path: inset(50%)"), "窄窗徽标视觉隐藏但保留可访问文本");
assert(!/\.app-tab-tag\s*\{[^}]*display:\s*none/.test(shellCss), "徽标不得用 display:none 丢掉可访问名");
assert(!/\.app-brand-mark\s*\{[^}]*linear-gradient/.test(shellCss), "品牌标记去掉旧渐变");
assert(!/\.app-tabbar\s*\{[^}]*backdrop-filter/.test(shellCss), "顶栏不再使用玻璃拟态");
assert(media1080.includes(".app-tab-dirty"), "窄窗脏标记样式仍在");
assert(shellCss.includes(".type-kicker") && shellCss.includes(".type-section") && shellCss.includes(".type-num"), "定义共享 Kicker／小节标题／等宽数字层级");
assert(/\.page-title\s*\{[^}]*font-size:\s*20px/.test(shellCss), "页面标题采用定稿 20px 层级");

// ── 全局样式：局部密度类与行内操作样式 ──
const css = read("style/global.css");
assert(css.includes(".home-service-card"), "总览紧凑布局仅作用于服务卡片");
assert(css.includes(".public-model-row"), "公开模型行样式");
assert(css.includes("padding: 8px 16px"), "模型列表行高收紧");
assert(!css.includes(".model-more-menu"), "移除浮层菜单样式");
assert(css.includes(".model-card-foot"), "卡片操作区固定在底部");

// ── 图表取色：五序列读令牌，不再硬编码旧 hex ──
const trendChart = read("components/charts/HomeTrendChart.vue");
for (const token of ["--c-prompt", "--c-output", "--c-cache-w", "--c-cache-r", "--c-rate"]) {
  assert(trendChart.includes(token), `趋势图五序列读取 ${token}`);
}
for (const hex of ["#3B82F6", "#10B981", "#F59E0B", "#06B6D4", "#8B5CF6"]) {
  assert(!trendChart.includes(hex), `趋势图不再硬编码 ${hex}`);
}
assert(trendChart.includes('label: "Prompt"'), "Input 序列更名为 Prompt");
assert(trendChart.includes('label: "缓存命中率（默认口径）"'), "趋势图命中率标明固定默认口径");
assert(overviewMetrics.includes("仅影响本页概况卡片"), "概况命中率开关标明适用范围");
assert(overviewMetrics.includes("趋势图、近 30 天摘要和请求列表固定使用默认口径"), "概况 Tooltip 说明其它区域固定默认口径");
const hitChart = read("components/charts/CacheHitRateChart.vue");
assert(hitChart.includes("--c-rate"), "命中率环命中色读 --c-rate");
assert(hitChart.includes("--line-soft"), "命中率环轨道读 --line-soft");

// ── 接入中心：Anthropic 占位不可接入 ──
const access = read("views/AccessView.vue");
assert(access.includes(':disabled="!item.supported"'), "不支持的接入方式按钮禁用");
assert(access.includes("!selected?.supported"), "选择入口兜底阻止不支持项");
assert(access.includes("clients.value.find("), "脚本内读取 computed 的 value，支持项保持可切换");
assert(!access.includes("计划中"), "移除不支持项的「计划中」徽标");
assert(!access.includes("Anthropic 暂为接入占位"), "移除占位说明句");
assert(css.includes(".access-client:disabled"), "接入项提供禁用态样式");

// ── P7 接入中心：两组 rail、来源命名、只读 API 密钥与右栏 01/02/03 ──
assert(access.includes("对外提供服务") && access.includes("接入模型来源"), "rail 分为对外提供服务与接入模型来源两组");
assert(access.includes('<h2 class="type-section access-rail-title">'), "分组标题使用 type-section");
for (const label of ["共享入口", "Cursor 接入", "ChatGPT 订阅", "xAI 订阅", "Claude 订阅", "API 密钥"]) {
  assert(access.includes(label), `rail 包含「${label}」`);
}
for (const oldName of ['name: "Codex"', 'name: "Grok"', 'name: "Anthropic"', "封神 · 不支持"]) {
  assert(!access.includes(oldName), `rail 不再使用旧名 ${oldName}`);
}
assert(/supported:\s*false[\s\S]{0,300}?暂不支持|暂不支持[\s\S]{0,300}?supported:\s*false/.test(access), "Claude 标暂不支持且不可选");
assert(access.includes(':aria-disabled="!item.supported ? \'true\' : undefined"'), "不支持的 rail 项暴露 aria-disabled");
assert(access.includes("access-rail-readonly"), "API 密钥为只读 rail 项");
assert(access.includes("在模型页管理"), "API 密钥旁注在模型页管理");
assert(/access-rail-readonly[\s\S]{0,500}?to="\/models"[\s\S]{0,120}?到模型页查看/.test(access), "API 密钥提供到模型页查看链接");
assert(!/access-rail-readonly[\s\S]{0,500}?@click/.test(access), "API 密钥只读项不触发路由选择");
assert(access.includes("subscriptionRailState"), "订阅 rail 状态来自账户读取");
assert(access.includes("groupModelsBySource"), "已接入模型摘要复用来源分组");
assert(access.includes('>01<') && access.includes('>02<') && access.includes('>03<'), "右栏使用 01/02/03 编号分段");
for (const title of ["账号", "模型关联", "已接入模型"]) {
  assert(access.includes(title), `右栏段标题「${title}」`);
}
assert(!access.includes("自动同步"), "不提供同步开关");
assert(!access.includes("上次同步") && !access.includes("本次发现"), "不显示同步结果计数");
assert(access.includes("暂无模型"), "无模型时显示暂无模型");
assert(!access.includes("<Switch"), "接入页右栏不引入开关控件");
assert(/\.access-rail-group\s*\{/.test(css), "rail 分组使用独立间距");
assert(/\.access-rail-readonly\s*\{/.test(css), "只读 rail 项有独立样式");
assert(/\.access-section-head\s*\{/.test(css), "右栏编号段标题有独立样式");
assert(/\.access-split\s*\{[^}]*210px/.test(css), "≤1080 窄窗 rail 收窄到 210px");

console.log("ui density structure tests passed");

// ── 设置页广告项：内容服务未接入，保留位置但灰化不可点 ──
const settings = read("views/SettingsView.vue");
assert(settings.includes('label="广告内容"'), "保留广告内容开关位置");
assert(
  /label="广告内容"[\s\S]{0,260}?disabled/.test(settings),
  "广告内容开关灰化不可点击",
);
assert(settings.includes("内容服务暂未接入"), "说明广告内容暂不可用");
console.log("ads settings structure tests passed");

// ── P4 设置页：分区导航 + 单列文档 + 编号分组 ──
const settingsDoc = read("views/SettingsView.vue");
const settingsCss = read("style/global.css");
assert(settingsDoc.includes('class="settings-rail"'), "设置页使用左侧分区导航");
assert(settingsDoc.includes('aria-pressed="settingsPanel === section.id"'), "分区导航用 aria-pressed 表达选中");
assert(settingsDoc.includes('class="settings-detail"'), "详情区独立滚动");
assert(settingsDoc.includes('class="settings-document"'), "内容按单列文档排版");
assert(settingsDoc.includes('class="settings-group-title"'), "分组使用编号标题");
assert((settingsDoc.match(/class="settings-group-title"/g) || []).length >= 4, "四个分区均有编号分组");
assert((settingsDoc.match(/class="type-num"/g) || []).length >= 4, "分组编号复用等宽数字层级");
assert((settingsDoc.match(/class="settings-title"/g) || []).length === 3, "P12 其余三个分区保留一级文档标题，基本分区不重复标题");
assert(!settingsDoc.includes("page-title-row"), "设置页不再使用旧标题行");
assert(!settingsDoc.includes('class="grid2"'), "基本设置不再使用双列卡片");
assert(settingsDoc.includes("LocaleSelect") && settingsDoc.includes("计划中"), "语言保留禁用并标注计划中");
assert(settingsDoc.includes("persistScopedUserConfig(\"settings\")"), "保存仍走 settings 作用域");
assert(settingsDoc.includes('class="config-action-bar"'), "保存栏保留");
assert(/\.settings-body\s*\{[^}]*grid-template-columns:\s*200px minmax\(0,\s*1fr\)/.test(settingsCss), "桌面分区导航 200px");
assert(/\.settings-document\s*\{[^}]*max-width:\s*var\(--content-max\)/.test(settingsCss), "内容区读取共享最大宽");
const settingsMedia1080 = settingsCss.slice(settingsCss.indexOf("@media (max-width: 1080px)"), settingsCss.indexOf("@media (max-width: 760px)"));
assert(settingsMedia1080.includes(".settings-body"), "≤1080 收窄分区导航");
for (const panel of ["basic", "logs", "network", "recovery"]) {
  const start = settingsDoc.indexOf(`v-show="settingsPanel === '${panel}'"`);
  const next = settingsDoc.indexOf('v-show="settingsPanel ===', start + 1);
  const source = settingsDoc.slice(start, next < 0 ? settingsDoc.indexOf('class="config-action-bar"', start) : next);
  assert((panel === "basic" ? !source.includes('class="settings-title"') : source.includes('class="settings-title"')) && source.includes('class="settings-group-title"'), `${panel} 保留编号分组，非基本分区保留标题`);
  assert(source.includes('class="settings-row') || source.includes('class="settings-field-row"'), `${panel} 使用文档设置行`);
}
for (const binding of [
  "loginItemEnabled", "handleLoginItemChange", "!appState.exitOnWindowClose",
  "appState.showDockIcon", "appState.hideWindowOnStartup", "appState.advertisingEnabled",
  "appState.updateCheckOnStartup", "appState.observabilityMode", "appState.observabilityRetentionDays",
  "appState.observabilityMaxDiskMB", "appState.outboundProxy.enabled", "appState.outboundProxy.url",
  "handleClearClosedSessions", "handleClearAllLogs", "handleReloadConfig", "configSectionStatusText(\"settings\")",
]) {
  assert(settingsDoc.includes(binding), `文档重排保留控件/操作绑定 ${binding}`);
}
assert(settingsDoc.includes('min="1"') && settingsDoc.includes('max="90"'), "保留天数范围不变");
assert(settingsDoc.includes('min="64"') && settingsDoc.includes('max="10240"') && settingsDoc.includes('step="64"'), "日志容量范围与步长不变");
assert(settingsDoc.includes('allow-visibility-toggle'), "代理地址保留隐藏/显示");
assert(settingsDoc.includes("确认清空") && settingsDoc.includes("确认清理"), "危险操作仍需确认");
assert(/\.settings-detail\s*\{[^}]*display:\s*flex[^}]*min-height:\s*0/.test(settingsCss) && /\.settings-scroll\s*\{[^}]*min-height:\s*0[^}]*overflow-y:\s*auto/.test(settingsCss), "P12 详情 flex 列保留高度约束，内容内层独立纵向滚动");
assert(/\.settings-row, \.settings-field-row\s*\{[^}]*border-bottom:/.test(settingsCss), "设置行分隔线贯穿文档");
console.log("settings document structure tests passed");

// ── P9：默认值、导航竖条、接入滚动、模型底栏与总览布局修订 ──
const p9Css = read("style/global.css");
const rootStart = p9Css.indexOf(":root {", p9Css.indexOf("配色：亮色"));
const rootBlock = p9Css.slice(rootStart, p9Css.indexOf("}", rootStart));
assert(rootBlock.includes("--paper: #f6f5f1") && rootBlock.includes("--accent: #1c6b47"), "首帧兜底令牌为暖白·墨绿");
assert(!/^:root,\s*\[data-palette="xuanshi"\]/m.test(p9Css), "默认块不再与宣纸合并，避免宣纸被暖白覆盖");
assert(/\[data-palette="xuanshi"\]\s*\{[^}]*--paper:\s*#f7f3ea/.test(p9Css), "宣纸显式块保留原值");
assert(/\[data-theme="dark"\]\s*\{[^}]*--paper:\s*#131511/.test(p9Css), "暗色兜底令牌为暖白");
assert(
  /\[data-theme="dark"\]\s*\{[^}]*--paper:\s*#131511[\s\S]{0,1200}?\[data-theme="dark"\]\[data-palette="xuanshi"\]\s*\{[^}]*--paper:\s*#15120e/.test(p9Css),
  "暗色默认与宣纸显式块分离且各自保留",
);
assert(/\.app-tabs\s*\{[^}]*overflow-x:\s*auto[^}]*overflow-y:\s*hidden|\.app-tabs\s*\{[^}]*overflow-y:\s*hidden[^}]*overflow-x:\s*auto/.test(p9Css), "导航保留横向滚动且禁止纵向滚动条");
assert(/\.access-split\s*\{[^}]*grid-template-rows:\s*minmax\(0,\s*1fr\)/.test(p9Css), "接入分栏约束隐式行高，右栏可滚动");
assert(modelConfig.includes('class="page-shell page-shell--fill model-page'), "模型页根节点提供 model-page 作用域");
assert(/(^|\})\s*\.model-page \.config-action-bar,\s*\.settings-detail > \.config-action-bar \{ padding:[^}]*border-top: 1px solid var\(--color-surface-muted\)[^}]*background: var\(--color-card-foot\)/.test(p9Css), "P12 模型与设置保存栏沿用 card-foot 背景与上边框令牌");
assert(!p9Css.includes(".settings-page > .config-action-bar"), "P12 设置保存栏不再由页面根节点承载");
assert(/\.model-main > \.config-action-bar\s*\{[^}]*border-radius:\s*0 0 var\(--radius-card\) 0/.test(p9Css), "P12 模型底栏位于列表列、右下跟随卡片圆角");
assert(/\.model-layout\.model-layout--single \.model-main > \.config-action-bar\s*\{[^}]*border-radius:\s*0 0 var\(--radius-card\) var\(--radius-card\)/.test(p9Css), "P12 模型单列恢复双下圆角");
assert(/\.settings-detail > \.config-action-bar\s*\{[^}]*margin:\s*0 var\(--page-pad-x\) 12px[^}]*border-radius:\s*12px/.test(p9Css), "P12 设置底栏宽度贴合详情列内边距");

const heroStart = overviewMetrics.indexOf('<section class="home-hero"');
const heroBlock = overviewMetrics.slice(heroStart, overviewMetrics.indexOf("</section>", heroStart));
assert(heroBlock.includes("<CacheHitRateChart") && heroBlock.includes("<Tooltip"), "环形图与命中率 Tooltip 并入 Hero 主行");
assert(heroBlock.includes("cacheTooltipContent"), "公式说明并入 Hero 主行");
assert(!overviewMetrics.includes("home-rate-control"), "删除独立的命中率控制行");
assert(!p9Css.includes(".home-rate-control"), "清理命中率控制行样式");
assert(/\.home-hero-number\s*\{[^}]*grid-column:\s*1\s*\/\s*-1/.test(p9Css), "大数字跨列占据主行宽度");
assert(/\.home-hero-chart\s*\{[^}]*grid-column:\s*1\b/.test(p9Css) && /\.home-hero-detail\s*\{[^}]*grid-column:\s*2\b/.test(p9Css), "环形图与说明同排左右并置");
assert(heroBlock.includes('class="home-hero-detail"') && !heroBlock.includes("home-hero-formula"), "说明块并排于环形图右侧");
assert(heroBlock.includes('class="home-kpis"') && !overviewMetrics.includes('缓存替您省了'), "P11 中间承载既有 KPI，不把缓存成本误称为节省金额");

assert(!home.includes('OverviewAside'), "P11 整体移除右栏及其刷新入口");

assert(!settingsDoc.includes("settings-hint"), "删除设置 rail 提示");
assert(!p9Css.includes(".settings-hint"), "清理 settings-hint 样式");
assert((settingsDoc.match(/点击即时应用，保存设置后保留/g) || []).length === 2, "仅保留界面主题与界面配色项内说明");

console.log("P9 layout and defaults structure tests passed");

// ── P10：小窗口、服务分组与总览四视图切换 ──
const p10Home = read("views/Home.vue");
const p10Metrics = read("components/home/OverviewMetrics.vue");
const p10Analytics = read("components/HomeAnalyticsPanel.vue");
const p10Css = read("style/global.css");
const p10Runner = readFileSync(new URL("../../internal/app/runner.go", import.meta.url), "utf8");
const p10Subscription = read("components/SubscriptionAuthPanel.vue");

// 窗口尺寸断言抽成函数：定稿为默认 980×700、最小 980×640；
// 负例在内存中伪造错误高度，验证断言确实锁定 700，而不是宽松匹配。
function assertWindowSize(source) {
  assert(/^\s*Width:\s+980,/m.test(source) && /^\s*Height:\s+700,/m.test(source), "P10 默认窗口 980×700");
  assert(/^\s*MinWidth:\s+980,/m.test(source) && /^\s*MinHeight:\s+640,/m.test(source), "P10 最小窗口 980×640");
}
assertWindowSize(p10Runner);
assert.throws(() => assertWindowSize(p10Runner.replace(/^\s*Height:\s+700,/m, "Height: 650,")), /P10 默认窗口 980×700/, "P10 高度不符时必须失败");
assert.throws(() => assertWindowSize("MinWidth: 980,\nMinHeight: 640,"), /P10 默认窗口 980×700/, "P10 最小尺寸不能代替默认尺寸");

assert(p10Home.includes('const homeView = ref("overview")'), "Home 默认总览 Tab");
assert(p10Home.includes('role="tablist"') === false, "tablist 由共同头部组件渲染");
assert(p10Metrics.includes('role="tablist"') && p10Metrics.includes('aria-label="统计视图"'), "共同头部提供 tablist 语义");
assert(/class="home-view-tabs"\s+role="tablist"[\s\S]{0,600}?role="tab"/.test(p10Metrics) && !/class="seg home-view-tabs"/.test(p10Metrics), "P12 tablist 直接承载文字 Tab，不套胶囊分组");
assert(p10Metrics.includes('v-for="tab in HOME_VIEW_TABS"') && p10Metrics.includes('role="tab"'), "共同头部循环渲染四个 tab");
for (const label of ["总览", "趋势", "请求"]) {
  assert(p10Metrics.includes(`label: "${label}"`), `Tab 包含「${label}」`);
}
assert(p10Metrics.includes("aria-selected") && p10Metrics.includes(":tabindex="), "Tab 暴露选中态与 roving tabindex");
assert(p10Metrics.includes('role="tabpanel"') && p10Metrics.includes("aria-labelledby"), "内容区提供 tabpanel 语义");
for (const key of ["ArrowRight", "ArrowLeft", "Home", "End"]) {
  assert(p10Metrics.includes(`"${key}"`), `Tab 支持键盘 ${key}`);
}
assert(/v-if="view === 'overview'"/.test(p10Metrics), "总览仅渲染 Hero/KPI 分支");
assert(/v-else[\s\S]{0,260}?class="home-analytics-panel"/.test(p10Metrics), "非总览只渲染对应分析内容");
assert(!p10Analytics.includes('"view-change"') && !p10Analytics.includes('aria-label="分析视图"'), "移除分析面板内重复三视图切换");
assert(!p10Analytics.includes("emit('view-change'"), "分析面板不再发出 view-change");
assert(p10Home.includes("syncRequestListFilterOptions") && p10Home.includes("syncRequestList()"), "切回请求复用现有筛选与加载函数");
{
  const handler = p10Home.slice(p10Home.indexOf("async function handleHomeViewChange"));
  const handlerBody = handler.slice(0, handler.indexOf("\n}"));
  assert(
    handlerBody.indexOf("if (view === homeView.value)") > -1 &&
      handlerBody.indexOf("if (view === homeView.value)") < handlerBody.indexOf("homeView.value = view;"),
    "重复点击当前 Tab 在赋值前返回，不重复进入请求分支",
  );
}
assert(!p10Home.includes("updateRequestListFilters({})"), "切回请求不重置页码");
assert(p10Home.includes('const homeView = ref("overview")') && p10Home.includes(':view="homeView"'), "Home 持有三视图状态");

assert(/\.home-hero-number\s*\{[^}]*font-size:\s*clamp\(40px,[^}]*48px/.test(p10Css), "命中率字号收到 40–48px");
assert(!/\.home-hero-number\s*\{[^}]*104px/.test(p10Css), "移除 104px 命中率");
assert(/\.home-hero\s*\{[^}]*padding:\s*2px 0/.test(p10Css), "P12 进一步压缩 Hero 上下留白至 2px");
assert(/\.home-svc-line \.home-service-card\s*\{[^}]*border:\s*1px/.test(p10Css), "服务卡使用轻量分组边界");
assert(/\.home-svc-line \.home-service-card\s*\{[^}]*background:\s*var\(--color-surface\)/.test(p10Css), "服务分组使用纸色底");
assert(p10Css.includes(".home-view-tabs"), "四视图 Tab 有局部样式");
assert(!p10Home.includes('OverviewAside'), "P11 运行信息随右栏移除");

assert(p10Subscription.includes("subscription-access-panel--compact"), "订阅面板启用局部紧凑作用域");
assert(
  /v-if="accountCount > 0"[\s\S]{0,80}?class="subscription-account-footer"/.test(p10Subscription),
  "无账号时不显示与空态重复的“未配置”页脚",
);
assert(/\.subscription-access-panel--compact \.subscription-mode-card\s*\{[^}]*padding:/.test(p10Css), "紧凑模式卡局部缩小内边距");
assert(/\.subscription-access-panel--compact \.subscription-account-card\s*\{[^}]*min-height:\s*0/.test(p10Css), "取消订阅卡强制最小高度");
assert(/\.subscription-access-panel--compact \.subscription-account-empty\s*\{[^}]*min-height:\s*0/.test(p10Css), "空态不再强制撑高");
assert(!/\.subscription-access-panel--compact \.subscription-account-card\s*\{[^}]*320px/.test(p10Css), "紧凑订阅卡不含 320px 最小高");
assert(p10Css.indexOf(".subscription-access-panel--compact") > p10Css.indexOf(".subscription-access-panel {"), "紧凑覆盖只作用于订阅面板");
console.log("P10 compact tabs and groups structure tests passed");

// P12：热力图移入总览，保持状态、可访问标记与唯一加载链。
const heatmap = read("components/home/ActivityHeatmap.vue");
assert(/v-if="view === 'overview'"[\s\S]*?<ActivityHeatmap[\s\S]*?<\/template>/.test(overviewMetrics), "热力图在总览分支内");
for (const [binding, attribute, stateField] of [
  ["activityDaily", "activity-daily", "homeActivityDaily"],
  ["activityLoading", "activity-loading", "homeActivityLoading"],
  ["activityError", "activity-error", "homeActivityError"],
]) {
  assert(overviewMetrics.includes(binding) && home.includes(`:${attribute}="appState.${stateField}"`), `总览接线 ${binding}`);
  assert(!p10Analytics.includes(binding), `分析面板移除 ${binding}`);
}
assert(home.includes('@retry-activity="loadActivityDaily"'), "热力图重试回到唯一加载器");
assert(!p10Analytics.includes("activityLevel") && !p10Analytics.includes("近 52 周活跃度"), "分析面板移除活跃度分支");
assert(!home.includes('"activity",'), "Home 允许值不再包含活跃度");
for (const token of ['role="img"', 'aria-label="近 52 周每日调用次数"', ':title="`${cell.date}: ${formatCompactInteger(cell.value)} 次调用`"', '加载中...', '暂无近 52 周活跃度数据', 'v-if="activityError"', "emit('retry')", 'weekdayLabels', 'monthLabels', 'activityLevel', 'buildActivityCells', 'isActivityEmpty', '<span>少</span>', '<span>多</span>']) assert(heatmap.includes(token), `热力图保留 ${token}`);
assert(/\.home-view-tabs button \{[^}]*border:\s*0[^}]*border-radius:\s*0[^}]*background:\s*transparent/.test(css), "Tab 无胶囊");
assert(/\.home-view-tabs button\.is-on\s*\{[^}]*font-weight:\s*600[^}]*inset 0 -2px 0 var\(--accent\)/.test(css), "选中为 2px 下划线");
assert(/\.home-view-header\s*\{[^}]*padding-bottom:\s*8px[^}]*border-bottom:\s*1px/.test(css), "Tab 行 8px 与分隔线");
assert(/\.home-analytics-panel\s*\{[^}]*padding-top:\s*12px/.test(css), "非总览面板分隔线到内容 12px");
// P12 650 高度预算：只压缩留白，热力图格子/月份/图例与 Tab 8/12px 节奏保持不变。
const heightBudget = [
  [/\.home-svc-line\s*\{[^}]*padding-bottom:\s*4px/, "服务区下留白收到 4px"],
  [/\.home-svc-line \.home-service-card\s*\{[^}]*padding:\s*10px 16px/, "服务卡纵向内距收到 10px"],
  [/\.home-svc-line \.ui-card-body\s*\{[^}]*padding:\s*0 0 4px[^}]*gap:\s*4px/, "服务卡正文下留白与行距收到 4px"],
  [/\.home-hero\s*\{[^}]*padding:\s*2px 0/, "Hero 上下留白收到 2px"],
  [/\.home-hero-rate\s*\{[^}]*row-gap:\s*4px/, "Hero 内部行距收到 4px"],
  [/\.home-heatmap\s*\{[^}]*margin-top:\s*12px/, "热力图与内容线保持 12px"],
];
for (const [pattern, label] of heightBudget) assert(pattern.test(css), `P12 高度预算：${label}`);
assert(/class="home-metrics-content flex flex-col gap-3"/.test(overviewMetrics), "P12 分隔线到内容保持 12px（gap-3）");
assert(!/\.home-svc-line\s*\{[^}]*border-bottom/.test(css), "P12 服务卡区域下方不再有横向分隔线");
assert(heatmap.includes('class="mt-1.5 overflow-x-auto"') && heatmap.includes('class="heat-month-track"') && heatmap.includes('class="heat-legend mt-2 flex items-center justify-end gap-1'), "P12 热力图标题、月份轨道、图例内距压缩且全部保留");
assert(heatmap.includes("grid-flow-col grid-rows-7 gap-x-[3px] gap-y-[2px]"), "P12 热力图仅压缩行间距，格子尺寸不变");
assert(heatmap.includes("h-3 w-3") && heatmap.includes("monthLabels") && heatmap.includes("<span>少</span>"), "P12 热力图格子、月份标签与图例均保留");
assert(/\.home-view-tabs\s*\{[^}]*gap:\s*20px/.test(css), "P12 Tab 文字彼此留出间距");
assert(heatmap.includes('class="home-heatmap"') && /\.home-heatmap\s*\{[^}]*margin-top:\s*12px/.test(css), "热力图根类名与样式一致且有 12px 上间距");
assert(!access.includes('page-title-row') && !modelConfig.includes('page-title-row'), "接入和模型删除重复标题行");
assert(/access-rail-title[\s\S]*?group.title[\s\S]*?access-rail-note[\s\S]*?group.note[\s\S]*?<\/h2>/.test(access), "rail 说明合并到标题一行");
assert(/access-section-title">配置[\s\S]*?configSectionCopy[\s\S]*?<\/h2>/.test(access), "配置说明合并到标题一行");
// 只做实际父子关系检查：按标签栈取最近的 `.config-action-bar` 祖先，忽略 <template> 与组件节点。
const { parse: parseSfc } = await import("@vue/compiler-sfc");
function footerAncestors(source, filename) {
  const { content } = parseSfc(source, { filename }).descriptor.template;
  const ancestors = [];
  const stack = [];
  const element = /<!--[\s\S]*?-->|<(\/?)([A-Za-z][\w.-]*)((?:"[^"]*"|'[^']*'|[^>"'])*?)(\/?)>/g;
  for (const match of content.matchAll(element)) {
    const [, closing, tag, attributes, selfClosing] = match;
    if (!tag) continue;
    const classes = (attributes.match(/\bclass="([^"]*)"/) || [])[1] || "";
    if (closing) {
      const openIndex = stack.map((item) => item.tag).lastIndexOf(tag);
      if (openIndex >= 0) stack.length = openIndex;
      continue;
    }
    if (classes.split(/\s+/).includes("config-action-bar")) ancestors.push(stack.map((item) => item.classes).join(" > "));
    if (!selfClosing) stack.push({ tag, classes });
  }
  return ancestors;
}
function hasDescendantFooter(source, filename, parentClass) {
  return footerAncestors(source, filename).some((chain) => chain.split(" > ").some((classes) => classes.split(/\s+/).includes(parentClass)));
}
assert(hasDescendantFooter(modelConfig, "ModelConfig.vue", "model-main"), "模型底栏属于列表列");
assert(hasDescendantFooter(settingsDoc, "SettingsView.vue", "settings-detail"), "设置底栏属于详情列");
assert(!hasDescendantFooter(settingsDoc, "SettingsView.vue", "settings-rail"), "设置底栏不再横跨分区导航");
assert(!settingsDoc.includes('settings-basic-title'), "基本设置不存在悬空标题引用");

// P12 追补：月份标签按周列定位、图例收进网格列、价值估算下方近 30 天摘要。
const heatBlocks=[
  [/class="heat-month-track"/, "月份标签使用相对定位轨道"],
  [/:style="\{ left: `\$\{month\.weekIndex \* WEEK_COLUMN_PX\}px` \}"/, "月份标签 left = weekIndex × 15px"],
    [/MIN_LABEL_WEEKS = 4/, "相邻月份标签不足 4 周时跳过"],
  [/text = `\$\{year\}年\$\{monthText\}`/, "跨年首个标签与 1 月标签带年份"],
  [/class="heat-column"/, "图例与月份同属网格列容器"],
  [/class="heat-legend[^"]*"[\s\S]{0,200}?<span>少<\/span>[\s\S]{0,400}?<span>多<\/span>/, "图例位于网格列内、少到多完整"],
  [/WEEK_COLUMN_PX = 15/, "标签步长与格子+横距一致"],
];
for (const [re,label] of heatBlocks) assert(re.test(heatmap), `P12 热力图：${label}`);
assert(/\.heat-month \{[^}]*white-space: nowrap[^}]*font-size: 10px/.test(css) && !/\.heat-month[^}]*transform:/.test(css), "P12 热力图月份标签 10px 单行不旋转");
assert(/\.heat-month-track\s*\{[^}]*position:\s*relative/.test(css) && /class="heat-legend mt-2 flex items-center justify-end/.test(heatmap), "热力图轨道相对定位、图例右对齐到网格列");

const homeStateSource = read("state/appState.js");
const homeLoads = (homeStateSource.match(/getHomeMetricsReport\("30d"\)/g) || []).length;
assert(homeLoads === 1 && /return syncHomeRecentSummary\(\)/.test(home), "近 30 天摘要只有一处加载函数");
assert(/onMounted\(\(\) => \{[\s\S]{0,400}?syncHomeRecentSummary\(\)/.test(home), "挂载时加载近 30 天摘要");
assert((home.match(/await loadRecentSummary\(\)/g)||[]).length>=2, "刷新与重置后同步重载摘要");
assert(/:recent-summary="appState\.homeRecentSummary"/.test(home) && /recentSummary: \{ type: Object/.test(overviewMetrics), "摘要经 OverviewMetrics 传入");
assert(overviewMetrics.includes("近 30 天") && overviewMetrics.includes("title=\"非实际账单\""), "摘要标题与账单说明");
const recentBlock=overviewMetrics.slice(overviewMetrics.indexOf("home-hero-recent"));
assert(/providerCallsTotal/.test(overviewMetrics) && /cacheHitRate/.test(overviewMetrics) && /recentSummaryRows\.cost/.test(recentBlock), "摘要覆盖请求/命中率/估算价值");
assert(/recentSummaryRows/.test(overviewMetrics) && /"—"/.test(overviewMetrics), "无数据摘要显示破折号");
assert(!overviewMetrics.includes("<dl") && !overviewMetrics.includes("<dt"), "P12 摘要不再使用独立三行 dl");
assert(/<p[\s\S]{0,80}?class="home-hero-recent[^"]*text-\[11px\][^"]*"[^>]*>[\s\S]{0,500}?近 30 天[\s\S]{0,500}?请求[\s\S]{0,500}?命中[\s\S]{0,500}?约[\s\S]{0,500}?<\/p>/.test(overviewMetrics), "P12 摘要压缩为单段行内结构（标题+三项值）");
assert(/home-hero-recent[\s\S]{0,300}?title="非实际账单"/.test(overviewMetrics), "P12 摘要保留非实际账单提示");
assert(!/home-hero-recent[\s\S]{0,600}?<\/p>[\s\S]{0,80}?非实际账单<\/p>/.test(overviewMetrics), "P12 摘要不追加独立备注行");

console.log("P12 polish structure tests passed");
