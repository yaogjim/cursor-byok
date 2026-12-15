import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const localesDir = path.join(frontendRoot, "src/i18n/locales");
const catalogPath = path.join(frontendRoot, "src/i18n/generated/catalog.json");
const pluginPath = path.join(frontendRoot, "plugins/static-i18n-plugin.js");
const configPath = path.join(frontendRoot, "src/i18n/config.js");
const runtimePath = path.join(frontendRoot, "src/i18n/runtime.js");

const PLACEHOLDER_PATTERN = /\{(\d+)\}/g;
const FORMULA_PATTERN = /\$\{(\d+)\}/g;
const HAN_PATTERN = /\p{Script=Han}/u;

/** Locales whose scripts cannot legitimately contain Han characters. */
const HAN_FREE_LOCALES = new Set(["en-US", "ru-RU"]);

function readJSON(filePath) {
  return JSON.parse(fs.readFileSync(filePath, "utf8"));
}

function readText(filePath) {
  return fs.readFileSync(filePath, "utf8");
}

function collectMatches(text, pattern) {
  const counts = new Map();
  for (const match of String(text).matchAll(pattern)) {
    counts.set(match[1], (counts.get(match[1]) || 0) + 1);
  }
  return counts;
}

function mapsEqual(left, right) {
  if (left.size !== right.size) {
    return false;
  }
  for (const [key, value] of left) {
    if (right.get(key) !== value) {
      return false;
    }
  }
  return true;
}

function formatCountMap(counts) {
  return [...counts.entries()]
    .sort((a, b) => Number(a[0]) - Number(b[0]))
    .map(([index, count]) => `{${index}}×${count}`)
    .join(", ") || "none";
}

function newlineCount(text) {
  return (String(text).match(/\n/g) || []).length;
}

/**
 * Validates a locale payload against a catalog without touching the filesystem.
 * Returns a list of human readable errors; an empty list means the payload is valid.
 */
function validateMessages({ catalog, messages, supportedLocales, sourceLocale }) {
  const errors = [];
  const catalogKeys = Object.keys(catalog.entries);
  const catalogKeySet = new Set(catalogKeys);

  for (const locale of supportedLocales) {
    const localeMessages = messages[locale];
    if (!localeMessages || typeof localeMessages !== "object") {
      errors.push(`[${locale}] locale payload is missing`);
      continue;
    }

    const localeKeys = Object.keys(localeMessages);
    const missingKeys = catalogKeys.filter((key) => !(key in localeMessages));
    const unexpectedKeys = localeKeys.filter((key) => !catalogKeySet.has(key));
    if (missingKeys.length > 0) {
      errors.push(
        `[${locale}] missing ${missingKeys.length} catalog key(s), e.g. ${missingKeys.slice(0, 3).join(", ")}`,
      );
    }
    if (unexpectedKeys.length > 0) {
      errors.push(
        `[${locale}] contains ${unexpectedKeys.length} key(s) absent from the catalog, e.g. ${unexpectedKeys
          .slice(0, 3)
          .join(", ")}`,
      );
    }

    for (const key of catalogKeys) {
      const sourceText = catalog.entries[key].source;
      if (!(key in localeMessages)) {
        continue;
      }
      const value = localeMessages[key];

      if (typeof value !== "string") {
        errors.push(`[${locale}] ${key} is not a string`);
        continue;
      }

      if (locale !== sourceLocale && value.trim() === "") {
        errors.push(`[${locale}] ${key} is blank`);
        continue;
      }

      const expectedPlaceholders = collectMatches(sourceText, PLACEHOLDER_PATTERN);
      const actualPlaceholders = collectMatches(value, PLACEHOLDER_PATTERN);
      if (!mapsEqual(expectedPlaceholders, actualPlaceholders)) {
        errors.push(
          `[${locale}] ${key} placeholder mismatch (expected ${formatCountMap(
            expectedPlaceholders,
          )}, got ${formatCountMap(actualPlaceholders)})`,
        );
      }

      const expectedFormulas = collectMatches(sourceText, FORMULA_PATTERN);
      const actualFormulas = collectMatches(value, FORMULA_PATTERN);
      if (!mapsEqual(expectedFormulas, actualFormulas)) {
        errors.push(
          `[${locale}] ${key} formula fragment mismatch (expected ${formatCountMap(
            expectedFormulas,
          )}, got ${formatCountMap(actualFormulas)})`,
        );
      }

      if (newlineCount(value) !== newlineCount(sourceText)) {
        errors.push(
          `[${locale}] ${key} newline count mismatch (expected ${newlineCount(
            sourceText,
          )}, got ${newlineCount(value)})`,
        );
      }

      if (locale !== sourceLocale && HAN_FREE_LOCALES.has(locale) && HAN_PATTERN.test(value)) {
        errors.push(`[${locale}] ${key} still contains Chinese characters instead of a translation`);
      }
    }
  }

  return errors;
}

function extractStringArray(source, identifier) {
  const match = new RegExp(`const\\s+${identifier}\\s*=\\s*\\[([^\\]]*)\\]`).exec(source);
  if (!match) {
    return null;
  }
  return [...match[1].matchAll(/"([^"]+)"/g)].map((item) => item[1]);
}

function extractLocaleOptionValues(source) {
  const block = /const\s+LOCALE_OPTIONS\s*=\s*\[([\s\S]*?)\];/.exec(source);
  if (!block) {
    return null;
  }
  return [...block[1].matchAll(/value:\s*"([^"]+)"/g)].map((item) => item[1]);
}

function extractObjectKeys(source, identifier) {
  const block = new RegExp(`const\\s+${identifier}\\s*=\\s*\\{([\\s\\S]*?)\\n\\};`).exec(source);
  if (!block) {
    return null;
  }
  return [...block[1].matchAll(/(?:^|\n)\s*(?:"([^"]+)"|([A-Za-z_$][\w$]*))\s*:/g)].map(
    (item) => item[1] || item[2],
  );
}

function extractObjectValues(source, identifier) {
  const block = new RegExp(`const\\s+${identifier}\\s*=\\s*\\{([\\s\\S]*?)\\n\\};`).exec(source);
  if (!block) {
    return null;
  }
  return [...block[1].matchAll(/:\s*"([^"]+)"/g)].map((item) => item[1]);
}

function sameStringSet(left, right) {
  return left.length === right.length && left.every((value) => right.includes(value));
}

function checkLocaleRegistration({ supportedLocales, sourceLocale }) {
  const errors = [];
  const pluginSource = readText(pluginPath);
  const configSource = readText(configPath);
  const runtimeSource = readText(runtimePath);

  const pluginLocales = extractStringArray(pluginSource, "SUPPORTED_LOCALES");
  const configLocales = extractStringArray(configSource, "SUPPORTED_LOCALES");
  const optionValues = extractLocaleOptionValues(configSource);
  const configSourceMatch = /const\s+SOURCE_LOCALE\s*=\s*"([^"]+)"/.exec(configSource);

  if (!pluginLocales) {
    errors.push("plugins/static-i18n-plugin.js has no SUPPORTED_LOCALES array");
  } else if (!sameStringSet(pluginLocales, supportedLocales)) {
    errors.push(
      `static-i18n-plugin SUPPORTED_LOCALES (${pluginLocales.join(", ")}) differs from config SUPPORTED_LOCALES (${supportedLocales.join(", ")})`,
    );
  }

  if (!configLocales) {
    errors.push("src/i18n/config.js has no SUPPORTED_LOCALES array");
  }
  if (!optionValues) {
    errors.push("src/i18n/config.js has no LOCALE_OPTIONS array");
  } else if (!sameStringSet(optionValues, supportedLocales)) {
    errors.push(
      `LOCALE_OPTIONS values (${optionValues.join(", ")}) do not match SUPPORTED_LOCALES (${supportedLocales.join(", ")})`,
    );
  }
  if (!configSourceMatch || configSourceMatch[1] !== sourceLocale) {
    errors.push(`src/i18n/config.js SOURCE_LOCALE must be ${sourceLocale}`);
  }

  for (const locale of supportedLocales) {
    if (!new RegExp(`from\\s+"@/i18n/locales/${locale}\\.json"`).test(runtimeSource)) {
      errors.push(`src/i18n/runtime.js does not import src/i18n/locales/${locale}.json`);
    }
  }

  const runtimeLocales = extractObjectKeys(runtimeSource, "localeMessages");
  if (!runtimeLocales) {
    errors.push("src/i18n/runtime.js has no localeMessages map");
  } else if (!sameStringSet(runtimeLocales, supportedLocales)) {
    errors.push(
      `runtime localeMessages (${runtimeLocales.join(", ")}) do not match SUPPORTED_LOCALES (${supportedLocales.join(", ")})`,
    );
  }

  const languageMap = extractObjectKeys(runtimeSource, "languageLocaleMap");
  const languageLocales = extractObjectValues(runtimeSource, "languageLocaleMap");
  if (!languageMap || !languageLocales) {
    errors.push("src/i18n/runtime.js has no languageLocaleMap");
  } else {
    const unmapped = supportedLocales.filter(
      (locale) => !languageLocales.includes(locale) && locale !== sourceLocale,
    );
    if (unmapped.length > 0) {
      errors.push(`runtime languageLocaleMap does not map ${unmapped.join(", ")}`);
    }
  }

  const localeFiles = fs
    .readdirSync(localesDir)
    .filter((name) => name.endsWith(".json"))
    .map((name) => name.slice(0, -".json".length));
  if (!sameStringSet(localeFiles, supportedLocales)) {
    errors.push(
      `locale files (${localeFiles.join(", ")}) do not match SUPPORTED_LOCALES (${supportedLocales.join(", ")})`,
    );
  }

  return errors;
}

function runOverrideRejections({ catalog, messages, supportedLocales, sourceLocale }) {
  const sourceKey = Object.keys(catalog.entries).find((key) => {
    const source = catalog.entries[key].source;
    return (
      HAN_PATTERN.test(source) &&
      !source.includes("\n") &&
      !source.includes("{") &&
      !source.includes("}")
    );
  });
  const templateKey = Object.keys(catalog.entries).find((key) =>
    /\{0\}/.test(catalog.entries[key].source),
  );
  assert.ok(sourceKey, "expected a Chinese-only catalog entry for the override demo");
  assert.ok(templateKey, "expected a templated catalog entry for the override demo");

  const clone = () =>
    Object.fromEntries(
      Object.entries(messages).map(([locale, payload]) => [locale, { ...payload }]),
    );

  const cases = [
    {
      name: "blank translation",
      locale: "ru-RU",
      key: sourceKey,
      value: "   ",
      expect: /is blank/,
    },
    {
      name: "copied Chinese source",
      locale: "en-US",
      key: sourceKey,
      value: catalog.entries[sourceKey].source,
      expect: /Chinese characters/,
    },
    {
      name: "dropped placeholder",
      locale: "ja-JP",
      key: templateKey,
      value: "プレースホルダーがありません",
      expect: /placeholder mismatch/,
    },
    {
      name: "duplicated placeholder",
      locale: "ru-RU",
      key: templateKey,
      value: "{0} {0}",
      expect: /placeholder mismatch/,
    },
    {
      name: "missing key",
      locale: "en-US",
      key: templateKey,
      value: null,
      expect: /missing 1 catalog key/,
    },
    {
      name: "unexpected key",
      locale: "ja-JP",
      key: "zzzzzzzzzzzzzzzz",
      value: "unknown",
      expect: /absent from the catalog/,
    },
  ];

  const formulaKey = Object.keys(catalog.entries).find((key) =>
    catalog.entries[key].source.includes("${"),
  );
  assert.ok(formulaKey, "expected a catalog entry with a ${n} formula fragment for the override demo");
  cases.push({
    name: "dropped formula fragment",
    locale: "ru-RU",
    key: formulaKey,
    value: "formula dropped",
    expect: /formula fragment mismatch/,
  });

  for (const testCase of cases) {
    const mutated = clone();
    if (testCase.value === null) {
      delete mutated[testCase.locale][testCase.key];
    } else {
      mutated[testCase.locale][testCase.key] = testCase.value;
    }
    const errors = validateMessages({
      catalog,
      messages: mutated,
      supportedLocales,
      sourceLocale,
    });
    const rejected = errors.some((error) => testCase.expect.test(error));
    assert.ok(
      rejected,
      `override "${testCase.name}" must be rejected, got: ${errors.length ? errors.join("; ") : "no errors"}`,
    );
    console.log(`rejected in-memory override: ${testCase.name}`);
  }

  // The current catalog has no multi-line source message, so prove the newline rule
  // with a synthetic catalog that never touches the locale files on disk.
  const multilineSource = "第一行\n第二行";
  const multilineCatalog = {
    entries: {
      "demo-multiline": { source: multilineSource, kind: "text", placeholders: 0, refs: [] },
    },
  };
  const multilineMessages = {};
  for (const locale of supportedLocales) {
    multilineMessages[locale] = {
      "demo-multiline": locale === sourceLocale ? multilineSource : "first line second line",
    };
  }
  const multilineErrors = validateMessages({
    catalog: multilineCatalog,
    messages: multilineMessages,
    supportedLocales,
    sourceLocale,
  });
  assert.ok(
    multilineErrors.some((error) => /newline count mismatch/.test(error)),
    `collapsed newline must be rejected, got: ${multilineErrors.length ? multilineErrors.join("; ") : "no errors"}`,
  );
  console.log("rejected in-memory override: collapsed newline");
}

function main() {
  const catalog = readJSON(catalogPath);
  const supportedLocales = extractStringArray(readText(configPath), "SUPPORTED_LOCALES");
  assert.ok(Array.isArray(supportedLocales) && supportedLocales.length > 0, "config SUPPORTED_LOCALES missing");

  const sourceLocale = supportedLocales.includes("zh-CN") ? "zh-CN" : supportedLocales[0];

  const registrationErrors = checkLocaleRegistration({ supportedLocales, sourceLocale });
  if (registrationErrors.length > 0) {
    throw new Error(`locale registration is inconsistent:\n- ${registrationErrors.join("\n- ")}`);
  }

  const messages = {};
  for (const locale of supportedLocales) {
    messages[locale] = readJSON(path.join(localesDir, `${locale}.json`));
  }

  const errors = validateMessages({ catalog, messages, supportedLocales, sourceLocale });
  if (errors.length > 0) {
    throw new Error(`i18n catalog validation failed:\n- ${errors.slice(0, 40).join("\n- ")}`);
  }

  const keyCount = Object.keys(catalog.entries).length;
  const summary = supportedLocales
    .map((locale) => `${locale}=${Object.keys(messages[locale]).length}`)
    .join(", ");
  console.log(`i18n catalog OK: ${keyCount} keys (${summary})`);

  runOverrideRejections({ catalog, messages, supportedLocales, sourceLocale });
  console.log("i18n catalog tests passed");
}

main();