import React, { useState } from 'react';
import { Check, Copy } from 'lucide-react';
import { SmartLink, trimBareUrl } from './LinkText';

interface Block {
  type: 'code' | 'text';
  lang?: string;
  content: string;
}

interface ListItemNode {
  ordered: boolean;
  num?: number;
  text: string;
  subItems: string[];
  extraParagraphs: string[];
}

function splitCodeBlocks(src: string): Block[] {
  const blocks: Block[] = [];
  let lines: string[] = [];
  let fence: { marker: string; lang: string } | undefined;
  const flush = () => {
    if (fence) {
      blocks.push({ type: 'code', lang: fence.lang, content: lines.join('\n') });
    } else if (lines.length > 0) {
      blocks.push({ type: 'text', content: lines.join('\n') });
    }
    lines = [];
  };
  for (const line of src.split(/\r?\n/)) {
    const match = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
    if (!match) {
      lines.push(line);
      continue;
    }
    const [, marker, info] = match;
    if (fence) {
      if (marker[0] === fence.marker[0] && marker.length >= fence.marker.length && !info.trim()) {
        flush();
        fence = undefined;
      } else {
        lines.push(line);
      }
    } else if (marker[0] === '`' && info.includes('`')) {
      lines.push(line);
    } else {
      flush();
      fence = { marker, lang: info.trim().split(/\s+/)[0] || 'text' };
    }
  }
  flush();
  return blocks;
}

function renderInline(text: string): React.ReactNode[] {
  const nodes: React.ReactNode[] = [];
  const tokenRe =
    /(`[^`]+`|\[[^\]]+\]\((https?:\/\/[^)\s]+)\)|https?:\/\/[^\s<>"'`]+|\*\*[^*]+\*\*|~~[^~]+~~|\*[^*]+\*)/g;
  let last = 0;
  let match: RegExpExecArray | null;
  let key = 0;

  while ((match = tokenRe.exec(text)) !== null) {
    if (match.index > last) {
      nodes.push(text.slice(last, match.index));
    }
    const tok = match[0];
    if (tok.startsWith('`') && tok.endsWith('`')) {
      nodes.push(
        <code
          key={key++}
          className="px-1.5 py-[1px] rounded-[5px] text-[0.875em] font-mono align-baseline"
          style={{
            background: 'var(--inline-code-bg)',
            border: '1px solid var(--inline-code-border)',
            color: 'var(--text-primary)',
          }}
        >
          {tok.slice(1, -1)}
        </code>,
      );
    } else if (tok.startsWith('[') && match[2]) {
      const label = tok.slice(1, tok.indexOf(']('));
      nodes.push(
        <SmartLink key={key++} href={match[2]}>
          {label}
        </SmartLink>,
      );
    } else if (/^https?:\/\//.test(tok)) {
      const { url, trailing } = trimBareUrl(tok);
      if (url.length > 'https://'.length) {
        nodes.push(
          <SmartLink key={key++} href={url}>
            {url}
          </SmartLink>,
        );
        if (trailing) nodes.push(trailing);
      } else {
        nodes.push(tok);
      }
    } else if (tok.startsWith('**') && tok.endsWith('**')) {
      nodes.push(
        <strong key={key++} className="font-semibold" style={{ color: 'var(--text-primary)' }}>
          {tok.slice(2, -2)}
        </strong>,
      );
    } else if (tok.startsWith('~~') && tok.endsWith('~~')) {
      nodes.push(
        <del key={key++} style={{ color: 'var(--text-muted)' }}>
          {tok.slice(2, -2)}
        </del>,
      );
    } else if (tok.startsWith('*') && tok.endsWith('*')) {
      nodes.push(<em key={key++}>{tok.slice(1, -1)}</em>);
    }
    last = tokenRe.lastIndex;
  }

  if (last < text.length) {
    nodes.push(text.slice(last));
  }
  return nodes;
}

function CodeBlock({ lang, content, previewMarkdown }: { lang: string; content: string; previewMarkdown: boolean }) {
  const [copied, setCopied] = useState(false);
  const [showSource, setShowSource] = useState(false);

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(content);
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    } catch {
      // ignore clipboard restrictions
    }
  };

  return (
    <div
      className="my-3.5 rounded-[10px] overflow-hidden"
      style={{ background: 'var(--code-bg)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
    >
      <div
        className="flex items-center justify-between px-3.5 py-1.5 text-[11px]"
        style={{ borderBottom: '1px solid var(--border)', color: 'var(--text-muted)' }}
      >
        <span className="font-mono uppercase tracking-wider">{lang}</span>
        <div className="flex items-center gap-2">
          {previewMarkdown && (
            <button
              type="button"
              onClick={() => setShowSource((current) => !current)}
              className="px-1.5 py-0.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
            >
              {showSource ? '预览' : '源码'}
            </button>
          )}
          <button
            type="button"
            onClick={handleCopy}
            className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
            style={{ color: 'var(--text-secondary)' }}
          >
            {copied ? <Check size={11.5} /> : <Copy size={11.5} />}
            <span>{copied ? '已复制' : '复制'}</span>
          </button>
        </div>
      </div>
      {previewMarkdown && !showSource ? (
        <div className="px-4 py-3" style={{ background: 'var(--bg-canvas)' }}>
          <MarkdownView content={content} variant="chat" />
        </div>
      ) : (
        <pre className="px-3.5 py-3 m-0 overflow-x-auto text-[12.5px] leading-[1.65] font-mono">
          <code>{content}</code>
        </pre>
      )}
    </div>
  );
}

function countIndent(line: string): number {
  let n = 0;
  for (let i = 0; i < line.length; i++) {
    if (line[i] === ' ') n += 1;
    else if (line[i] === '\t') n += 2;
    else break;
  }
  return n;
}

function parseTableRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith('|')) s = s.slice(1);
  if (s.endsWith('|')) s = s.slice(0, -1);
  return s.split('|').map((c) => c.trim());
}

function isTableSeparator(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed.includes('-')) return false;
  const cells = parseTableRow(trimmed);
  if (cells.length === 0) return false;
  return cells.every((c) => /^:?-{3,}:?$/.test(c.trim()));
}

function parseTableAlignments(sepLine: string): ('left' | 'center' | 'right')[] {
  return parseTableRow(sepLine).map((cell) => {
    const c = cell.trim();
    const left = c.startsWith(':');
    const right = c.endsWith(':');
    if (left && right) return 'center';
    if (right) return 'right';
    return 'left';
  });
}

export const MarkdownView: React.FC<{ content: string; variant?: 'chat' }> = ({ content, variant }) => {
  const blocks = splitCodeBlocks(content);

  return (
    <div
      className={variant === 'chat'
        ? 'space-y-3 text-[15px] leading-[1.75] [overflow-wrap:anywhere]'
        : 'space-y-2.5 break-words text-[14px] leading-[1.75]'}
      style={{ color: 'var(--text-primary)' }}
    >
      {blocks.map((blk, i) => {
        if (blk.type === 'code') {
          const lang = blk.lang || 'text';
          return (
            <CodeBlock
              key={i}
              lang={lang}
              content={blk.content}
              previewMarkdown={variant === 'chat' && /^(?:markdown|md)$/i.test(lang)}
            />
          );
        }

        const lines = blk.content.split('\n');
        const elements: React.ReactNode[] = [];
        let listItems: ListItemNode[] = [];

        const flushList = (keyBase: string) => {
          if (listItems.length === 0) return;
          const ordered = listItems[0].ordered;
          if (ordered) {
            const startNum = listItems[0].num ?? 1;
            elements.push(
              <ol
                key={keyBase}
                start={startNum}
                className="list-decimal pl-5 space-y-2 my-2 marker:text-[var(--text-muted)] marker:font-medium"
              >
                {listItems.map((it, idx) => (
                  <li key={idx} value={it.num} className="space-y-1 pl-0.5">
                    <div>{renderInline(it.text)}</div>
                    {it.extraParagraphs.map((p, pIdx) => (
                      <div key={pIdx} className="text-[13.5px]" style={{ color: 'var(--text-secondary)' }}>
                        {renderInline(p)}
                      </div>
                    ))}
                    {it.subItems.length > 0 && (
                      <ul className="list-disc pl-5 space-y-1 mt-1.5 marker:text-[var(--text-muted)]">
                        {it.subItems.map((sub, subIdx) => (
                          <li key={subIdx}>{renderInline(sub)}</li>
                        ))}
                      </ul>
                    )}
                  </li>
                ))}
              </ol>,
            );
          } else {
            elements.push(
              <ul
                key={keyBase}
                className="list-disc pl-5 space-y-1.5 my-2 marker:text-[var(--text-muted)]"
              >
                {listItems.map((it, idx) => (
                  <li key={idx} className="space-y-1 pl-0.5">
                    <div>{renderInline(it.text)}</div>
                    {it.subItems.length > 0 && (
                      <ul className="list-disc pl-5 space-y-1 mt-1 marker:text-[var(--text-muted)]">
                        {it.subItems.map((sub, subIdx) => (
                          <li key={subIdx}>{renderInline(sub)}</li>
                        ))}
                      </ul>
                    )}
                  </li>
                ))}
              </ul>,
            );
          }
          listItems = [];
        };

        const peekNextNonEmpty = (fromIdx: number): string | null => {
          for (let j = fromIdx + 1; j < lines.length; j++) {
            const t = lines[j].trim();
            if (t !== '') return lines[j];
          }
          return null;
        };

        for (let idx = 0; idx < lines.length; idx++) {
          const rawLine = lines[idx];
          const line = rawLine.trimEnd();
          const trimmed = line.trim();
          const indent = countIndent(line);
          const key = `${i}-${idx}`;

          if (trimmed === '') {
            if (listItems.length > 0 && listItems[0].ordered) {
              const nextRaw = peekNextNonEmpty(idx);
              if (nextRaw) {
                const nextTrimmed = nextRaw.trim();
                const nextIndent = countIndent(nextRaw);
                if (
                  /^\d+\.\s+/.test(nextTrimmed) ||
                  (nextIndent >= 2 && /^[-*•]\s+/.test(nextTrimmed))
                ) {
                  continue;
                }
              }
            }
            flushList(`${key}-flush`);
            continue;
          }

          // Detect GFM Markdown table: header row + separator row
          if (
            trimmed.includes('|') &&
            idx + 1 < lines.length &&
            isTableSeparator(lines[idx + 1])
          ) {
            flushList(`${key}-tbl-flush`);
            const headers = parseTableRow(trimmed);
            const aligns = parseTableAlignments(lines[idx + 1]);
            const bodyRows: string[][] = [];
            idx += 2;
            while (idx < lines.length) {
              const rTrim = lines[idx].trim();
              if (rTrim === '' || !rTrim.includes('|')) {
                idx--;
                break;
              }
              bodyRows.push(parseTableRow(rTrim));
              idx++;
            }

            elements.push(
              <div
                key={`${key}-table`}
                className="my-3.5 rounded-[10px] overflow-hidden"
                style={{ boxShadow: 'inset 0 0 0 1px var(--border)' }}
              >
                <div className="overflow-x-auto">
                  <table className="w-full border-collapse text-[13.5px] leading-[1.55]">
                    <thead>
                      <tr style={{ background: 'var(--table-head-bg)' }}>
                        {headers.map((h, hIdx) => (
                          <th
                            key={hIdx}
                            className="font-semibold text-left border-b"
                            style={{
                              padding: '10px 14px',
                              borderColor: 'var(--border)',
                              color: 'var(--text-primary)',
                              textAlign: aligns[hIdx] || 'left',
                            }}
                          >
                            {renderInline(h)}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {bodyRows.map((row, rIdx) => (
                        <tr
                          key={rIdx}
                          className={rIdx > 0 ? 'border-t' : ''}
                          style={{ borderColor: 'var(--border)' }}
                        >
                          {headers.map((_, cIdx) => (
                            <td
                              key={cIdx}
                              style={{
                                padding: '10px 14px',
                                color: 'var(--text-primary)',
                                textAlign: aligns[cIdx] || 'left',
                              }}
                            >
                              {renderInline(row[cIdx] ?? '')}
                            </td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>,
            );
            continue;
          }

          const ulMatch = trimmed.match(/^[-*•]\s+(.*)$/);
          const olMatch = trimmed.match(/^(\d+)\.\s+(.*)$/);

          if (ulMatch) {
            if (listItems.length > 0 && listItems[0].ordered) {
              const nextRaw = peekNextNonEmpty(idx);
              const followedByOrdered = nextRaw ? /^\d+\.\s+/.test(nextRaw.trim()) : false;
              const followedByUl = nextRaw ? /^[-*•]\s+/.test(nextRaw.trim()) : false;
              if (indent >= 2 || followedByOrdered || followedByUl) {
                listItems[listItems.length - 1].subItems.push(ulMatch[1]);
                continue;
              }
              flushList(`${key}-f1`);
            } else if (listItems.length > 0 && !listItems[0].ordered && indent >= 2) {
              listItems[listItems.length - 1].subItems.push(ulMatch[1]);
              continue;
            }
            listItems.push({ ordered: false, text: ulMatch[1], subItems: [], extraParagraphs: [] });
            continue;
          }

          if (olMatch) {
            const num = Number.parseInt(olMatch[1], 10);
            if (listItems.length > 0 && !listItems[0].ordered) {
              flushList(`${key}-f2`);
            }
            listItems.push({ ordered: true, num, text: olMatch[2], subItems: [], extraParagraphs: [] });
            continue;
          }

          if (listItems.length > 0 && listItems[0].ordered && indent >= 2) {
            listItems[listItems.length - 1].extraParagraphs.push(trimmed);
            continue;
          }

          flushList(`${key}-f3`);

          if (/^-{3,}$|^\*{3,}$/.test(trimmed)) {
            elements.push(
              <hr key={key} className="my-4 border-0 border-t" style={{ borderColor: 'var(--border)' }} />,
            );
          } else if (trimmed.startsWith('#### ')) {
            elements.push(
              <h5 key={key} className="font-semibold text-[14px] mt-4 mb-1.5">
                {renderInline(trimmed.slice(5))}
              </h5>,
            );
          } else if (trimmed.startsWith('### ')) {
            elements.push(
              <h4 key={key} className="font-semibold text-[15px] mt-5 mb-2.5">
                {renderInline(trimmed.slice(4))}
              </h4>,
            );
          } else if (trimmed.startsWith('## ')) {
            elements.push(
              <h3 key={key} className="font-semibold text-[15.5px] mt-5 mb-2.5">
                {renderInline(trimmed.slice(3))}
              </h3>,
            );
          } else if (trimmed.startsWith('# ')) {
            elements.push(
              <h2 key={key} className="font-bold text-[17px] mt-6 mb-3">
                {renderInline(trimmed.slice(2))}
              </h2>,
            );
          } else if (trimmed.startsWith('> ')) {
            elements.push(
              <blockquote
                key={key}
                className="pl-3.5 py-1 my-2 text-[13.5px]"
                style={{
                  borderLeft: '3px solid var(--border-strong)',
                  color: 'var(--text-secondary)',
                }}
              >
                {renderInline(trimmed.slice(2))}
              </blockquote>,
            );
          } else {
            elements.push(
              <p key={key} className="my-1 whitespace-pre-wrap">
                {renderInline(line)}
              </p>,
            );
          }
        }

        flushList(`${i}-end`);
        return <React.Fragment key={i}>{elements}</React.Fragment>;
      })}
    </div>
  );
};
