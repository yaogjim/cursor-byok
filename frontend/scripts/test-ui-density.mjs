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
assert(home.includes('class="home-svc-line"') && home.includes('class="home-aside"'), "总览使用服务状态行与独立右栏");
const overviewMetrics = read("components/home/OverviewMetrics.vue");
const overviewAside = read("components/home/OverviewAside.vue");
assert(home.includes('components/home/OverviewMetrics.vue') && home.includes('<OverviewAside'), "新展示组件接入真实首页");
assert(overviewMetrics.includes('class="home-hero"') && overviewMetrics.includes('class="home-kpis"'), "Hero 与四指标分层");
for (const binding of ['selectedCacheHitRate', 'validTurnsTotal', 'invalidTurnsTotal', 'providerCallsTotal', 'requestTokensTotal', 'estimatedTokenCost.total', 'saveIncludeCacheWriteInHitRate', '<CacheHitRateChart', 'emit(\'refresh\')', 'emit(\'reset\')', '<slot name="analytics"']) {
  assert(overviewMetrics.includes(binding), `重排保留指标与操作 ${binding}`);
}
assert(!overviewMetrics.includes('缓存节省'), "按裁定不显示缺少价格来源的节省金额");
const asideData = read("components/home/asideData.js");
assert(asideData.includes('account.state !== "ready"') && asideData.includes("hasUsedPercent") && asideData.includes("Number(right.active) - Number(left.active)"), "订阅必须存在百分比、ready 且 active 优先");
assert(overviewAside.includes('account.usedPercent') && overviewAside.includes('account.resetAt') && overviewAside.includes('未连接'), "订阅真实用量、重置时间与未连接降级");
assert(asideData.includes("OVERVIEW_RECENT_REQUEST_LIMIT = 4") && asideData.includes(".slice(0,"), "最近请求截取最新4条");
assert(overviewAside.includes('pageSize: OVERVIEW_RECENT_REQUEST_LIMIT') && overviewAside.includes('range: "30d"'), "最近请求独立读取近30天，不受主列表筛选分页影响");
assert(overviewAside.includes("buildOverviewSubscriptionAccounts") && overviewAside.includes("takeOverviewRecentRequests"), "右栏消费抽取后的纯函数模块");
assert(overviewAside.includes('netProxyActive') && overviewAside.includes('netProxyHttps') && overviewAside.includes('model.enabled'), "代理与模型来自实际状态");
assert(!overviewAside.includes('启动时长') && !overviewAside.includes('出站延迟'), "删除无数据源示意指标");
assert(/\.home-body\s*\{[^}]*250px/.test(read('style/global.css')), "右栏桌面宽250px");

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
assert((settingsDoc.match(/class="settings-title"/g) || []).length === 4, "四个分区各有一级文档标题");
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
  assert(source.includes('class="settings-title"') && source.includes('class="settings-group-title"'), `${panel} 保留标题与编号分组`);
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
assert(/\.settings-detail\s*\{[^}]*overflow-y:\s*auto/.test(settingsCss), "详情内容独立纵向滚动");
assert(/\.settings-row, \.settings-field-row\s*\{[^}]*border-bottom:/.test(settingsCss), "设置行分隔线贯穿文档");
console.log("settings document structure tests passed");
