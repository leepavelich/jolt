export type Inline =
  | { t: "text"; v: string }
  | { t: "code"; v: string }
  | { t: "strong"; c: Inline[] }
  | { t: "em"; c: Inline[] }
  | { t: "del"; c: Inline[] }
  | { t: "link"; href: string; c: Inline[] }
  | { t: "br" };

export type Align = "left" | "center" | "right" | null;

export interface ListItem {
  checked: boolean | null;
  c: Block[];
}

export type Block =
  | { t: "h"; level: number; c: Inline[] }
  | { t: "p"; c: Inline[] }
  | { t: "code"; lang: string; v: string }
  | { t: "quote"; c: Block[] }
  | { t: "hr" }
  | { t: "list"; ordered: boolean; start: number; items: ListItem[] }
  | { t: "table"; align: Align[]; head: Inline[][]; rows: Inline[][][] };

const SAFE_SCHEME = /^(https?:|mailto:)/i;
const HAS_SCHEME = /^[a-z][a-z0-9+.-]*:/i;

export function safeHref(raw: string): string | null {
  const href = raw.trim().replace(/[\u0000-\u001f\u007f\s]+/g, "");
  if (!href) return null;
  if (SAFE_SCHEME.test(href)) return href;
  if (HAS_SCHEME.test(href)) return null;
  if (href.startsWith("//")) return null;
  return href;
}

const FENCE = /^ {0,3}(`{3,}|~{3,})\s*([\w+#.-]*)\s*$/;
const HEADING = /^ {0,3}(#{1,6})(?:\s+(.*?))?\s*#*\s*$/;
const HR = /^ {0,3}([-*_])(?:\s*\1){2,}\s*$/;
const QUOTE = /^ {0,3}> ?(.*)$/;
const BULLET = /^( *)([-*+])\s+(.*)$/;
const ORDERED = /^( *)(\d{1,9})[.)]\s+(.*)$/;
const TABLE_SEP = /^\s*\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)*\|?\s*$/;
const COMMENT_START = /^ {0,3}<!--/;

function isBlank(line: string): boolean {
  return line.trim() === "";
}

function listMatch(line: string): { indent: number; ordered: boolean; start: number; text: string } | null {
  const b = BULLET.exec(line);
  if (b && !HR.test(line)) return { indent: b[1].length, ordered: false, start: 1, text: b[3] };
  const o = ORDERED.exec(line);
  if (o) return { indent: o[1].length, ordered: true, start: Number(o[2]), text: o[3] };
  return null;
}

function splitRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
  const cells: string[] = [];
  let cur = "";
  for (let i = 0; i < s.length; i++) {
    if (s[i] === "\\" && s[i + 1] === "|") {
      cur += "|";
      i++;
    } else if (s[i] === "|") {
      cells.push(cur.trim());
      cur = "";
    } else cur += s[i];
  }
  cells.push(cur.trim());
  return cells;
}

function startsBlock(line: string, next: string | undefined): boolean {
  return (
    FENCE.test(line) ||
    HEADING.test(line) ||
    HR.test(line) ||
    QUOTE.test(line) ||
    COMMENT_START.test(line) ||
    !!listMatch(line) ||
    (line.includes("|") && next !== undefined && TABLE_SEP.test(next) && next.includes("-"))
  );
}

export function parseMarkdown(src: string): Block[] {
  const lines = src.replace(/\r\n?/g, "\n").replace(/\t/g, "    ").split("\n");
  return parseBlocks(lines);
}

function parseBlocks(lines: string[]): Block[] {
  const out: Block[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (isBlank(line)) {
      i++;
      continue;
    }
    if (COMMENT_START.test(line)) {
      while (i < lines.length && !lines[i].includes("-->")) i++;
      i++;
      continue;
    }
    const fence = FENCE.exec(line);
    if (fence) {
      const marker = fence[1];
      const body: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith(marker)) body.push(lines[i++]);
      i++;
      out.push({ t: "code", lang: fence[2], v: body.join("\n") });
      continue;
    }
    const heading = HEADING.exec(line);
    if (heading) {
      out.push({ t: "h", level: heading[1].length, c: parseInline(heading[2] ?? "") });
      i++;
      continue;
    }
    if (HR.test(line)) {
      out.push({ t: "hr" });
      i++;
      continue;
    }
    if (QUOTE.test(line)) {
      const body: string[] = [];
      while (i < lines.length && !isBlank(lines[i])) {
        const q = QUOTE.exec(lines[i]);
        body.push(q ? q[1] : lines[i]);
        i++;
      }
      out.push({ t: "quote", c: parseBlocks(body) });
      continue;
    }
    const lm = listMatch(line);
    if (lm) {
      i = parseList(lines, i, lm.indent, out);
      continue;
    }
    if (line.includes("|") && i + 1 < lines.length && TABLE_SEP.test(lines[i + 1]) && lines[i + 1].includes("-")) {
      const head = splitRow(line);
      const align: Align[] = splitRow(lines[i + 1]).map((c) =>
        c.startsWith(":") && c.endsWith(":") ? "center" : c.endsWith(":") ? "right" : c.startsWith(":") ? "left" : null,
      );
      i += 2;
      const rows: Inline[][][] = [];
      while (i < lines.length && !isBlank(lines[i]) && lines[i].includes("|")) {
        const cells = splitRow(lines[i]);
        rows.push(head.map((_, ci) => parseInline(cells[ci] ?? "")));
        i++;
      }
      out.push({ t: "table", align: head.map((_, ci) => align[ci] ?? null), head: head.map((h) => parseInline(h)), rows });
      continue;
    }
    const para: string[] = [];
    while (i < lines.length && !isBlank(lines[i]) && (para.length === 0 || !startsBlock(lines[i], lines[i + 1]))) {
      para.push(lines[i].trim());
      i++;
    }
    out.push({ t: "p", c: parseInline(para.join("\n")) });
  }
  return out;
}

function parseList(lines: string[], start: number, baseIndent: number, out: Block[]): number {
  const first = listMatch(lines[start])!;
  const list: Extract<Block, { t: "list" }> = { t: "list", ordered: first.ordered, start: first.start, items: [] };
  let i = start;
  while (i < lines.length) {
    const m = listMatch(lines[i]);
    if (!m || m.indent < baseIndent || m.indent > baseIndent + 1 || m.ordered !== list.ordered) break;
    const itemLines: string[] = [];
    let text = m.text;
    let checked: boolean | null = null;
    const task = /^\[([ xX])\]\s+(.*)$/.exec(text);
    if (task) {
      checked = task[1] !== " ";
      text = task[2];
    }
    itemLines.push(text);
    i++;
    const contentIndent = baseIndent + 2;
    while (i < lines.length) {
      const l = lines[i];
      if (isBlank(l)) {
        const nxt = lines[i + 1];
        if (nxt !== undefined && (nxt.length - nxt.trimStart().length >= contentIndent)) {
          itemLines.push("");
          i++;
          continue;
        }
        break;
      }
      const indent = l.length - l.trimStart().length;
      const lm = listMatch(l);
      if (lm && lm.indent <= baseIndent + 1) break;
      if (indent >= contentIndent || lm) {
        itemLines.push(l.slice(Math.min(indent, contentIndent)));
      } else if (!startsBlock(l, lines[i + 1])) {
        itemLines.push(l.trim());
      } else break;
      i++;
    }
    list.items.push({ checked, c: parseBlocks(itemLines) });
    if (i < lines.length && isBlank(lines[i])) {
      const nxt = lines[i + 1];
      const nm = nxt !== undefined ? listMatch(nxt) : null;
      if (nm && nm.indent === baseIndent && nm.ordered === list.ordered) i++;
    }
  }
  out.push(list);
  return i;
}

function findClosing(s: string, from: number, marker: string): number {
  let i = from;
  while (i < s.length) {
    if (s[i] === "\\") {
      i += 2;
      continue;
    }
    if (s.startsWith(marker, i)) return i;
    i++;
  }
  return -1;
}

const URL_RE = /^https?:\/\/[^\s<>"]+/;
const ESCAPABLE = "\\`*_{}[]()#+-.!|~<>";

export function parseInline(src: string): Inline[] {
  const out: Inline[] = [];
  let text = "";
  const flush = () => {
    if (text) {
      out.push({ t: "text", v: text });
      text = "";
    }
  };
  let i = 0;
  while (i < src.length) {
    const ch = src[i];
    if (ch === "\\" && i + 1 < src.length && ESCAPABLE.includes(src[i + 1])) {
      text += src[i + 1];
      i += 2;
      continue;
    }
    if (ch === "\n") {
      flush();
      out.push({ t: "br" });
      i++;
      continue;
    }
    if (ch === "`") {
      let n = 1;
      while (src[i + n] === "`") n++;
      const marker = "`".repeat(n);
      const end = src.indexOf(marker, i + n);
      if (end > 0) {
        flush();
        out.push({ t: "code", v: src.slice(i + n, end).replace(/^ (.*) $/, "$1") });
        i = end + n;
        continue;
      }
      text += marker;
      i += n;
      continue;
    }
    if ((ch === "*" || ch === "_") && src[i + 1] === ch) {
      const marker = ch + ch;
      const end = findClosing(src, i + 2, marker);
      if (end > i + 2) {
        flush();
        out.push({ t: "strong", c: parseInline(src.slice(i + 2, end)) });
        i = end + 2;
        continue;
      }
    }
    if (ch === "~" && src[i + 1] === "~") {
      const end = findClosing(src, i + 2, "~~");
      if (end > i + 2) {
        flush();
        out.push({ t: "del", c: parseInline(src.slice(i + 2, end)) });
        i = end + 2;
        continue;
      }
    }
    if (ch === "*" || ch === "_") {
      const prev = src[i - 1];
      const leftOk = ch === "*" || !prev || !/[\p{L}\p{N}]/u.test(prev);
      const next = src[i + 1];
      if (leftOk && next && next !== " " && next !== ch) {
        let end = findClosing(src, i + 1, ch);
        while (end > 0 && src[end + 1] === ch) end = findClosing(src, end + 2, ch);
        const after = end > 0 ? src[end + 1] : undefined;
        const rightOk = end > 0 && src[end - 1] !== " " && (ch === "*" || !after || !/[\p{L}\p{N}]/u.test(after));
        if (rightOk) {
          flush();
          out.push({ t: "em", c: parseInline(src.slice(i + 1, end)) });
          i = end + 1;
          continue;
        }
      }
    }
    if (ch === "[") {
      const close = matchBracket(src, i);
      if (close > 0 && src[close + 1] === "(") {
        const parenEnd = matchParen(src, close + 1);
        if (parenEnd > 0) {
          const rawHref = src.slice(close + 2, parenEnd).trim().split(/\s+"/)[0].replace(/^<|>$/g, "");
          const href = safeHref(rawHref);
          const label = parseInline(src.slice(i + 1, close));
          flush();
          if (href) out.push({ t: "link", href, c: label });
          else out.push(...label);
          i = parenEnd + 1;
          continue;
        }
      }
    }
    if (ch === "<") {
      if (src.startsWith("<!--", i)) {
        const end = src.indexOf("-->", i + 4);
        if (end >= 0) {
          i = end + 3;
          continue;
        }
      }
      const m = /^<(https?:\/\/[^>\s]+|mailto:[^>\s]+)>/.exec(src.slice(i));
      if (m) {
        const href = safeHref(m[1]);
        if (href) {
          flush();
          out.push({ t: "link", href, c: [{ t: "text", v: m[1].replace(/^mailto:/, "") }] });
          i += m[0].length;
          continue;
        }
      }
    }
    if ((ch === "h" || ch === "H") && (i === 0 || !/[\w/]/.test(src[i - 1]))) {
      const m = URL_RE.exec(src.slice(i));
      if (m) {
        let url = m[0];
        while (/[.,;:!?)\]'*_]$/.test(url)) {
          if (url.endsWith(")") && (url.match(/\(/g)?.length ?? 0) >= (url.match(/\)/g)?.length ?? 0)) break;
          url = url.slice(0, -1);
        }
        const href = safeHref(url);
        if (href) {
          flush();
          out.push({ t: "link", href, c: [{ t: "text", v: url }] });
          i += url.length;
          continue;
        }
      }
    }
    text += ch;
    i++;
  }
  flush();
  return out;
}

function matchBracket(s: string, open: number): number {
  let depth = 0;
  for (let i = open; i < s.length; i++) {
    if (s[i] === "\\") {
      i++;
      continue;
    }
    if (s[i] === "`") {
      const end = s.indexOf("`", i + 1);
      if (end > 0) {
        i = end;
        continue;
      }
    }
    if (s[i] === "[") depth++;
    else if (s[i] === "]" && --depth === 0) return i;
  }
  return -1;
}

function matchParen(s: string, open: number): number {
  let depth = 0;
  for (let i = open; i < s.length; i++) {
    if (s[i] === "\\") {
      i++;
      continue;
    }
    if (s[i] === "(") depth++;
    else if (s[i] === ")" && --depth === 0) return i;
    else if (s[i] === "\n") return -1;
  }
  return -1;
}
