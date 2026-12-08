import { memo, useMemo, type ReactNode } from "react";
import { parseMarkdown, type Block, type Inline } from "../lib/markdown";

function renderInline(nodes: Inline[], keyPrefix = ""): ReactNode[] {
  return nodes.map((n, i) => {
    const key = `${keyPrefix}${i}`;
    switch (n.t) {
      case "text":
        return n.v;
      case "br":
        return <br key={key} />;
      case "code":
        return (
          <code key={key} className="rounded bg-raised px-1 py-px font-mono text-[0.88em] text-fg">
            {n.v}
          </code>
        );
      case "strong":
        return (
          <strong key={key} className="font-semibold text-fg">
            {renderInline(n.c, key)}
          </strong>
        );
      case "em":
        return <em key={key}>{renderInline(n.c, key)}</em>;
      case "del":
        return (
          <del key={key} className="text-muted">
            {renderInline(n.c, key)}
          </del>
        );
      case "link":
        return (
          <a key={key} href={n.href} target="_blank" rel="noopener noreferrer nofollow" className="text-accent-strong underline-offset-2 hover:underline">
            {renderInline(n.c, key)}
          </a>
        );
    }
  });
}

const H_CLASS = ["", "text-[17px] font-semibold", "text-[15px] font-semibold", "text-[14px] font-semibold", "text-[13px] font-semibold", "text-[13px] font-semibold text-muted", "text-[12px] font-semibold uppercase tracking-wide text-muted"];

function renderBlocks(blocks: Block[], keyPrefix = ""): ReactNode[] {
  return blocks.map((b, i) => {
    const key = `${keyPrefix}${i}`;
    switch (b.t) {
      case "h": {
        const Tag = `h${Math.min(b.level + 1, 6)}` as "h2";
        return (
          <Tag key={key} className={`${H_CLASS[b.level]} mt-4 mb-1.5 first:mt-0 text-fg`}>
            {renderInline(b.c, key)}
          </Tag>
        );
      }
      case "p":
        return (
          <p key={key} className="my-2 first:mt-0 last:mb-0">
            {renderInline(b.c, key)}
          </p>
        );
      case "code":
        return (
          <pre key={key} className="my-2 overflow-x-auto rounded-md border border-line bg-bg px-3 py-2 font-mono text-[12px] leading-relaxed">
            <code>{b.v}</code>
          </pre>
        );
      case "quote":
        return (
          <blockquote key={key} className="my-2 border-l-2 border-line-strong pl-3 text-muted">
            {renderBlocks(b.c, key)}
          </blockquote>
        );
      case "hr":
        return <hr key={key} className="my-3 border-line" />;
      case "list": {
        const items = b.items.map((it, j) => (
          <li key={j} className={it.checked !== null ? "flex list-none items-start gap-2 -ml-4" : "pl-0.5"}>
            {it.checked !== null && (
              <input type="checkbox" checked={it.checked} readOnly tabIndex={-1} className="mt-[3px] accent-[var(--accent)]" />
            )}
            <div className="min-w-0 [&>p]:my-0">{renderBlocks(it.c, `${key}-${j}-`)}</div>
          </li>
        ));
        return b.ordered ? (
          <ol key={key} start={b.start} className="my-2 list-decimal space-y-0.5 pl-5">
            {items}
          </ol>
        ) : (
          <ul key={key} className="my-2 list-disc space-y-0.5 pl-5">
            {items}
          </ul>
        );
      }
      case "table":
        return (
          <div key={key} className="my-2 overflow-x-auto">
            <table className="w-full border-collapse text-[12.5px]">
              <thead>
                <tr>
                  {b.head.map((c, j) => (
                    <th key={j} style={{ textAlign: b.align[j] ?? "left" }} className="border border-line bg-raised px-2 py-1 font-semibold">
                      {renderInline(c, `${key}h${j}`)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {b.rows.map((r, ri) => (
                  <tr key={ri}>
                    {r.map((c, j) => (
                      <td key={j} style={{ textAlign: b.align[j] ?? "left" }} className="border border-line px-2 py-1">
                        {renderInline(c, `${key}r${ri}c${j}`)}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        );
    }
  });
}

export const Markdown = memo(function Markdown({ source, className = "" }: { source: string; className?: string }) {
  const blocks = useMemo(() => parseMarkdown(source), [source]);
  return <div className={`break-words text-[13px] leading-[1.6] text-fg/90 ${className}`}>{renderBlocks(blocks)}</div>;
});
