const HTML_ESCAPES = Object.freeze({
  "&": "&amp;",
  "<": "&lt;",
  ">": "&gt;",
  '"': "&quot;",
  "'": "&#39;",
});

const FENCE_RE = /^\s{0,3}(`{3,}|~{3,})\s*([\w+-]*)\s*$/;
const HEADING_RE = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/;
const HR_RE = /^\s{0,3}([-*_])(?:\s*\1){2,}\s*$/;
const BLOCKQUOTE_RE = /^\s{0,3}>\s?(.*)$/;
const UL_RE = /^\s{0,3}[-*+]\s+(.*)$/;
const OL_RE = /^\s{0,3}(\d+)[.)]\s+(.*)$/;
const LIST_MARKER_RE = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const TABLE_SEPARATOR_CELL_RE = /^:?-{3,}:?$/;
const TOKEN_RE = /\u0000(\d+)\u0000/g;
const TRAILING_URL_PUNCTUATION_RE = /[),.;!?，。；！？）】]$/;

function escapeHtml(value) {
  return String(value ?? "").replace(/[&<>"']/g, (character) => HTML_ESCAPES[character]);
}

function safeHref(value) {
  const href = String(value ?? "").trim();
  if (/^(?:https?:\/\/|mailto:)/i.test(href)) {
    return href;
  }
  return "";
}

function isBlockStart(line) {
  return (
    FENCE_RE.test(line)
    || HEADING_RE.test(line)
    || HR_RE.test(line)
    || BLOCKQUOTE_RE.test(line)
    || UL_RE.test(line)
    || OL_RE.test(line)
  );
}

function matchListMarker(line) {
  const match = String(line ?? "").match(LIST_MARKER_RE);
  if (!match) {
    return null;
  }
  const ordered = /\d/.test(match[2]);
  return {
    indent: match[1].length,
    ordered,
    number: ordered ? Number.parseInt(match[2], 10) : 1,
    text: match[3],
  };
}

function splitTableRow(line) {
  let trimmed = String(line ?? "").trim();
  if (trimmed.startsWith("|")) {
    trimmed = trimmed.slice(1);
  }
  if (trimmed.endsWith("|")) {
    trimmed = trimmed.slice(0, -1);
  }
  return trimmed
    .replace(/\\\|/g, "\u0001")
    .split("|")
    .map((cell) => cell.replace(/\u0001/g, "|").trim());
}

function isTableSeparator(line) {
  if (!String(line ?? "").includes("-")) {
    return false;
  }
  const cells = splitTableRow(line);
  return cells.length > 0 && cells.every((cell) => TABLE_SEPARATOR_CELL_RE.test(cell));
}

function tableCellAlignment(cell) {
  const starts = cell.startsWith(":");
  const ends = cell.endsWith(":");
  if (starts && ends) {
    return "center";
  }
  if (ends) {
    return "right";
  }
  if (starts) {
    return "left";
  }
  return "";
}

function renderInline(source, { autolinks = true } = {}) {
  const tokens = [];
  const storeToken = (html) => {
    tokens.push(html);
    return `\u0000${tokens.length - 1}\u0000`;
  };

  let text = String(source ?? "");

  text = text.replace(/(`+)([\s\S]*?)\1/g, (_match, _ticks, code) => (
    storeToken(`<code>${escapeHtml(code)}</code>`)
  ));

  text = text.replace(/(!?)\[([^\]]*)\]\(\s*([^)\s]+)(?:\s+"[^"]*")?\s*\)/g, (_match, bang, label, url) => {
    const href = safeHref(url);
    if (bang) {
      return storeToken(escapeHtml(label || href));
    }
    if (!href) {
      return storeToken(renderInline(label, { autolinks: false }));
    }
    return storeToken(
      `<a href="${escapeHtml(href)}" target="_blank" rel="noopener noreferrer">${renderInline(label, { autolinks: false })}</a>`,
    );
  });

  if (autolinks) {
    text = text.replace(/\bhttps?:\/\/[^\s<>"'`]+/g, (match) => {
      let url = match;
      let suffix = "";
      while (url && TRAILING_URL_PUNCTUATION_RE.test(url)) {
        suffix = url.slice(-1) + suffix;
        url = url.slice(0, -1);
      }
      const href = safeHref(url);
      if (!href) {
        return match;
      }
      return `${storeToken(`<a href="${escapeHtml(href)}" target="_blank" rel="noopener noreferrer">${escapeHtml(url)}</a>`)}${suffix}`;
    });
  }

  text = escapeHtml(text);
  text = text.replace(/\*\*([\s\S]+?)\*\*/g, "<strong>$1</strong>");
  text = text.replace(/(^|[^\w])__([^_\n]+?)__(?=[^\w]|$)/g, "$1<strong>$2</strong>");
  text = text.replace(/~~([\s\S]+?)~~/g, "<del>$1</del>");
  text = text.replace(/\*([^*\n]+)\*/g, "<em>$1</em>");
  text = text.replace(/(^|[^\w])_([^_\n]+?)_(?=[^\w]|$)/g, "$1<em>$2</em>");
  text = text.replace(/\n/g, "<br>");

  for (let pass = 0; pass <= tokens.length && text.includes("\u0000"); pass += 1) {
    text = text.replace(TOKEN_RE, (_match, index) => tokens[Number(index)] ?? "");
  }
  return text;
}

function parseList(lines, startIndex, baseIndent, ordered) {
  const items = [];
  const itemTag = ordered ? "ol" : "ul";
  let startNumber = null;
  let index = startIndex;

  while (index < lines.length) {
    const marker = matchListMarker(lines[index]);
    if (!marker || marker.indent !== baseIndent || marker.ordered !== ordered) {
      break;
    }
    if (startNumber === null) {
      startNumber = marker.number;
    }
    let itemText = marker.text;
    let nestedHtml = "";
    index += 1;

    while (index < lines.length) {
      const current = lines[index];
      if (!current.trim()) {
        let next = index + 1;
        while (next < lines.length && !lines[next].trim()) {
          next += 1;
        }
        if (next >= lines.length) {
          break;
        }
        const nextMarker = matchListMarker(lines[next]);
        if (nextMarker && nextMarker.indent === baseIndent && nextMarker.ordered === ordered) {
          index = next;
          break;
        }
        if (nextMarker && nextMarker.indent > baseIndent) {
          index = next;
          continue;
        }
        if (/^[ \t]+/.test(lines[next]) && !isBlockStart(lines[next].trimStart())) {
          index = next;
          continue;
        }
        break;
      }

      const nextMarker = matchListMarker(current);
      if (nextMarker) {
        if (nextMarker.indent === baseIndent && nextMarker.ordered === ordered) {
          break;
        }
        if (nextMarker.indent > baseIndent) {
          const nested = parseList(lines, index, nextMarker.indent, nextMarker.ordered);
          nestedHtml += nested.html;
          index = nested.index;
          continue;
        }
        break;
      }

      if (/^\s+/.test(current) && isBlockStart(current.trimStart())) {
        break;
      }
      if (/^\s+/.test(current) || !isBlockStart(current)) {
        itemText += `\n${current.trim()}`;
        index += 1;
        continue;
      }
      break;
    }

    items.push(`<li>${renderInline(itemText)}${nestedHtml}</li>`);
  }

  const startAttr = ordered && startNumber !== null && startNumber !== 1 ? ` start="${startNumber}"` : "";
  return {
    html: `<${itemTag}${startAttr}>${items.join("")}</${itemTag}>`,
    index,
  };
}

function renderTable(lines, startIndex) {
  const headerCells = splitTableRow(lines[startIndex]);
  const separatorCells = splitTableRow(lines[startIndex + 1]);
  const columnCount = headerCells.length;
  const alignments = [];
  for (let column = 0; column < columnCount; column += 1) {
    alignments.push(tableCellAlignment(separatorCells[column] || ""));
  }

  const renderCell = (tag, content, column) => {
    const align = alignments[column] ? ` align="${alignments[column]}"` : "";
    return `<${tag}${align}>${renderInline(content)}</${tag}>`;
  };

  const headerHtml = headerCells.map((cell, column) => renderCell("th", cell, column)).join("");
  const rows = [];
  let index = startIndex + 2;
  while (index < lines.length && lines[index].trim() && lines[index].includes("|")) {
    const cells = splitTableRow(lines[index]);
    const rowHtml = [];
    for (let column = 0; column < columnCount; column += 1) {
      rowHtml.push(renderCell("td", cells[column] || "", column));
    }
    rows.push(`<tr>${rowHtml.join("")}</tr>`);
    index += 1;
  }

  return {
    html: `<table><thead><tr>${headerHtml}</tr></thead><tbody>${rows.join("")}</tbody></table>`,
    index,
  };
}

function renderBlocks(lines) {
  const output = [];
  let index = 0;

  while (index < lines.length) {
    const line = lines[index];

    if (!line.trim()) {
      index += 1;
      continue;
    }

    const fence = line.match(FENCE_RE);
    if (fence) {
      const marker = fence[1][0];
      const fenceLength = fence[1].length;
      const language = escapeHtml(fence[2] || "");
      const closeRe = new RegExp(`^\\s{0,3}${marker === "`" ? "`" : "~"}{${fenceLength},}\\s*$`);
      const codeLines = [];
      index += 1;
      while (index < lines.length && !closeRe.test(lines[index])) {
        codeLines.push(lines[index]);
        index += 1;
      }
      if (index < lines.length) {
        index += 1;
      }
      const classAttr = language ? ` class="language-${language}"` : "";
      output.push(`<pre><code${classAttr}>${escapeHtml(codeLines.join("\n"))}</code></pre>`);
      continue;
    }

    const heading = line.match(HEADING_RE);
    if (heading) {
      const level = heading[1].length;
      output.push(`<h${level}>${renderInline(heading[2])}</h${level}>`);
      index += 1;
      continue;
    }

    if (HR_RE.test(line)) {
      output.push("<hr>");
      index += 1;
      continue;
    }

    if (BLOCKQUOTE_RE.test(line)) {
      const quoteLines = [];
      while (index < lines.length) {
        const match = lines[index].match(BLOCKQUOTE_RE);
        if (match) {
          quoteLines.push(match[1]);
          index += 1;
          continue;
        }
        if (!lines[index].trim() && index + 1 < lines.length && BLOCKQUOTE_RE.test(lines[index + 1])) {
          quoteLines.push("");
          index += 1;
          continue;
        }
        break;
      }
      output.push(`<blockquote>${renderBlocks(quoteLines)}</blockquote>`);
      continue;
    }

    const listMarker = matchListMarker(line);
    if (listMarker && listMarker.indent <= 3) {
      const parsed = parseList(lines, index, listMarker.indent, listMarker.ordered);
      output.push(parsed.html);
      index = parsed.index;
      continue;
    }

    if (line.includes("|") && index + 1 < lines.length && isTableSeparator(lines[index + 1])) {
      const parsed = renderTable(lines, index);
      output.push(parsed.html);
      index = parsed.index;
      continue;
    }

    const paragraphLines = [line];
    index += 1;
    while (
      index < lines.length
      && lines[index].trim()
      && !isBlockStart(lines[index])
      && !(lines[index].includes("|") && index + 1 < lines.length && isTableSeparator(lines[index + 1]))
    ) {
      paragraphLines.push(lines[index]);
      index += 1;
    }
    output.push(`<p>${renderInline(paragraphLines.join("\n"))}</p>`);
  }

  return output.join("\n");
}

export function renderMarkdown(source) {
  const normalized = String(source ?? "")
    .replace(/\r\n?/g, "\n")
    .replace(/\u0000/g, "");
  return renderBlocks(normalized.split("\n"));
}