import { describe, expect, test } from "bun:test";
import { parseInline, parseMarkdown, safeHref } from "./markdown";

describe("markdown", () => {
  test("headings, paragraphs and hr", () => {
    expect(parseMarkdown("# Title\n\nHello\nworld\n\n---")).toEqual([
      { t: "h", level: 1, c: [{ t: "text", v: "Title" }] },
      { t: "p", c: [{ t: "text", v: "Hello" }, { t: "br" }, { t: "text", v: "world" }] },
      { t: "hr" },
    ]);
  });

  test("fenced code keeps content verbatim", () => {
    expect(parseMarkdown("```ts\nconst a = `<b>`;\n**no**\n```")).toEqual([
      { t: "code", lang: "ts", v: "const a = `<b>`;\n**no**" },
    ]);
  });

  test("inline formatting", () => {
    expect(parseInline("a **bold** _em_ `code` ~~gone~~")).toEqual([
      { t: "text", v: "a " },
      { t: "strong", c: [{ t: "text", v: "bold" }] },
      { t: "text", v: " " },
      { t: "em", c: [{ t: "text", v: "em" }] },
      { t: "text", v: " " },
      { t: "code", v: "code" },
      { t: "text", v: " " },
      { t: "del", c: [{ t: "text", v: "gone" }] },
    ]);
  });

  test("snake_case is not emphasis", () => {
    expect(parseInline("my_var_name")).toEqual([{ t: "text", v: "my_var_name" }]);
  });

  test("links and autolinks", () => {
    expect(parseInline("[Jira](https://x.atlassian.net/browse/A-1) and https://example.com/a.")).toEqual([
      { t: "link", href: "https://x.atlassian.net/browse/A-1", c: [{ t: "text", v: "Jira" }] },
      { t: "text", v: " and " },
      { t: "link", href: "https://example.com/a", c: [{ t: "text", v: "https://example.com/a" }] },
      { t: "text", v: "." },
    ]);
  });

  test("unsafe link schemes are dropped", () => {
    expect(parseInline("[x](javascript:alert(1))")).toEqual([{ t: "text", v: "x" }]);
    expect(parseInline("[x]( JaVaScRiPt:alert(1))")).toEqual([{ t: "text", v: "x" }]);
    expect(parseInline("[x](java\tscript:alert(1))")).toEqual([{ t: "text", v: "x" }]);
    expect(safeHref("data:text/html,<script>")).toBeNull();
    expect(safeHref("//evil.com")).toBeNull();
    expect(safeHref("/browse/ENG-1")).toBe("/browse/ENG-1");
    expect(safeHref("mailto:a@b.c")).toBe("mailto:a@b.c");
  });

  test("html is plain text", () => {
    expect(parseInline("<img src=x onerror=alert(1)>")).toEqual([{ t: "text", v: "<img src=x onerror=alert(1)>" }]);
  });

  test("html and preserved adf comments are hidden outside code blocks", () => {
    expect(parseMarkdown("Hello\n\n<!-- adf:{\"type\":\"mediaSingle\"} -->\n\nWorld")).toEqual([
      { t: "p", c: [{ t: "text", v: "Hello" }] },
      { t: "p", c: [{ t: "text", v: "World" }] },
    ]);
    expect(parseInline("before <!-- adf:{} -->after")).toEqual([{ t: "text", v: "before after" }]);
    expect(parseMarkdown("```html\n<!-- kept in code -->\n```")).toEqual([
      { t: "code", lang: "html", v: "<!-- kept in code -->" },
    ]);
  });

  test("nested and task lists", () => {
    const blocks = parseMarkdown("- one\n  - nested\n- [x] done\n- [ ] todo\n\n1. first\n2. second");
    expect(blocks).toHaveLength(2);
    const ul = blocks[0] as Extract<(typeof blocks)[number], { t: "list" }>;
    expect(ul.ordered).toBe(false);
    expect(ul.items).toHaveLength(3);
    expect(ul.items[0].c[1]).toMatchObject({ t: "list", items: [{ c: [{ t: "p" }] }] });
    expect(ul.items[1].checked).toBe(true);
    expect(ul.items[2].checked).toBe(false);
    expect(blocks[1]).toMatchObject({ t: "list", ordered: true, start: 1 });
  });

  test("blockquote and table", () => {
    const blocks = parseMarkdown("> quoted **bit**\n\n| a | b |\n|---|--:|\n| 1 | 2 |");
    expect(blocks[0]).toMatchObject({ t: "quote", c: [{ t: "p" }] });
    expect(blocks[1]).toMatchObject({ t: "table", align: [null, "right"], rows: [[[{ t: "text", v: "1" }], [{ t: "text", v: "2" }]]] });
  });
});
