# P10 · 小窗口、服务分组与四视图切换

用户反馈已形成获批实施计划：`/Users/yaogj/.claude/plans/recursive-wondering-zebra.md`。执行者须完整读取该计划；本工单限定实施范围与交付责任。

## 范围与验收

- 默认主窗口 980×650，最小 980×640；截图 @2x 推算，不声称已实测。
- Cursor/Gateway 各轻量 group，保留全部操作、状态、错误和禁用原因。
- Home 持有 overview/trend/activity/requests，默认 overview；共同头部四 Tab，具有语义与键盘切换。总览仅 Hero/KPI，其余只对应分析内容；无重复三视图控件。广告、会话刷新/重置含义不变。
- 切回请求不得通过 updateRequestListFilters({}) 重置页码，复用 syncRequestListFilterOptions/syncRequestList；筛选与翻页的既有业务不变。
- 命中率字体 40–48px、减少空白；96px 环形图不重设计。完整口径留 Tooltip，正文减少重复。空值、缓存口径保存不变。
- OverviewAside 只删除系统代理 dt/dd 和 proxyAddress，保留其余三节及页脚代理提示。
- Codex/Grok 接入面板局部压缩模式卡和账号空态，取消强制 320px 空态撑高，不影响 UnsupportedClientPanel。保留凭据提示、账号列表滚动、授权所有按钮和错误态。

## 流程与边界

1. 先完整读获批计划、涉及源码和适用测试，按 TDD 一个测试起步 RED → 实现 → GREEN。无需重复审批；遇到业务/权限/范围变化停手。
2. 不新增依赖/共享抽象，不修改共享 SegmentedControl API、不加 watch；不改图表算法/色板/请求列表业务。
3. P9 已有工作区修改是基线，勿覆盖。build/* 版本文件与 p8-desktop.md 既有改动不属于 P10，不动。不 commit/push。
4. 执行者仅写 `evidence/p10.md` 与相关实现/测试/i18n 扫描派生；设计/计划/execution/todo/process 主控更新。
5. 复用 P9 隔离方法：独立 HOME/TMPDIR、空 PATH、临时 bundle id；不操作安装版、不写真实配置/账号、系统代理/OS 外观/登录项，不请求权限。先复核启动副作用；不安全即阻断，不能改连真实实例。

## 验证

- frontend：test-ui-density、test-ui-feedback、test-request-list、test-config-projection、check-contrast、npm run build；相关组件测试按实际影响选；根目录 go build ./...、git diff --check。
- 实际浏览器点击四 Tab 和键盘切换，只有当前内容显示；合成数据覆盖高命中率/大金额/长模型名；请求筛选分页切走返回不重置（mock 标明）；趋势范围/重试保留。
- 980×650、980×640、1440×900 无页面级横向溢出；暖白亮/暗总览；Codex/Grok 空态和合成账号列表滚动到 03。留截图并实测 Hero/模式卡/空态前后高度。
- 真实隔离桌面确认启动尺寸、默认 Tab、切换/滚动与相关页面；无原生截图权限则记录缺口，不冒充通过。
- 最终回报改动、命令、结果、截图、缺口；证据以同对象同层级为准。
