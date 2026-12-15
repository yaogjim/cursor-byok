import { spawnSync } from "node:child_process";
import { readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";

const scripts = new URL("./", import.meta.url);
const tests = readdirSync(scripts, { withFileTypes: true })
  .filter((entry) => entry.isFile() && /^test-.*\.mjs$/.test(entry.name))
  .map((entry) => entry.name)
  .sort();

if (tests.length === 0) {
  console.error("No frontend test scripts found");
  process.exit(1);
}

const failed = [];
for (const test of tests) {
  console.log(`\n=== ${test} ===`);
  const result = spawnSync(process.execPath, [fileURLToPath(new URL(test, scripts))], {
    cwd: fileURLToPath(new URL("../", scripts)),
    stdio: "inherit",
  });
  if (result.status !== 0) {
    failed.push(`${test} (${result.error?.message ?? result.signal ?? result.status})`);
  }
}

if (failed.length > 0) {
  console.error(`\nFailed frontend tests:\n${failed.join("\n")}`);
  process.exitCode = 1;
} else {
  console.log(`\nAll ${tests.length} frontend test scripts passed`);
}