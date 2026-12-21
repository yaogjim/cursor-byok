#!/usr/bin/env node
// 按场景显式选测的统一入口。
//
//   node scripts/test-scenarios.mjs --list
//   node scripts/test-scenarios.mjs --scenario reports-cross-day --preview
//   node scripts/test-scenarios.mjs -s frontend-i18n -s stream-isolation
//   task test:select -- --list
//
// 设计约束：
//   * 只运行场景表里写死的命令，参数用数组传给子进程，不经过 shell。
//   * 没有显式 --scenario 就不运行任何测试；--preview 只打印计划，不运行测试。
//   * 变更路径（--changed-path）只用于提示，永远不会自动选中或裁定覆盖。
//   * 同一命令被多个场景选中时只执行一次，并保留全部选中原因。
//   * “通过”必须有实际命中的用例：未知场景、没有命中的用例、被跳过、测试失败、
//     环境受阻都不会被报成通过，并通过退出码体现。
//
// 退出码：0 全部通过；1 有失败；2 用法或场景表错误；3 没有失败，但存在未验证项
// （无用例匹配 / 全部跳过 / 环境受阻 / 因 --fail-fast 未执行）。

import { spawn } from "node:child_process";
import {
  existsSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
} from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const REPO_ROOT = fileURLToPath(new URL("../", import.meta.url));

export const STATUS = Object.freeze({
  PASSED: "passed",
  FAILED: "failed",
  NO_MATCH: "no-match",
  SKIPPED: "skipped",
  BLOCKED: "blocked",
});

export const EXIT = Object.freeze({
  OK: 0,
  FAILED: 1,
  USAGE: 2,
  UNVERIFIED: 3,
});

const DEFAULT_GO_TIMEOUT = "15m";
const DEFAULT_COMMAND_TIMEOUT_MS = 30 * 60 * 1000;

// ---------------------------------------------------------------------------
// 前端测试发现规则：与 frontend/scripts/run-tests.mjs 保持一致。
// ---------------------------------------------------------------------------

const FRONTEND_IGNORED_DIRECTORIES = new Set([
  ".git",
  ".vite",
  "coverage",
  "dist",
  "node_modules",
]);

export function discoverFrontendTests(frontendRoot) {
  const found = new Map();
  const walk = (directory, relativeDirectory) => {
    const entries = readdirSync(directory, { withFileTypes: true })
      .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    for (const entry of entries) {
      const relativePath = relativeDirectory
        ? `${relativeDirectory}/${entry.name}`
        : entry.name;
      if (entry.isDirectory()) {
        if (!FRONTEND_IGNORED_DIRECTORIES.has(entry.name)) {
          walk(path.join(directory, entry.name), relativePath);
        }
        continue;
      }
      if (!entry.isFile()) {
        continue;
      }
      if (relativePath.startsWith("scripts/") && /^test-.*\.mjs$/.test(entry.name)) {
        found.set(relativePath, "node-script");
      } else if (
        relativePath.startsWith("src/")
        && /\.test\.(?:js|mjs|cjs)$/.test(entry.name)
      ) {
        found.set(relativePath, "node-test");
      }
    }
  };
  if (existsSync(frontendRoot)) {
    walk(frontendRoot, "");
  }
  return found;
}

// ---------------------------------------------------------------------------
// 场景表
//
// target 种类：
//   go-test     { dir, packages, flags }   go test -json，按包校验命中
//   node-script { dir, file, hitPattern? } node 脚本；退出码 0 且（若给出）输出匹配 hitPattern
//   node-test   { dir, file }              node --test，按 TAP 汇总校验命中
// ---------------------------------------------------------------------------

const goTest = (packages, { dir = ".", flags = [] } = {}) => ({
  kind: "go-test",
  dir,
  packages,
  flags,
});
const feScripts = (...files) => files.map((file) => ({
  kind: "node-script",
  dir: "frontend",
  file: `scripts/${file}`,
}));
const feNodeTests = (...files) => files.map((file) => ({
  kind: "node-test",
  dir: "frontend",
  file: `src/${file}`,
}));

const FORWARDER = "./internal/backend/forwarder";
const STREAM_ISOLATION_RUN = "BidiAppend|R17|ExecResult|InteractionResponse|CancelBatch|RunSSESendFailure|SubagentRecovery";

export const SCENARIOS = [
  {
    name: "frontend-i18n",
    summary: "界面翻译/语言目录（只改文案不选 Go）",
    why: "四语键与占位符一致、语言切换即时可见；纯前端文案改动无需 Go 测试",
    paths: ["frontend/src/i18n/", "frontend/plugins/static-i18n-plugin.js"],
    targets: feScripts("test-i18n-catalog.mjs", "test-i18n-reactivity.mjs"),
  },
  {
    name: "frontend-settings",
    summary: "设置保存、模型卡编辑与单卡删除（R05/R11/R12）",
    why: "保存旧快照不覆盖后续编辑；保存 A 不丢 B；旧连通性结果不覆盖当前测试",
    paths: [
      "frontend/src/state/appState.js",
      "frontend/src/state/configProjection.js",
      "frontend/src/state/modelCatalog.js",
      "frontend/src/state/modelAdapter",
      "frontend/src/components/ModelEditor.vue",
      "frontend/src/components/ModelAdapterTestCard.vue",
      "frontend/src/views/ModelConfig.vue",
      "frontend/src/views/SettingsView.vue",
    ],
    targets: [
      ...feScripts(
        "test-config-save-race.mjs",
        "test-config-projection.mjs",
        "test-model-single-save.mjs",
        "test-model-editor-component.mjs",
        "test-client-api-logging.mjs",
      ),
      ...feNodeTests(
        "state/modelAdapterReasoning.test.js",
        "state/modelAdapterTypeChange.test.js",
      ),
    ],
  },
  {
    name: "frontend-layout",
    summary: "页面布局、密度、反馈与路由（R10/R16）",
    why: "窄窗口结构与默认尺寸、反馈提示、路由兼容与访问控制",
    paths: [
      "frontend/src/layouts/",
      "frontend/src/style/",
      "frontend/src/router/",
      "frontend/src/components/ui/",
      "frontend/tailwind.config.cjs",
    ],
    targets: [
      ...feScripts("test-ui-density.mjs", "test-ui-feedback.mjs"),
      ...feNodeTests("router/access.test.js"),
    ],
  },
  {
    name: "reports-cross-day",
    summary: "请求日志、首页统计与列表（R06/R07/R09/R15，含跨日/时区）",
    why: "日志读写、后端桥接与前端报表读取同一份数据：尾部追加不漏、跨日与时区边界一致、慢旧响应不覆盖新结果",
    paths: [
      "internal/requestlog/",
      "internal/bridge/",
      "internal/historymetrics/",
      "scripts/historymetrics/",
      "frontend/src/state/homeMetrics.js",
      "frontend/src/components/HomeAnalyticsPanel.vue",
      "frontend/src/components/RequestListPanel.vue",
      "frontend/src/components/home/",
      "frontend/src/components/charts/",
      "frontend/src/views/Home.vue",
    ],
    targets: [
      goTest(["./internal/requestlog", "./internal/bridge"]),
      ...feScripts("test-home-metrics-race.mjs", "test-request-list.mjs"),
      ...feNodeTests("state/homeMetrics.test.js"),
    ],
  },
  {
    name: "reports-race",
    summary: "请求日志并发读写的竞态与重复运行",
    why: "并发追加/读取改动时只对 requestlog 做 -race 并重复运行，不扩大到无关包",
    paths: ["internal/requestlog/"],
    targets: [goTest(["./internal/requestlog"], { flags: ["-race", "-count=3"] })],
  },
  {
    name: "config-migration",
    summary: "配置迁移、导入导出与账户目录（R01）",
    why: "迁移保留未知文件、拒绝不安全覆盖、原配置可恢复",
    paths: ["internal/appdata/", "internal/client/", "internal/loginitem/"],
    targets: [goTest(["./internal/appdata", "./internal/client"])],
  },
  {
    name: "config-persistence",
    summary: "持久化字段、模型 ID 与默认模型的后端侧",
    why: "改持久化字段/模型 ID/默认模型时，客户端、后端配置与上游选路一起验证",
    paths: ["internal/client/", "internal/backend/server/config/"],
    targets: [goTest([
      "./internal/client",
      "./internal/backend/server/config",
      "./internal/backend/server/upstream",
    ])],
  },
  {
    name: "account-auth",
    summary: "订阅账户授权与前端账户面板",
    why: "后端授权/脱敏与前端面板消费同一账户结构；前端不得暴露凭据",
    paths: [
      "internal/subscriptionauth/",
      "internal/cursoraccount/",
      "frontend/src/state/subscriptionAccounts.js",
      "frontend/src/components/SubscriptionAuthPanel.vue",
      "frontend/src/components/CursorAccountCard.vue",
    ],
    targets: [
      goTest(["./internal/subscriptionauth", "./internal/cursoraccount"]),
      ...feNodeTests(
        "state/subscriptionAccounts.test.js",
        "components/SubscriptionAuthPanel.test.js",
      ),
    ],
  },
  {
    name: "provider-gateway",
    summary: "模型渠道、供应商协议与网关流（R03/R13/R18）",
    why: "正常结束、截断、半截工具、图片与用量；区分零有效输出与已有输出后的恢复",
    paths: [
      "internal/gateway/",
      "internal/modelchannel/",
      "internal/backend/agent/model/",
    ],
    targets: [goTest(["./internal/gateway", "./internal/backend/agent/model"])],
  },
  {
    name: "responses-adapter",
    summary: "OpenAI Responses 适配器终态（定向）",
    why: "调试 Responses 终态时只跑适配器用例，快速得到命中证据",
    paths: [],
    targets: [goTest(["./internal/gateway"], {
      flags: ["-run", "^TestGatewayResponsesRealOpenAIAdapter"],
    })],
  },
  {
    name: "stream-continuation",
    summary: "续写、历史回放、压缩与请求投影（R04/R14）",
    why: "下一次模型请求保持历史条目顺序，取消与续写不混淆；请求投影改动同时验证 prompt 与 model",
    paths: [
      "internal/backend/agent/prompt/",
      "internal/backend/forwarder/compaction",
      "internal/backend/forwarder/stream_continuation.go",
    ],
    targets: [
      goTest([FORWARDER], { flags: ["-run", "Continuation|PromptReplay|Compaction"] }),
      goTest(["./internal/backend/agent/prompt", "./internal/backend/agent/model"]),
    ],
  },
  {
    name: "stream-isolation",
    summary: "会话流隔离与恢复（R02/R17：幂等、取消、回执、子任务）",
    why: "同一首包幂等、新一轮隔离、晚到回执不串任务、合法旧结果可恢复、失败可重试",
    paths: [
      "internal/backend/forwarder/actor.go",
      "internal/backend/forwarder/broker.go",
      "internal/backend/forwarder/interrupt.go",
      "internal/backend/forwarder/subagent_",
      "internal/backend/forwarder/shell_recovery.go",
      "internal/backend/forwarder/receipt_identity.go",
      "internal/backend/forwarder/stream_source.go",
      "internal/backend/forwarder/retired_pending_ledger.go",
    ],
    targets: [goTest([FORWARDER], { flags: ["-run", STREAM_ISOLATION_RUN] })],
  },
  {
    name: "stream-isolation-race",
    summary: "会话流隔离与恢复的定向竞态和重复运行",
    why: "改并发绑定、持久化或 actor 时，对相关用例做 -race 并重复运行，不跑整包",
    paths: [],
    targets: [goTest([FORWARDER], {
      flags: ["-race", "-count=3", "-run", STREAM_ISOLATION_RUN],
    })],
  },
  {
    name: "stream-message-identity",
    summary: "公共 actor 与协议消息身份（跨包）",
    why: "改消息身份或公共 actor 时，加跑桥接层、core 与整个 forwarder 包，覆盖生产方与消费方",
    paths: [
      "internal/backend/agent/core/",
      "internal/backend/agent/bridge/",
    ],
    targets: [goTest([
      "./internal/backend/agent/bridge/exec",
      "./internal/backend/agent/bridge/interaction",
      "./internal/backend/agent/core",
      FORWARDER,
    ])],
  },
  {
    name: "imported-history",
    summary: "导入历史、Blob 来源与缺失引用（GAP-08/09 离线部分）",
    why: "损坏 Blob、预取与本机来源优先级、空预取；必需引用缺失不能悄悄启动模型",
    paths: [
      "internal/backend/forwarder/checkpoint_blobs.go",
      "internal/backend/forwarder/imported_",
    ],
    targets: [goTest([FORWARDER], { flags: ["-run", "Imported"] })],
  },
  {
    name: "persistence-failure",
    summary: "元数据写失败后保留旧状态与合法重试（GAP-10）",
    why: "失败注入可移植；失败后旧 state 与流镜像可读，修复后重试可提交",
    paths: [
      "internal/backend/forwarder/checkpoint_memory.go",
      "internal/backend/forwarder/request_index.go",
    ],
    targets: [goTest([FORWARDER], { flags: ["-run", "MetadataSync"] })],
  },
  {
    name: "request-prefix",
    summary: "连续两轮出站请求的前缀、工具与动态提示边界（GAP-14）",
    why: "本地模拟接收方捕获实际出站请求；不代表真实缓存命中率",
    paths: [
      "internal/backend/agent/prompt/",
      "internal/backend/forwarder/service.go",
    ],
    targets: [goTest([FORWARDER], { flags: ["-run", "TwoTurnOutbound|Prefix"] })],
  },
  {
    name: "privacy-routing",
    summary: "Tab 中继、网络路由与隐私审计（根模块 + cursor-tab-server 独立模块）",
    why: "保留正确路由与合法授权、不传内部头；日志与审计不记录正文或凭据。两个 Go 模块各自从自己的目录执行",
    paths: [
      "internal/backend/server/upstream/",
      "internal/mitm/",
      "internal/audit/",
      "cursor-tab-server/",
    ],
    targets: [
      goTest([
        "./internal/backend/server/upstream",
        "./internal/mitm",
        "./internal/audit",
      ]),
      goTest(["./..."], { dir: "cursor-tab-server" }),
    ],
  },
  {
    name: "tool-cli-model-pool",
    summary: "独立 CLI 模型池模块",
    why: "独立 go.mod：根目录 go test ./... 不会进入该模块",
    paths: ["tools/cursor-cli-model-pool/", "cursor-cli-docker/"],
    targets: [goTest(["./..."], { dir: "tools/cursor-cli-model-pool" })],
  },
  {
    name: "tool-log-analyzer",
    summary: "独立日志分析器模块",
    why: "独立 go.mod：根目录 go test ./... 不会进入该模块",
    paths: ["tools/log-analyzer/"],
    targets: [goTest(["./..."], { dir: "tools/log-analyzer" })],
  },
  {
    name: "cross-module-contract",
    summary: "跨独立 Go 模块合同（组合场景）",
    why: "公共日志格式、可执行协议或配置格式变动：同时验证根模块路由合同与各独立模块自身合同",
    paths: [],
    includes: ["privacy-routing", "tool-cli-model-pool", "tool-log-analyzer"],
  },
  {
    name: "frontend-full",
    summary: "前端全量测试（等同 npm --prefix frontend test）",
    why: "影响面无法界定，或依赖/构建配置改变时显式选择；不是日常默认",
    broad: true,
    paths: [
      "frontend/package.json",
      "frontend/yarn.lock",
      "frontend/vite.config.js",
      "frontend/scripts/run-tests.mjs",
    ],
    targets: [{
      kind: "node-script",
      dir: "frontend",
      file: "scripts/run-tests.mjs",
      hitPattern: "All \\d+ frontend tests passed",
    }],
  },
  {
    name: "go-wide",
    summary: "根模块 go test ./...（不进入独立模块）",
    why: "公共协议、存储格式、依赖或工具链变更且无法界定影响时显式选择；需先准备生成文件",
    broad: true,
    paths: ["go.mod", "go.sum", "proto/", "gen/"],
    targets: [goTest(["./..."])],
  },
];

/** 只改这些路径时无需行为测试；仍只是提示，不是覆盖结论。 */
export const NO_BEHAVIOR_TEST_PATHS = [
  "docs/",
  "task/",
  ".cursor/",
  "releaselog/",
  "images/",
  "README.md",
  "README_EN.md",
  "CONTRIBUTING.md",
  "CONTRIBUTING_EN.md",
  "LICENSE",
  "release-notes.md",
];

// ---------------------------------------------------------------------------
// 场景表校验与计划构建
// ---------------------------------------------------------------------------

export function readGoModulePath(moduleDir) {
  try {
    const text = readFileSync(path.join(moduleDir, "go.mod"), "utf8");
    const match = /^module\s+(\S+)/m.exec(text);
    return match ? match[1].replace(/^"|"$/g, "") : null;
  } catch {
    return null;
  }
}

function hasWildcard(pkg) {
  return pkg.includes("...");
}

export function validateScenarios(scenarios, root = REPO_ROOT) {
  const errors = [];
  const byName = new Map();
  for (const scenario of scenarios) {
    if (!scenario.name || typeof scenario.name !== "string") {
      errors.push("场景缺少 name");
      continue;
    }
    if (byName.has(scenario.name)) {
      errors.push(`场景名重复：${scenario.name}`);
    }
    byName.set(scenario.name, scenario);
  }

  const frontendDiscovered = discoverFrontendTests(path.join(root, "frontend"));

  for (const scenario of scenarios) {
    const where = `场景 ${scenario.name}`;
    if (!scenario.why) {
      errors.push(`${where}：缺少适用理由 why`);
    }
    const includes = scenario.includes ?? [];
    const targets = scenario.targets ?? [];
    if (includes.length === 0 && targets.length === 0) {
      errors.push(`${where}：既没有 targets 也没有 includes`);
    }
    for (const included of includes) {
      if (!byName.has(included)) {
        errors.push(`${where}：includes 引用了不存在的场景 ${included}`);
      }
    }
    for (const target of targets) {
      const dirAbs = path.resolve(root, target.dir ?? ".");
      if (!existsSync(dirAbs) || !statSync(dirAbs).isDirectory()) {
        errors.push(`${where}：工作目录不存在 ${target.dir}`);
        continue;
      }
      if (target.kind === "go-test") {
        if (!existsSync(path.join(dirAbs, "go.mod"))) {
          errors.push(`${where}：${target.dir} 不是 Go 模块（缺少 go.mod）`);
        }
        if (!target.packages?.length) {
          errors.push(`${where}：go-test 没有包`);
        }
        for (const pkg of target.packages ?? []) {
          if (!(pkg === "." || pkg.startsWith("./"))) {
            errors.push(`${where}：包必须是相对模块的 ./ 路径：${pkg}`);
            continue;
          }
          if (!hasWildcard(pkg) && !existsSync(path.join(dirAbs, pkg))) {
            errors.push(`${where}：包目录不存在 ${target.dir}/${pkg}`);
          }
        }
        const flags = target.flags ?? [];
        if (!Array.isArray(flags) || flags.some((flag) => typeof flag !== "string")) {
          errors.push(`${where}：flags 必须是字符串数组`);
        }
      } else if (target.kind === "node-script" || target.kind === "node-test") {
        const abs = path.join(dirAbs, target.file ?? "");
        if (!target.file || !existsSync(abs)) {
          errors.push(`${where}：测试文件不存在 ${target.dir}/${target.file}`);
        } else if (target.dir === "frontend") {
          const isFullRunner = target.file === "scripts/run-tests.mjs";
          const discovered = frontendDiscovered.get(target.file);
          if (!isFullRunner && discovered !== target.kind) {
            errors.push(
              `${where}：${target.file} 不在前端测试发现规则内（或种类应为 ${discovered ?? "无"}）`,
            );
          }
        }
        if (target.hitPattern) {
          try {
            new RegExp(target.hitPattern);
          } catch {
            errors.push(`${where}：hitPattern 不是合法正则`);
          }
        }
      } else {
        errors.push(`${where}：未知 target 种类 ${target.kind}`);
      }
    }
  }

  // includes 环检测
  const visiting = new Set();
  const done = new Set();
  const visit = (name, chain) => {
    if (done.has(name)) {
      return;
    }
    if (visiting.has(name)) {
      errors.push(`场景 includes 存在环：${[...chain, name].join(" → ")}`);
      return;
    }
    visiting.add(name);
    for (const included of byName.get(name)?.includes ?? []) {
      if (byName.has(included)) {
        visit(included, [...chain, name]);
      }
    }
    visiting.delete(name);
    done.add(name);
  };
  for (const name of byName.keys()) {
    visit(name, []);
  }
  return errors;
}

function expandScenario(name, scenarioByName, chain = []) {
  const scenario = scenarioByName.get(name);
  const here = [...chain, name];
  const entries = [];
  for (const target of scenario.targets ?? []) {
    entries.push({ target, scenario: name, via: here });
  }
  for (const included of scenario.includes ?? []) {
    entries.push(...expandScenario(included, scenarioByName, here));
  }
  return entries;
}

function targetLabel(target) {
  return target.kind === "go-test" ? target.packages.join(" ") : target.file;
}

function mergeReason(command, entry, scenarioByName) {
  const label = entry.via.join(" → ");
  const scenario = scenarioByName.get(entry.scenario);
  let reason = command.reasons.find((item) => item.label === label);
  if (!reason) {
    reason = {
      label,
      scenario: entry.scenario,
      selectedBy: entry.via[0],
      why: scenario.why,
      targets: [],
    };
    command.reasons.push(reason);
  }
  const text = targetLabel(entry.target);
  if (!reason.targets.includes(text)) {
    reason.targets.push(text);
  }
}

/**
 * 把一组场景名展开为去重后的命令计划。
 * 返回 { selected, commands, rawTargets, errors }。errors 非空时不应执行。
 */
export function buildPlan(names, { scenarios = SCENARIOS, root = REPO_ROOT } = {}) {
  const errors = [];
  const scenarioByName = new Map(scenarios.map((scenario) => [scenario.name, scenario]));
  const selected = [];
  for (const name of names) {
    if (!scenarioByName.has(name)) {
      errors.push(
        `未知场景：${name}（可用：${[...scenarioByName.keys()].join(", ")}）`,
      );
    } else if (!selected.includes(name)) {
      selected.push(name);
    }
  }
  if (errors.length > 0) {
    return { selected, commands: [], rawTargets: 0, errors };
  }

  const entries = selected.flatMap((name) => expandScenario(name, scenarioByName));
  const commands = [];
  const byKey = new Map();
  for (const entry of entries) {
    const { target } = entry;
    let key;
    let command;
    if (target.kind === "go-test") {
      key = JSON.stringify(["go-test", target.dir, target.flags ?? []]);
      command = byKey.get(key);
      if (!command) {
        command = {
          key,
          kind: "go-test",
          dir: target.dir,
          program: "go",
          flags: [...(target.flags ?? [])],
          packages: [],
          reasons: [],
        };
        byKey.set(key, command);
        commands.push(command);
      }
      for (const pkg of target.packages) {
        if (!command.packages.includes(pkg)) {
          command.packages.push(pkg);
        }
      }
    } else {
      key = JSON.stringify([target.kind, target.dir, target.file, target.hitPattern ?? null]);
      command = byKey.get(key);
      if (!command) {
        command = {
          key,
          kind: target.kind,
          dir: target.dir,
          program: "node",
          file: target.file,
          hitPattern: target.hitPattern ?? null,
          reasons: [],
        };
        byKey.set(key, command);
        commands.push(command);
      }
    }
    mergeReason(command, entry, scenarioByName);
  }

  for (const command of commands) {
    command.args = commandArgs(command);
    command.display = displayCommand(command);
    command.cwd = path.resolve(root, command.dir);
  }
  return { selected, commands, rawTargets: entries.length, errors };
}

function hasFlag(flags, name) {
  return flags.some((flag) => flag === name || flag.startsWith(`${name}=`));
}

function commandArgs(command) {
  if (command.kind === "go-test") {
    const flags = command.flags;
    return [
      "test",
      "-json",
      ...(hasFlag(flags, "-count") ? [] : ["-count=1"]),
      ...(hasFlag(flags, "-timeout") ? [] : [`-timeout=${DEFAULT_GO_TIMEOUT}`]),
      ...flags,
      ...command.packages,
    ];
  }
  if (command.kind === "node-test") {
    return ["--test", "--test-reporter=tap", command.file];
  }
  return [command.file];
}

function shellQuote(arg) {
  return /^[A-Za-z0-9_@%+=:,./-]+$/.test(arg) ? arg : `'${arg.replace(/'/g, "'\\''")}'`;
}

function displayCommand(command) {
  const rendered = [command.program, ...command.args].map(shellQuote).join(" ");
  return command.dir === "." ? rendered : `(cd ${command.dir} && ${rendered})`;
}

// ---------------------------------------------------------------------------
// 变更路径提示（不自动选中）
// ---------------------------------------------------------------------------

function normalizePath(input) {
  return input.replace(/\\/g, "/").replace(/^\.\//, "").replace(/^\/+/, "");
}

function pathMatches(rule, candidate) {
  if (rule.endsWith("/")) {
    return candidate.startsWith(rule) || `${candidate}/` === rule;
  }
  return candidate === rule || candidate.startsWith(rule);
}

export function suggestForPaths(paths, scenarios = SCENARIOS) {
  const results = [];
  for (const raw of paths) {
    const candidate = normalizePath(raw);
    const matched = scenarios
      .filter((scenario) => (scenario.paths ?? []).some((rule) => pathMatches(rule, candidate)))
      .map((scenario) => scenario.name);
    if (matched.length > 0) {
      results.push({ path: candidate, status: "matched", scenarios: matched });
    } else if (NO_BEHAVIOR_TEST_PATHS.some((rule) => pathMatches(rule, candidate))) {
      results.push({ path: candidate, status: "no-behavior-tests", scenarios: [] });
    } else {
      results.push({ path: candidate, status: "unknown", scenarios: [] });
    }
  }
  return results;
}

// ---------------------------------------------------------------------------
// 隔离环境
// ---------------------------------------------------------------------------

const ENV_ALLOWLIST = [
  "PATH", "Path", "PATHEXT", "SystemRoot", "SYSTEMROOT", "ComSpec", "WINDIR",
  "TMPDIR", "TEMP", "TMP",
  "LANG", "LC_ALL", "LC_CTYPE", "TERM", "NO_COLOR", "FORCE_COLOR",
  "CC", "CXX", "CGO_ENABLED", "CGO_CFLAGS", "CGO_LDFLAGS", "SDKROOT", "DEVELOPER_DIR",
  "GOROOT",
];

export function buildIsolatedEnv(baseEnv, home, goInfo) {
  const env = {};
  for (const key of ENV_ALLOWLIST) {
    if (baseEnv[key] !== undefined) {
      env[key] = baseEnv[key];
    }
  }
  env.HOME = home;
  env.USERPROFILE = home;
  env.XDG_CONFIG_HOME = path.join(home, "config");
  env.XDG_DATA_HOME = path.join(home, "data");
  env.XDG_CACHE_HOME = path.join(home, "cache");
  env.APPDATA = path.join(home, "appdata");
  env.LOCALAPPDATA = path.join(home, "localappdata");
  env.GOPROXY = "off";
  env.GOSUMDB = "off";
  env.GOFLAGS = "-mod=readonly";
  env.GOENV = "off";
  if (goInfo) {
    for (const key of ["GOPATH", "GOCACHE", "GOMODCACHE", "GOTOOLCHAIN"]) {
      if (goInfo[key]) {
        env[key] = goInfo[key];
      }
    }
  }
  return env;
}

export const ENVIRONMENT_NOTE = [
  "子进程使用临时 HOME/USERPROFILE/XDG 目录，只继承 PATH、临时目录与编译工具链等允许列表变量，",
  "不继承个人配置或 API 凭据；Go 使用 GOPROXY=off GOSUMDB=off GOFLAGS=-mod=readonly，复用本机已有的 Go 缓存。",
  "GOPROXY=off 不能阻止测试代码自行联网，测试只应使用本地模拟端点。",
].join("");

/** 命令输出里出现这些模式，说明是环境/依赖未准备好，而不是产品测试失败。 */
const BLOCKED_PATTERNS = [
  /module lookup disabled by GOPROXY=off/,
  /cannot find module providing package/,
  /no required module provides package/,
  /missing go\.sum entry/,
  /updates to go\.mod needed/,
  /go: downloading /,
  /GOTOOLCHAIN=local/,
  /toolchain not available/,
  /pattern [^\n]*: no matching files found/,
  /\bERR_MODULE_NOT_FOUND\b/,
  /Cannot find package '[^']+' imported from/,
  /Cannot find module '[^']+'/,
];

function findBlockedLine(text) {
  for (const line of text.split("\n")) {
    if (BLOCKED_PATTERNS.some((pattern) => pattern.test(line))) {
      return line.trim().slice(0, 300);
    }
  }
  return null;
}

// ---------------------------------------------------------------------------
// 子进程与结果解析
// ---------------------------------------------------------------------------

const OUTPUT_TAIL_BYTES = 256 * 1024;

function runProcess({
  program,
  args,
  cwd,
  env,
  timeoutMs,
  onStdoutLine,
  onChild,
}) {
  return new Promise((resolve) => {
    let settled = false;
    let stdoutTail = "";
    let stderrTail = "";
    let leftover = "";
    let timedOut = false;
    const finish = (payload) => {
      if (settled) {
        return;
      }
      settled = true;
      clearTimeout(timer);
      if (leftover && onStdoutLine) {
        onStdoutLine(leftover);
        leftover = "";
      }
      resolve({ stdout: stdoutTail, stderr: stderrTail, timedOut, ...payload });
    };

    let child;
    try {
      child = spawn(program, args, { cwd, env, stdio: ["ignore", "pipe", "pipe"] });
    } catch (error) {
      resolve({ stdout: "", stderr: "", timedOut: false, code: null, signal: null, error });
      return;
    }
    onChild?.(child);
    const timer = setTimeout(() => {
      timedOut = true;
      child.kill("SIGKILL");
    }, timeoutMs);

    child.stdout.setEncoding("utf8");
    child.stderr.setEncoding("utf8");
    child.stdout.on("data", (chunk) => {
      stdoutTail = (stdoutTail + chunk).slice(-OUTPUT_TAIL_BYTES);
      if (onStdoutLine) {
        leftover += chunk;
        let index;
        while ((index = leftover.indexOf("\n")) >= 0) {
          onStdoutLine(leftover.slice(0, index));
          leftover = leftover.slice(index + 1);
        }
      }
    });
    child.stderr.on("data", (chunk) => {
      stderrTail = (stderrTail + chunk).slice(-OUTPUT_TAIL_BYTES);
    });
    child.on("error", (error) => finish({ code: null, signal: null, error }));
    child.on("close", (code, signal) => finish({ code, signal, error: null }));
  });
}

const MAX_KEPT_LINES = 200;

export class GoJsonCollector {
  constructor() {
    this.packages = new Map();
    this.testOutput = new Map();
    this.failures = [];
    this.other = [];
  }

  pkg(name) {
    let entry = this.packages.get(name);
    if (!entry) {
      entry = { pass: 0, fail: 0, skip: 0, action: null, output: [] };
      this.packages.set(name, entry);
    }
    return entry;
  }

  feed(line) {
    if (!line.trim()) {
      return;
    }
    let event;
    try {
      event = JSON.parse(line);
    } catch {
      this.keepOther(line);
      return;
    }
    if (!event || typeof event !== "object") {
      this.keepOther(line);
      return;
    }
    if (!event.Package) {
      // go build 事件（build-output / build-fail）或其它非测试事件
      if (event.Output) {
        this.keepOther(String(event.Output).trimEnd());
      }
      return;
    }
    const pkg = this.pkg(event.Package);
    const key = `${event.Package}\u0000${event.Test ?? ""}`;
    switch (event.Action) {
      case "output": {
        const text = String(event.Output ?? "").trimEnd();
        if (event.Test) {
          const lines = this.testOutput.get(key) ?? [];
          if (lines.length < MAX_KEPT_LINES) {
            lines.push(text);
          }
          this.testOutput.set(key, lines);
        } else if (pkg.output.length < MAX_KEPT_LINES) {
          pkg.output.push(text);
        }
        break;
      }
      case "pass":
      case "fail":
      case "skip": {
        if (event.Test) {
          pkg[event.Action] += 1;
          if (event.Action === "fail") {
            this.failures.push({
              pkg: event.Package,
              test: event.Test,
              output: this.testOutput.get(key) ?? [],
            });
          }
          this.testOutput.delete(key);
        } else {
          pkg.action = event.Action;
        }
        break;
      }
      default:
        break;
    }
  }

  keepOther(text) {
    if (this.other.length < MAX_KEPT_LINES) {
      this.other.push(text);
    }
  }

  totals() {
    const totals = { pass: 0, fail: 0, skip: 0 };
    for (const pkg of this.packages.values()) {
      totals.pass += pkg.pass;
      totals.fail += pkg.fail;
      totals.skip += pkg.skip;
    }
    return totals;
  }
}

function goImportPath(modulePath, pkg) {
  if (pkg === ".") {
    return modulePath;
  }
  return `${modulePath}/${pkg.replace(/^\.\//, "")}`;
}

/** 把 go test -json 的收集结果 + 进程结果判定为一个明确状态。 */
export function evaluateGo(command, collector, proc, modulePath) {
  const totals = collector.totals();
  const counts = { passed: totals.pass, failed: totals.fail, skipped: totals.skip };
  const stderrText = proc.stderr ?? "";

  if (proc.error) {
    return {
      status: STATUS.BLOCKED,
      counts,
      detail: `无法启动 go：${proc.error.message}`,
    };
  }
  if (proc.timedOut) {
    return { status: STATUS.FAILED, counts, detail: "超过命令超时被终止", failures: collector.failures };
  }

  const failedPackages = [...collector.packages.entries()]
    .filter(([, pkg]) => pkg.action === "fail")
    .map(([name]) => name);

  if (proc.code !== 0 || collector.failures.length > 0 || failedPackages.length > 0) {
    if (collector.failures.length === 0) {
      const text = [
        stderrText,
        ...collector.other,
        ...failedPackages.flatMap((name) => collector.packages.get(name).output),
      ].join("\n");
      const blocked = findBlockedLine(text);
      if (blocked) {
        return { status: STATUS.BLOCKED, counts, detail: `环境未就绪：${blocked}` };
      }
    }
    return {
      status: STATUS.FAILED,
      counts,
      detail: collector.failures.length > 0
        ? `${collector.failures.length} 个用例失败`
        : `go test 退出码 ${proc.code ?? proc.signal}`,
      failures: collector.failures,
      extraOutput: [
        ...failedPackages.flatMap((name) => collector.packages.get(name).output),
        ...collector.other,
        stderrText,
      ].filter(Boolean),
    };
  }

  // 命中校验：每个明确列出的包都要有实际通过的用例
  const wildcard = command.packages.some(hasWildcard);
  const missing = [];
  const skippedOnly = [];
  if (modulePath) {
    for (const pkg of command.packages) {
      if (hasWildcard(pkg)) {
        continue;
      }
      const entry = collector.packages.get(goImportPath(modulePath, pkg));
      if (!entry || entry.pass === 0) {
        (entry && entry.skip > 0 ? skippedOnly : missing).push(pkg);
      }
    }
  }
  if (wildcard && totals.pass === 0) {
    (totals.skip > 0 ? skippedOnly : missing).push(
      ...command.packages.filter(hasWildcard),
    );
  }
  if (missing.length > 0) {
    return {
      status: STATUS.NO_MATCH,
      counts,
      detail: `没有实际执行通过的用例：${[...missing, ...skippedOnly].join(" ")}`,
    };
  }
  if (skippedOnly.length > 0) {
    return {
      status: STATUS.SKIPPED,
      counts,
      detail: `用例全部被跳过：${skippedOnly.join(" ")}`,
    };
  }
  if (totals.pass === 0) {
    return { status: STATUS.NO_MATCH, counts, detail: "没有任何用例执行" };
  }
  return {
    status: STATUS.PASSED,
    counts,
    detail: totals.skip > 0 ? `其中 ${totals.skip} 个用例被跳过` : "",
  };
}

export function parseTap(text) {
  const read = (name) => {
    const matches = [...text.matchAll(new RegExp(`^# ${name} (\\d+)`, "gm"))];
    return matches.length > 0 ? Number(matches[matches.length - 1][1]) : null;
  };
  return {
    tests: read("tests"),
    pass: read("pass"),
    fail: read("fail"),
    skipped: read("skipped"),
    cancelled: read("cancelled"),
  };
}

export function evaluateNode(command, proc) {
  const text = `${proc.stdout ?? ""}\n${proc.stderr ?? ""}`;
  if (proc.error) {
    return {
      status: STATUS.BLOCKED,
      counts: {},
      detail: `无法启动 node：${proc.error.message}`,
    };
  }
  if (proc.timedOut) {
    return { status: STATUS.FAILED, counts: {}, detail: "超过命令超时被终止", extraOutput: [text] };
  }
  if (command.kind === "node-test") {
    const tap = parseTap(proc.stdout ?? "");
    const counts = {
      passed: tap.pass ?? 0,
      failed: tap.fail ?? 0,
      skipped: tap.skipped ?? 0,
    };
    if (proc.code !== 0 || counts.failed > 0 || (tap.cancelled ?? 0) > 0) {
      const blocked = counts.failed === 0 ? findBlockedLine(text) : null;
      if (blocked) {
        return { status: STATUS.BLOCKED, counts, detail: `环境未就绪：${blocked}`, extraOutput: [text] };
      }
      return {
        status: STATUS.FAILED,
        counts,
        detail: `node --test 退出码 ${proc.code ?? proc.signal}`,
        extraOutput: [text],
      };
    }
    if (counts.passed === 0) {
      return {
        status: counts.skipped > 0 ? STATUS.SKIPPED : STATUS.NO_MATCH,
        counts,
        detail: counts.skipped > 0 ? "用例全部被跳过" : "没有任何用例执行",
      };
    }
    return {
      status: STATUS.PASSED,
      counts,
      detail: counts.skipped > 0 ? `其中 ${counts.skipped} 个用例被跳过` : "",
    };
  }

  // node-script：退出码为判定依据
  if (proc.code !== 0) {
    const blocked = findBlockedLine(text);
    if (blocked) {
      return { status: STATUS.BLOCKED, counts: {}, detail: `环境未就绪：${blocked}`, extraOutput: [text] };
    }
    return {
      status: STATUS.FAILED,
      counts: {},
      detail: `脚本退出码 ${proc.code ?? proc.signal}`,
      extraOutput: [text],
    };
  }
  if (command.hitPattern) {
    const match = new RegExp(command.hitPattern).exec(text);
    if (!match) {
      return {
        status: STATUS.NO_MATCH,
        counts: {},
        detail: `脚本退出码为 0，但输出中没有命中标志 /${command.hitPattern}/`,
      };
    }
    return { status: STATUS.PASSED, counts: {}, detail: match[0] };
  }
  return { status: STATUS.PASSED, counts: {}, detail: "脚本退出码 0" };
}

// ---------------------------------------------------------------------------
// 执行
// ---------------------------------------------------------------------------

// go env 只需要发现可复用的本机 Go 缓存路径；仍按允许列表过滤并关闭 GOENV，
// 避免读取个人 Go 配置或凭据。
export function buildGoProbeEnv(baseEnv) {
  const env = {};
  for (const key of [
    ...ENV_ALLOWLIST,
    "HOME",
    "USERPROFILE",
    "APPDATA",
    "LOCALAPPDATA",
  ]) {
    if (baseEnv[key] !== undefined) {
      env[key] = baseEnv[key];
    }
  }
  env.GOENV = "off";
  env.GOPROXY = "off";
  env.GOSUMDB = "off";
  env.GOFLAGS = "-mod=readonly";
  return env;
}

function probeGo(root, baseEnv) {
  return runProcess({
    program: "go",
    args: ["env", "-json", "GOPATH", "GOCACHE", "GOMODCACHE", "GOTOOLCHAIN"],
    cwd: root,
    env: buildGoProbeEnv(baseEnv),
    timeoutMs: 60_000,
  }).then((proc) => {
    if (proc.error || proc.code !== 0) {
      return { info: null, error: proc.error?.message ?? proc.stderr.trim() };
    }
    try {
      return { info: JSON.parse(proc.stdout), error: null };
    } catch {
      return { info: null, error: "无法解析 go env 输出" };
    }
  });
}

export async function executeCommand(command, ctx) {
  const started = Date.now();
  const timeoutMs = ctx.timeoutMs ?? DEFAULT_COMMAND_TIMEOUT_MS;
  let result;

  if (command.kind === "go-test") {
    if (!ctx.goReady) {
      result = {
        status: STATUS.BLOCKED,
        counts: {},
        detail: `无法使用 go：${ctx.goError ?? "未知原因"}`,
      };
    } else {
      const modulePath = readGoModulePath(command.cwd);
      const collector = new GoJsonCollector();
      const proc = await runProcess({
        program: "go",
        args: command.args,
        cwd: command.cwd,
        env: ctx.env,
        timeoutMs,
        onStdoutLine: (line) => collector.feed(line),
        onChild: ctx.onChild,
      });
      result = evaluateGo(command, collector, proc, modulePath);
    }
  } else {
    const nodeModules = path.join(command.cwd, "node_modules");
    if (command.dir === "frontend" && !existsSync(nodeModules)) {
      result = {
        status: STATUS.BLOCKED,
        counts: {},
        detail: "frontend/node_modules 不存在：请先按贡献指南用锁文件安装前端依赖",
      };
    } else {
      const proc = await runProcess({
        program: process.execPath,
        args: command.args,
        cwd: command.cwd,
        env: ctx.env,
        timeoutMs,
        onChild: ctx.onChild,
      });
      result = evaluateNode(command, proc);
    }
  }
  return { ...result, durationMs: Date.now() - started };
}

// ---------------------------------------------------------------------------
// 输出
// ---------------------------------------------------------------------------

const STATUS_LABEL = {
  [STATUS.PASSED]: "通过",
  [STATUS.FAILED]: "失败",
  [STATUS.NO_MATCH]: "无用例匹配",
  [STATUS.SKIPPED]: "跳过/未执行",
  [STATUS.BLOCKED]: "环境受阻",
};

function formatDuration(ms) {
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`;
}

function formatCounts(counts = {}) {
  const parts = [];
  if (counts.passed !== undefined) {
    parts.push(`通过 ${counts.passed}`);
  }
  if (counts.failed) {
    parts.push(`失败 ${counts.failed}`);
  }
  if (counts.skipped) {
    parts.push(`跳过 ${counts.skipped}`);
  }
  return parts.join("，");
}

export function formatList(scenarios) {
  const lines = ["可用场景（--scenario <名称>，可重复）：", ""];
  const width = Math.max(...scenarios.map((scenario) => scenario.name.length));
  const byName = new Map(scenarios.map((scenario) => [scenario.name, scenario]));
  for (const scenario of scenarios) {
    const raw = expandScenario(scenario.name, byName).length;
    const tag = scenario.broad ? "[兜底] " : "";
    lines.push(`  ${scenario.name.padEnd(width)}  ${tag}${scenario.summary}（${raw} 个目标）`);
  }
  lines.push("", "只预览：加 --preview；变更路径提示：--changed-path <路径>（仅提示，不自动选中）。");
  return lines.join("\n");
}

export function formatPlan(plan) {
  const lines = [];
  lines.push("预览：只打印计划，不运行任何测试。");
  lines.push(`选中场景：${plan.selected.join(", ")}`);
  lines.push(
    `目标 ${plan.rawTargets} 个 → 去重合并后 ${plan.commands.length} 条命令`,
  );
  lines.push(`环境：${ENVIRONMENT_NOTE}`);
  plan.commands.forEach((command, index) => {
    lines.push("", `[${index + 1}/${plan.commands.length}] ${command.kind}`);
    lines.push(`  工作目录：${command.dir}`);
    lines.push(`  命令：${command.display}`);
    lines.push("  选中原因：");
    for (const reason of command.reasons) {
      lines.push(`    - ${reason.label}：${reason.why}`);
      lines.push(`      目标：${reason.targets.join(" ")}`);
    }
  });
  return lines.join("\n");
}

export function planToJson(plan) {
  return {
    selected: plan.selected,
    rawTargets: plan.rawTargets,
    commands: plan.commands.map((command) => ({
      kind: command.kind,
      dir: command.dir,
      program: command.program,
      args: command.args,
      display: command.display,
      packages: command.packages,
      reasons: command.reasons.map((reason) => ({
        label: reason.label,
        scenario: reason.scenario,
        selectedBy: reason.selectedBy,
        why: reason.why,
        targets: reason.targets,
      })),
    })),
  };
}

export function summarize(results) {
  const buckets = {
    [STATUS.PASSED]: [],
    [STATUS.FAILED]: [],
    [STATUS.NO_MATCH]: [],
    [STATUS.SKIPPED]: [],
    [STATUS.BLOCKED]: [],
  };
  for (const result of results) {
    buckets[result.status].push(result);
  }
  return buckets;
}

export function exitCodeFor(results) {
  const buckets = summarize(results);
  if (buckets[STATUS.FAILED].length > 0) {
    return EXIT.FAILED;
  }
  if (
    results.length === 0
    || buckets[STATUS.NO_MATCH].length > 0
    || buckets[STATUS.SKIPPED].length > 0
    || buckets[STATUS.BLOCKED].length > 0
  ) {
    return EXIT.UNVERIFIED;
  }
  return EXIT.OK;
}

export function formatReport(results, totalMs) {
  const buckets = summarize(results);
  const lines = ["", "==== 选测结果 ===="];
  for (const status of Object.values(STATUS)) {
    const items = buckets[status];
    lines.push(`${STATUS_LABEL[status]}：${items.length}`);
    for (const item of items) {
      const counts = formatCounts(item.counts);
      lines.push(
        `  - ${item.display}  (${formatDuration(item.durationMs ?? 0)}${counts ? `；${counts}` : ""})`,
      );
      if (item.detail) {
        lines.push(`      ${item.detail}`);
      }
      lines.push(`      选中：${item.reasons.map((reason) => reason.label).join("；")}`);
    }
  }
  lines.push(`总耗时：${formatDuration(totalMs)}`);
  const code = exitCodeFor(results);
  if (code === EXIT.OK) {
    lines.push("结论：所选命令全部有实际命中的用例并通过。这只代表所选场景，不代表其它范围已验证。");
  } else if (code === EXIT.FAILED) {
    lines.push("结论：存在失败，不能报通过。");
  } else {
    lines.push("结论：没有失败，但存在未验证项（无用例匹配 / 跳过 / 环境受阻），不能报通过。");
  }
  return lines.join("\n");
}

function printFailureDetails(result, write) {
  const failures = result.failures ?? [];
  for (const failure of failures.slice(0, 10)) {
    write(`--- 失败用例 ${failure.pkg} ${failure.test}`);
    for (const line of failure.output.slice(-40)) {
      write(`    ${line}`);
    }
  }
  if (failures.length > 10) {
    write(`--- 另有 ${failures.length - 10} 个失败用例未展开`);
  }
  if (failures.length === 0) {
    for (const block of result.extraOutput ?? []) {
      const tail = String(block).split("\n").slice(-60);
      for (const line of tail) {
        write(`    ${line}`);
      }
    }
  }
}

// ---------------------------------------------------------------------------
// CLI
// ---------------------------------------------------------------------------

const USAGE = `用法：node scripts/test-scenarios.mjs [选项]
  task test:select -- [选项]

选项：
  --list                    列出场景并退出
  --scenario, -s <名称>     选择场景，可重复；没有显式场景不会运行任何测试
  --preview                 只显示场景、命令、工作目录和选中原因，不运行测试
  --changed-path <路径>     提示：这些路径可能对应哪些场景（可重复；不会自动选中）
  --fail-fast               某条命令失败/受阻后，不再执行后续命令（记为跳过/未执行）
  --json                    以 JSON 输出（预览/列表/结果）；进度信息写入 stderr
  --help, -h                显示本帮助

退出码：0 全部通过；1 有失败；2 用法或场景表错误；3 无失败但有未验证项。`;

export function parseArgs(argv) {
  const options = {
    list: false,
    preview: false,
    json: false,
    failFast: false,
    help: false,
    scenarios: [],
    changedPaths: [],
    errors: [],
  };
  const takeValue = (index, flag) => {
    const value = argv[index + 1];
    if (value === undefined || value.startsWith("-")) {
      options.errors.push(`${flag} 需要一个值`);
      return [undefined, index];
    }
    return [value, index + 1];
  };
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index];
    const eq = arg.startsWith("--") ? arg.indexOf("=") : -1;
    const flag = eq > 0 ? arg.slice(0, eq) : arg;
    const inline = eq > 0 ? arg.slice(eq + 1) : undefined;
    const value = (name) => {
      if (inline !== undefined) {
        if (inline === "") {
          options.errors.push(`${name} 需要一个值`);
        }
        return inline === "" ? undefined : inline;
      }
      const [taken, next] = takeValue(index, name);
      index = next;
      return taken;
    };
    switch (flag) {
      case "--list":
        options.list = true;
        break;
      case "--preview":
        options.preview = true;
        break;
      case "--json":
        options.json = true;
        break;
      case "--fail-fast":
        options.failFast = true;
        break;
      case "--help":
      case "-h":
        options.help = true;
        break;
      case "--scenario":
      case "-s": {
        const name = value(flag);
        if (name !== undefined) {
          options.scenarios.push(name);
        }
        break;
      }
      case "--changed-path": {
        const changed = value(flag);
        if (changed !== undefined) {
          options.changedPaths.push(changed);
        }
        break;
      }
      case "--":
        break;
      default:
        options.errors.push(`未知参数：${arg}`);
    }
  }
  return options;
}

/**
 * 入口。可注入 scenarios / root / execute / env / stdout / stderr 以便独立验证。
 * 返回退出码。
 */
export async function main(argv, deps = {}) {
  const scenarios = deps.scenarios ?? SCENARIOS;
  const root = deps.root ?? REPO_ROOT;
  const execute = deps.execute ?? executeCommand;
  const baseEnv = deps.env ?? process.env;
  const out = deps.stdout ?? ((text) => process.stdout.write(`${text}\n`));
  const err = deps.stderr ?? ((text) => process.stderr.write(`${text}\n`));

  const options = parseArgs(argv);
  if (options.help) {
    out(USAGE);
    return EXIT.OK;
  }
  if (options.errors.length > 0) {
    for (const message of options.errors) {
      err(`错误：${message}`);
    }
    err(USAGE);
    return EXIT.USAGE;
  }

  const tableErrors = validateScenarios(scenarios, root);
  if (tableErrors.length > 0) {
    err("场景表无效，拒绝运行：");
    for (const message of tableErrors) {
      err(`  - ${message}`);
    }
    return EXIT.USAGE;
  }

  if (options.list) {
    if (options.json) {
      out(JSON.stringify(scenarios.map((scenario) => ({
        name: scenario.name,
        summary: scenario.summary,
        why: scenario.why,
        broad: Boolean(scenario.broad),
        includes: scenario.includes ?? [],
        paths: scenario.paths ?? [],
      })), null, 2));
    } else {
      out(formatList(scenarios));
    }
    return EXIT.OK;
  }

  let hintsUnknown = false;
  if (options.changedPaths.length > 0) {
    const hints = suggestForPaths(options.changedPaths, scenarios);
    hintsUnknown = hints.some((hint) => hint.status === "unknown");
    if (options.json) {
      err(JSON.stringify({ hints }));
    } else {
      out("变更路径提示（仅供参考，不会自动选中，也不代表覆盖结论）：");
      for (const hint of hints) {
        if (hint.status === "matched") {
          out(`  ${hint.path} → 可考虑：${hint.scenarios.join(", ")}`);
        } else if (hint.status === "no-behavior-tests") {
          out(`  ${hint.path} → 文档/说明类路径，通常无需行为测试`);
        } else {
          out(`  ${hint.path} → 未知路径：请显式选择场景，或按影响面扩大范围（如 frontend-full / go-wide）`);
        }
      }
      out("");
    }
  }

  if (options.scenarios.length === 0) {
    if (options.changedPaths.length > 0) {
      err("未选择任何场景，没有运行测试。请用 --scenario 显式选择。");
      return hintsUnknown ? EXIT.UNVERIFIED : EXIT.USAGE;
    }
    err("错误：没有选择场景。用 --list 查看，用 --scenario <名称> 选择（先加 --preview 预览）。");
    return EXIT.USAGE;
  }

  const plan = buildPlan(options.scenarios, { scenarios, root });
  if (plan.errors.length > 0) {
    for (const message of plan.errors) {
      err(`错误：${message}`);
    }
    return EXIT.USAGE;
  }

  if (options.preview) {
    out(options.json ? JSON.stringify(planToJson(plan), null, 2) : formatPlan(plan));
    return EXIT.OK;
  }

  // ---- 执行 ----
  const progress = options.json ? err : out;
  progress(`选中场景：${plan.selected.join(", ")}；目标 ${plan.rawTargets} 个 → ${plan.commands.length} 条命令`);
  progress(`环境：${ENVIRONMENT_NOTE}`);

  let home = null;
  let currentChild = null;
  const cleanup = () => {
    if (home) {
      try {
        rmSync(home, { recursive: true, force: true });
      } catch {
        // 清理失败不影响结论
      }
      home = null;
    }
  };
  const onSignal = (signal) => {
    currentChild?.kill("SIGKILL");
    cleanup();
    process.exit(128 + (signal === "SIGINT" ? 2 : 15));
  };
  const installSignals = deps.installSignals !== false;
  if (installSignals) {
    process.once("SIGINT", onSignal);
    process.once("SIGTERM", onSignal);
  }

  const results = [];
  const started = Date.now();
  try {
    const needsGo = plan.commands.some((command) => command.kind === "go-test");
    let goInfo = null;
    let goError = null;
    if (needsGo) {
      const probe = deps.probeGo ? await deps.probeGo(root, baseEnv) : await probeGo(root, baseEnv);
      goInfo = probe.info;
      goError = probe.error;
    }
    home = mkdtempSync(path.join(os.tmpdir(), "test-scenarios-home-"));
    const env = buildIsolatedEnv(baseEnv, home, goInfo);
    const ctx = {
      env,
      goReady: Boolean(goInfo) || deps.goReady === true,
      goError,
      timeoutMs: deps.timeoutMs,
      onChild: (child) => {
        currentChild = child;
      },
    };

    let halted = false;
    for (const [index, command] of plan.commands.entries()) {
      if (halted) {
        results.push({
          ...command,
          status: STATUS.SKIPPED,
          counts: {},
          detail: "--fail-fast：前面的命令未通过，本命令未执行",
          durationMs: 0,
        });
        continue;
      }
      progress(`\n▶ [${index + 1}/${plan.commands.length}] ${command.display}`);
      const result = await execute(command, ctx);
      const merged = { ...command, ...result };
      results.push(merged);
      const counts = formatCounts(result.counts);
      progress(
        `  ${STATUS_LABEL[result.status]}（${formatDuration(result.durationMs ?? 0)}${counts ? `；${counts}` : ""}）${result.detail ? ` ${result.detail}` : ""}`,
      );
      if (result.status === STATUS.FAILED) {
        printFailureDetails(result, err);
      }
      if (options.failFast && result.status !== STATUS.PASSED) {
        halted = true;
      }
    }
  } finally {
    if (installSignals) {
      process.removeListener("SIGINT", onSignal);
      process.removeListener("SIGTERM", onSignal);
    }
    cleanup();
  }

  const totalMs = Date.now() - started;
  const code = exitCodeFor(results);
  if (options.json) {
    out(JSON.stringify({
      exitCode: code,
      totalMs,
      results: results.map((result) => ({
        display: result.display,
        kind: result.kind,
        dir: result.dir,
        status: result.status,
        counts: result.counts ?? {},
        detail: result.detail ?? "",
        durationMs: result.durationMs ?? 0,
        reasons: result.reasons.map((reason) => reason.label),
      })),
    }, null, 2));
  } else {
    out(formatReport(results, totalMs));
  }
  return code;
}

const isEntrypoint = process.argv[1]
  && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isEntrypoint) {
  main(process.argv.slice(2)).then(
    (code) => {
      process.exitCode = code;
    },
    (error) => {
      console.error(error);
      process.exitCode = EXIT.USAGE;
    },
  );
}
