import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import {
  buildGoProbeEnv,
  buildIsolatedEnv,
  buildPlan,
  evaluateGo,
  evaluateNode,
  EXIT,
  exitCodeFor,
  GoJsonCollector,
  main,
  REPO_ROOT,
  SCENARIOS,
  STATUS,
  validateScenarios,
} from "./test-scenarios.mjs";

async function runMain(argv, deps = {}) {
  const stdout = [];
  const stderr = [];
  const code = await main(argv, {
    installSignals: false,
    stdout: (text) => stdout.push(text),
    stderr: (text) => stderr.push(text),
    ...deps,
  });
  return { code, stdout: stdout.join("\n"), stderr: stderr.join("\n") };
}

function makeFixture(t) {
  const root = mkdtempSync(path.join(os.tmpdir(), "test-scenarios-fixture-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  return root;
}

test("场景表通过校验且包含代表性场景", () => {
  assert.deepEqual(validateScenarios(SCENARIOS, REPO_ROOT), []);
  const names = new Set(SCENARIOS.map((scenario) => scenario.name));
  for (const name of [
    "frontend-i18n",
    "reports-cross-day",
    "stream-isolation",
    "cross-module-contract",
  ]) {
    assert.ok(names.has(name), `缺少场景 ${name}`);
  }
});

test("--preview 只打印计划，不执行任何命令", async () => {
  let executions = 0;
  const { code, stdout, stderr } = await runMain(
    ["--scenario", "frontend-i18n", "--preview"],
    {
      execute: () => {
        executions += 1;
        throw new Error("预览阶段不应执行命令");
      },
    },
  );
  assert.equal(code, EXIT.OK);
  assert.equal(executions, 0);
  assert.equal(stderr, "");
  assert.match(stdout, /预览/);
  assert.match(stdout, /工作目录：frontend/);
  assert.match(stdout, /scripts\/test-i18n-catalog\.mjs/);
  assert.match(stdout, /选中原因/);
});

test("多个场景取并集、去重命令并保留全部选中理由", () => {
  const plan = buildPlan(["privacy-routing", "cross-module-contract"], {
    scenarios: SCENARIOS,
    root: REPO_ROOT,
  });
  assert.deepEqual(plan.errors, []);
  assert.equal(plan.commands.length, 4);

  const rootCommand = plan.commands.find(
    (command) => command.kind === "go-test" && command.dir === ".",
  );
  assert.ok(rootCommand);
  assert.deepEqual(rootCommand.packages, [
    "./internal/backend/server/upstream",
    "./internal/mitm",
    "./internal/audit",
  ]);
  const labels = rootCommand.reasons.map((reason) => reason.label);
  assert.ok(labels.includes("privacy-routing"));
  assert.ok(labels.includes("cross-module-contract → privacy-routing"));

  for (const dir of [
    "cursor-tab-server",
    "tools/cursor-cli-model-pool",
    "tools/log-analyzer",
  ]) {
    const matching = plan.commands.filter((command) => command.dir === dir);
    assert.equal(matching.length, 1, `${dir} 应只出现一次`);
  }
});

test("同参数 Go 命令合并包并保留不同场景理由", (t) => {
  const root = makeFixture(t);
  mkdirSync(path.join(root, "p1"));
  mkdirSync(path.join(root, "p2"));
  writeFileSync(path.join(root, "go.mod"), "module example.com/fixture\n\ngo 1.25\n");
  const scenarios = [
    {
      name: "scenario-a",
      why: "理由 A",
      targets: [
        { kind: "go-test", dir: ".", packages: ["./p1"], flags: [] },
        { kind: "node-script", dir: "mod", file: "shared.mjs" },
      ],
    },
    {
      name: "scenario-b",
      why: "理由 B",
      targets: [
        { kind: "go-test", dir: ".", packages: ["./p2"], flags: [] },
        { kind: "node-script", dir: "mod", file: "shared.mjs" },
      ],
    },
  ];
  const plan = buildPlan(["scenario-a", "scenario-b"], { scenarios, root });
  assert.deepEqual(plan.errors, []);
  assert.equal(plan.rawTargets, 4);
  assert.equal(plan.commands.length, 2);
  const goCommand = plan.commands.find((command) => command.kind === "go-test");
  assert.deepEqual(goCommand.packages, ["./p1", "./p2"]);
  assert.deepEqual(
    goCommand.reasons.map((reason) => reason.label),
    ["scenario-a", "scenario-b"],
  );
  const nodeCommand = plan.commands.find((command) => command.kind === "node-script");
  assert.deepEqual(
    nodeCommand.reasons.map((reason) => reason.label),
    ["scenario-a", "scenario-b"],
  );
});

test("未知场景与未选择场景返回非零且不执行命令", async () => {
  let executions = 0;
  const execute = () => {
    executions += 1;
    return { status: STATUS.PASSED };
  };
  const unknown = await runMain(["--scenario", "not-a-scenario"], { execute });
  assert.equal(unknown.code, EXIT.USAGE);
  assert.match(unknown.stderr, /未知场景：not-a-scenario/);
  const empty = await runMain([], { execute });
  assert.equal(empty.code, EXIT.USAGE);
  assert.match(empty.stderr, /没有选择场景/);
  assert.equal(executions, 0);
});

test("零命中、全跳过、失败与分析结果映射到非零退出码", () => {
  const command = { kind: "go-test", dir: ".", packages: ["./p"], flags: [] };
  const modulePath = "example.com/fixture";
  const collect = (events) => {
    const collector = new GoJsonCollector();
    for (const event of events) {
      collector.feed(JSON.stringify(event));
    }
    return collector;
  };
  const procOk = { stdout: "", stderr: "", code: 0, timedOut: false, error: null };

  const zeroHit = evaluateGo(
    command,
    collect([
      { Action: "start", Package: "example.com/fixture/p" },
      { Action: "pass", Package: "example.com/fixture/p" },
    ]),
    procOk,
    modulePath,
  );
  assert.equal(zeroHit.status, STATUS.NO_MATCH);
  assert.equal(exitCodeFor([{ status: zeroHit.status }]), EXIT.UNVERIFIED);

  const skipped = evaluateGo(
    command,
    collect([
      { Action: "start", Package: "example.com/fixture/p" },
      { Action: "skip", Package: "example.com/fixture/p", Test: "TestSkipped" },
      { Action: "pass", Package: "example.com/fixture/p" },
    ]),
    procOk,
    modulePath,
  );
  assert.equal(skipped.status, STATUS.SKIPPED);
  assert.equal(exitCodeFor([{ status: skipped.status }]), EXIT.UNVERIFIED);

  const failed = evaluateGo(
    command,
    collect([
      { Action: "start", Package: "example.com/fixture/p" },
      { Action: "fail", Package: "example.com/fixture/p", Test: "TestBroken" },
      { Action: "fail", Package: "example.com/fixture/p" },
    ]),
    { ...procOk, code: 1 },
    modulePath,
  );
  assert.equal(failed.status, STATUS.FAILED);
  assert.equal(exitCodeFor([{ status: failed.status }]), EXIT.FAILED);
  assert.equal(exitCodeFor([{ status: STATUS.BLOCKED }]), EXIT.UNVERIFIED);

  const nodeTestCommand = {
    kind: "node-test",
    dir: "frontend",
    file: "src/example.test.js",
  };
  const noNodeTests = evaluateNode(nodeTestCommand, {
    stdout: "TAP version 13\n1..0\n# tests 0\n# pass 0\n# fail 0\n",
    stderr: "",
    code: 0,
    timedOut: false,
    error: null,
  });
  assert.equal(noNodeTests.status, STATUS.NO_MATCH);

  const scriptCommand = {
    kind: "node-script",
    dir: "frontend",
    file: "scripts/test-example.mjs",
    hitPattern: "REQUIRED_MARKER",
  };
  const noMarker = evaluateNode(scriptCommand, {
    stdout: "script finished without marker\n",
    stderr: "",
    code: 0,
    timedOut: false,
    error: null,
  });
  assert.equal(noMarker.status, STATUS.NO_MATCH);
});

test("定向命令实际零命中经执行入口返回非零", async (t) => {
  const root = makeFixture(t);
  const dir = path.join(root, "mod");
  mkdirSync(dir);
  writeFileSync(path.join(dir, "probe.mjs"), 'console.log("no marker here");\n');
  const scenarios = [
    {
      name: "zero-hit",
      why: "验证零命中不能报通过",
      targets: [
        {
          kind: "node-script",
          dir: "mod",
          file: "probe.mjs",
          hitPattern: "REQUIRED_MARKER",
        },
      ],
    },
  ];
  const { code, stdout } = await runMain(["--scenario", "zero-hit"], {
    root,
    scenarios,
  });
  assert.equal(code, EXIT.UNVERIFIED);
  assert.match(stdout, /无用例匹配：1/);
  assert.match(stdout, /不能报通过/);
});

test("命令失败会传递为失败退出码并出现在报告中", async (t) => {
  const root = makeFixture(t);
  const dir = path.join(root, "mod");
  mkdirSync(dir);
  writeFileSync(path.join(dir, "fail.mjs"), "process.exit(3);\n");
  writeFileSync(path.join(dir, "pass.mjs"), "console.log('ok');\n");
  const scenarios = [
    {
      name: "with-failure",
      why: "验证失败传递",
      targets: [
        { kind: "node-script", dir: "mod", file: "fail.mjs" },
        { kind: "node-script", dir: "mod", file: "pass.mjs" },
      ],
    },
  ];
  const { code, stdout } = await runMain(["--scenario", "with-failure"], {
    root,
    scenarios,
  });
  assert.equal(code, EXIT.FAILED);
  assert.match(stdout, /通过：1/);
  assert.match(stdout, /失败：1/);
  assert.match(stdout, /脚本退出码 3/);
  assert.match(stdout, /存在失败，不能报通过/);
});

test("--fail-fast 将未执行命令标记为跳过/未执行", async (t) => {
  const root = makeFixture(t);
  const dir = path.join(root, "mod");
  mkdirSync(dir);
  writeFileSync(path.join(dir, "fail.mjs"), "process.exit(1);\n");
  writeFileSync(path.join(dir, "later.mjs"), "console.log('should not run');\n");
  const scenarios = [
    {
      name: "fail-fast",
      why: "验证失败后停止",
      targets: [
        { kind: "node-script", dir: "mod", file: "fail.mjs" },
        { kind: "node-script", dir: "mod", file: "later.mjs" },
      ],
    },
  ];
  const { code, stdout } = await runMain(
    ["--scenario", "fail-fast", "--fail-fast"],
    { root, scenarios },
  );
  assert.equal(code, EXIT.FAILED);
  assert.doesNotMatch(stdout, /should not run/);
  assert.match(stdout, /跳过\/未执行：1/);
  assert.match(stdout, /--fail-fast/);
  assert.match(stdout, /脚本退出码 1/);
});

test("执行报告分开列出通过、失败、跳过与环境受阻", async (t) => {
  const root = makeFixture(t);
  const dir = path.join(root, "mod");
  mkdirSync(dir);
  const files = ["pass.mjs", "fail.mjs", "skip.mjs", "blocked.mjs"];
  for (const file of files) {
    writeFileSync(path.join(dir, file), "");
  }
  const scenarios = [
    {
      name: "mixed",
      why: "验证状态分桶",
      targets: files.map((file) => ({
        kind: "node-script",
        dir: "mod",
        file,
      })),
    },
  ];
  const byFile = {
    "pass.mjs": STATUS.PASSED,
    "fail.mjs": STATUS.FAILED,
    "skip.mjs": STATUS.SKIPPED,
    "blocked.mjs": STATUS.BLOCKED,
  };
  const { code, stdout } = await runMain(["--scenario", "mixed"], {
    root,
    scenarios,
    execute: async (command) => ({
      status: byFile[path.basename(command.file)],
      counts: { passed: 1 },
      detail: "模拟结果",
      durationMs: 1,
      failures: [],
    }),
  });
  assert.equal(code, EXIT.FAILED);
  assert.match(stdout, /通过：1/);
  assert.match(stdout, /失败：1/);
  assert.match(stdout, /跳过\/未执行：1/);
  assert.match(stdout, /环境受阻：1/);
});

test("独立模块与子目录命令从各自工作目录执行", async (t) => {
  const plan = buildPlan(["cross-module-contract"], {
    scenarios: SCENARIOS,
    root: REPO_ROOT,
  });
  assert.deepEqual(
    plan.commands.map((command) => command.dir),
    [".", "cursor-tab-server", "tools/cursor-cli-model-pool", "tools/log-analyzer"],
  );
  for (const command of plan.commands) {
    assert.equal(command.cwd, path.resolve(REPO_ROOT, command.dir));
  }

  const root = makeFixture(t);
  const sub = path.join(root, "mod");
  mkdirSync(sub);
  const cwdFile = path.join(root, "cwd.txt");
  writeFileSync(
    path.join(sub, "check-cwd.mjs"),
    `import { writeFileSync } from "node:fs";\nwriteFileSync(${JSON.stringify(cwdFile)}, process.cwd());\n`,
  );
  const scenarios = [
    {
      name: "subdir-cwd",
      why: "验证 node 子目录工作目录",
      targets: [{ kind: "node-script", dir: "mod", file: "check-cwd.mjs" }],
    },
  ];
  const result = await runMain(["--scenario", "subdir-cwd"], {
    root,
    scenarios,
  });
  assert.equal(result.code, EXIT.OK);
  assert.ok(existsSync(cwdFile));
  assert.equal(readFileSync(cwdFile, "utf8"), realpathSync(sub));
  assert.match(result.stdout, /\(cd mod && node check-cwd\.mjs\)/);
});

test("独立 Go 模块从自身目录执行 go test", async (t) => {
  const goCheck = spawnSync("go", ["version"], { encoding: "utf8" });
  if (goCheck.status !== 0) {
    t.skip("当前环境没有可用的 go，跳过独立模块实跑");
    return;
  }
  const root = makeFixture(t);
  const moduleDir = path.join(root, "module-a");
  mkdirSync(moduleDir);
  writeFileSync(
    path.join(moduleDir, "go.mod"),
    "module example.com/testscenariosfixture\n\ngo 1.25\n",
  );
  writeFileSync(
    path.join(moduleDir, "fixture_test.go"),
    'package testscenariosfixture\n\nimport "testing"\n\nfunc TestFixtureModule(t *testing.T) {}\n',
  );
  const scenarios = [
    {
      name: "sub-go",
      why: "验证独立 Go 模块工作目录",
      targets: [
        {
          kind: "go-test",
          dir: "module-a",
          packages: ["./..."],
          flags: ["-run", "^TestFixtureModule$"],
        },
      ],
    },
  ];
  const { code, stdout, stderr } = await runMain(["--scenario", "sub-go"], {
    root,
    scenarios,
  });
  assert.equal(code, EXIT.OK, `stdout:\n${stdout}\nstderr:\n${stderr}`);
  assert.match(stdout, /\(cd module-a && go test/);
  assert.match(stdout, /通过：1/);
  assert.match(stdout, /通过 1/);
});

test("--changed-path 只提示场景，不自动选中也不执行", async () => {
  let executions = 0;
  const execute = () => {
    executions += 1;
    return { status: STATUS.PASSED };
  };
  const matched = await runMain(
    ["--changed-path", "frontend/src/i18n/locales/zh-CN.json"],
    { execute },
  );
  assert.equal(matched.code, EXIT.USAGE);
  assert.equal(executions, 0);
  assert.match(matched.stdout, /frontend-i18n/);
  assert.match(matched.stderr, /未选择任何场景/);

  const unknown = await runMain(
    ["--changed-path", "some/unknown/path.txt"],
    { execute },
  );
  assert.equal(unknown.code, EXIT.UNVERIFIED);
  assert.equal(executions, 0);
  assert.match(unknown.stdout, /未知路径/);
});

test("子进程环境隔离个人配置与凭据", () => {
  const home = path.join(os.tmpdir(), "fake-test-home");
  const env = buildIsolatedEnv(
    {
      PATH: "/usr/bin",
      HOME: "/Users/someone",
      OPENAI_API_KEY: "secret",
      AWS_SECRET_ACCESS_KEY: "secret",
      GIT_CONFIG_GLOBAL: "/Users/someone/.gitconfig",
      CUSTOM_SETTING: "value",
      GOCACHE: "/Users/someone/gocache",
    },
    home,
    {
      GOPATH: "/go",
      GOCACHE: "/go/cache",
      GOMODCACHE: "/go/mod",
      GOTOOLCHAIN: "local",
    },
  );
  assert.equal(env.HOME, home);
  assert.equal(env.USERPROFILE, home);
  assert.equal(env.OPENAI_API_KEY, undefined);
  assert.equal(env.AWS_SECRET_ACCESS_KEY, undefined);
  assert.equal(env.GIT_CONFIG_GLOBAL, undefined);
  assert.equal(env.CUSTOM_SETTING, undefined);
  assert.equal(env.PATH, "/usr/bin");
  assert.equal(env.GOPATH, "/go");
  assert.equal(env.GOCACHE, "/go/cache");
  assert.equal(env.GOMODCACHE, "/go/mod");
  assert.equal(env.GOPROXY, "off");
  assert.equal(env.GOSUMDB, "off");
  assert.equal(env.GOFLAGS, "-mod=readonly");
  assert.equal(env.GOENV, "off");
});

test("Go 环境探测也隔离个人配置与凭据", () => {
  const env = buildGoProbeEnv({
    PATH: "/usr/bin",
    HOME: "/Users/someone",
    OPENAI_API_KEY: "secret",
    AZURE_CLIENT_SECRET: "secret",
    GOENV: "/Users/someone/.config/go/env",
  });
  assert.equal(env.PATH, "/usr/bin");
  assert.equal(env.HOME, "/Users/someone");
  assert.equal(env.OPENAI_API_KEY, undefined);
  assert.equal(env.AZURE_CLIENT_SECRET, undefined);
  assert.equal(env.GOENV, "off");
  assert.equal(env.GOPROXY, "off");
  assert.equal(env.GOFLAGS, "-mod=readonly");
});