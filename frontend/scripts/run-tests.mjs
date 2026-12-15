import { spawnSync } from "node:child_process";
import { readdirSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendRoot = fileURLToPath(new URL("../", import.meta.url));
const ignoredDirectories = new Set([
  ".git",
  ".vite",
  "coverage",
  "dist",
  "node_modules",
]);

function collectTests(directory, relativeDirectory = "") {
  const entries = readdirSync(directory, { withFileTypes: true })
    .sort((left, right) => (
      left.name < right.name ? -1 : left.name > right.name ? 1 : 0
    ));
  const scriptTests = [];
  const nodeTests = [];

  for (const entry of entries) {
    const absolutePath = path.join(directory, entry.name);
    const relativePath = relativeDirectory
      ? `${relativeDirectory}/${entry.name}`
      : entry.name;
    if (entry.isDirectory()) {
      if (!ignoredDirectories.has(entry.name)) {
        const nested = collectTests(absolutePath, relativePath);
        scriptTests.push(...nested.scriptTests);
        nodeTests.push(...nested.nodeTests);
      }
      continue;
    }
    if (!entry.isFile()) {
      continue;
    }
    if (
      relativePath.startsWith("scripts/")
      && /^test-.*\.mjs$/.test(entry.name)
    ) {
      scriptTests.push({ kind: "script", relativePath, absolutePath });
    } else if (
      relativePath.startsWith("src/")
      && /\.test\.(?:js|mjs|cjs)$/.test(entry.name)
    ) {
      nodeTests.push({ kind: "node-test", relativePath, absolutePath });
    }
  }

  return { scriptTests, nodeTests };
}

function compareRelativePath(left, right) {
  if (left.relativePath < right.relativePath) {
    return -1;
  }
  if (left.relativePath > right.relativePath) {
    return 1;
  }
  return 0;
}

const { scriptTests, nodeTests } = collectTests(frontendRoot);
scriptTests.sort(compareRelativePath);
nodeTests.sort(compareRelativePath);
const tests = [...scriptTests, ...nodeTests];

if (tests.length === 0) {
  console.error("No frontend tests found");
  process.exit(1);
}
if (scriptTests.length === 0) {
  console.error("No frontend script tests (scripts/test-*.mjs) found");
  process.exit(1);
}
if (nodeTests.length === 0) {
  console.error("No frontend node:test files (src/**/*.test.js) found");
  process.exit(1);
}

const failed = [];
for (const test of tests) {
  console.log(`\n=== ${test.relativePath} ===`);
  const args = test.kind === "node-test"
    ? ["--test", test.absolutePath]
    : [test.absolutePath];
  const result = spawnSync(process.execPath, args, {
    cwd: frontendRoot,
    stdio: "inherit",
  });
  if (result.status !== 0) {
    failed.push(
      `${test.relativePath} (${result.error?.message ?? result.signal ?? result.status})`,
    );
  }
}

if (failed.length > 0) {
  console.error(`\nFailed frontend tests:\n${failed.join("\n")}`);
  process.exitCode = 1;
} else {
  console.log(
    `\nAll ${tests.length} frontend tests passed (${scriptTests.length} scripts, ${nodeTests.length} node:test files)`,
  );
}