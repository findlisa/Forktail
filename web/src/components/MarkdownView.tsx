import React, { useState } from 'react';
import { Check, Copy } from 'lucide-react';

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
  const regex = /```([a-zA-Z0-9_+-]*)\n?([\s\S]*?)```/g;
  let lastIndex = 0;
  let match: RegExpExecArray | null;

  while ((match = regex.exec(src)) !== null) {
    if (match.index > lastIndex) {
      blocks.push({ type: 'text', content: src.slice(lastIndex, match.index) });
    }
    blocks.push({
      type: 'code',
      lang: match[1] || 'text',
      content: match[2].replace(/\n$/, ''),
    });
    lastIndex = regex.lastIndex;
  }

  if (lastIndex < src.length) {
    blocks.push({ type: 'text', content: src.slice(lastIndex) });
  }
  return blocks;
}

function renderInline(text: string): React.ReactNode[] {
  const nodes: React.ReactNode[] = [];
  const tokenRe = /(`[^`]+`|\*\*[^*]+\*\*|\*[^*]+\*)/g;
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
          className="px-1.5 py-0.5 rounded text-[12px] font-mono"
          style={{ background: 'var(--code-bg)', border: '1px solid var(--border)' }}
        >
          {tok.slice(1, -1)}
        </code>,
      );
    } else if (tok.startsWith('**') && tok.endsWith('**')) {
      nodes.push(
        <strong key={key++} className="font-semibold">
          {tok.slice(2, -2)}
        </strong>,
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

function CodeBlock({ lang, content }: { lang: string; content: string }) {
  const [copied, setCopied] = useState(false);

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
      className="my-2 rounded-lg overflow-hidden"
      style={{ background: 'var(--code-bg)', border: '1px solid var(--border)' }}
    >
      <div
        className="flex items-center justify-between px-3 py-1 text-[11px]"
        style={{ borderBottom: '1px solid var(--border)', color: 'var(--text-muted)' }}
      >
        <span className="font-mono uppercase tracking-wide">{lang}</span>
        <button
          type="button"
          onClick={handleCopy}
          className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded hover:opacity-80 cursor-pointer"
          style={{ color: 'var(--text-secondary)' }}
        >
          {copied ? <Check size={12} /> : <Copy size={12} />}
          <span>{copied ? '已复制' : '复制'}</span>
        </button>
      </div>
      <pre className="p-3 m-0 overflow-x-auto text-[12.5px] leading-[1.55] font-mono">
        <code>{content}</code>
      </pre>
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

export const MarkdownView: React.FC<{ content: string }> = ({ content }) => {
  const blocks = splitCodeBlocks(content);

  return (
    <div className="space-y-2 break-words text-[13.5px] leading-[1.6]">
      {blocks.map((blk, i) => {
        if (blk.type === 'code') {
          return <CodeBlock key={i} lang={blk.lang || 'text'} content={blk.content} />;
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
              <ol key={keyBase} start={startNum} className="list-decimal pl-5 space-y-1.5 my-1.5">
                {listItems.map((it, idx) => (
                  <li key={idx} value={it.num} className="space-y-1">
                    <div>{renderInline(it.text)}</div>
                    {it.extraParagraphs.map((p, pIdx) => (
                      <div key={pIdx} className="text-[13px]" style={{ color: 'var(--text-secondary)' }}>
                        {renderInline(p)}
                      </div>
                    ))}
                    {it.subItems.length > 0 && (
                      <ul className="list-disc pl-5 space-y-0.5 mt-1">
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
              <ul key={keyBase} className="list-disc pl-5 space-y-1 my-1.5">
                {listItems.map((it, idx) => (
                  <li key={idx} className="space-y-1">
                    <div>{renderInline(it.text)}</div>
                    {it.subItems.length > 0 && (
                      <ul className="list-disc pl-5 space-y-0.5 mt-1">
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

        // Helper: look ahead past blank lines to see if the next non-empty line continues
        // an ordered list (e.g. "2. ..." or an indented sublist item).
        const peekNextNonEmpty = (fromIdx: number): string | null => {
          for (let j = fromIdx + 1; j < lines.length; j++) {
            const t = lines[j].trim();
            if (t !== '') return lines[j];
          }
          return null;
        };

        lines.forEach((rawLine, idx) => {
          const line = rawLine.trimEnd();
          const trimmed = line.trim();
          const indent = countIndent(line);
          const key = `${i}-${idx}`;

          if (trimmed === '') {
            // Keep an active ordered list open across a single blank line if the next item
            // is a sequential ordered item or an indented sublist belonging to this list.
            if (listItems.length > 0 && listItems[0].ordered) {
              const nextRaw = peekNextNonEmpty(idx);
              if (nextRaw) {
                const nextTrimmed = nextRaw.trim();
                const nextIndent = countIndent(nextRaw);
                if (
                  /^\d+\.\s+/.test(nextTrimmed) ||
                  (nextIndent >= 2 && /^[-*•]\s+/.test(nextTrimmed))
                ) {
                  return;
                }
              }
            }
            flushList(`${key}-flush`);
            return;
          }

          const ulMatch = trimmed.match(/^[-*•]\s+(.*)$/);
          const olMatch = trimmed.match(/^(\d+)\.\s+(.*)$/);

          if (ulMatch) {
            // If currently inside an ordered list, nest unordered bullets under the active
            // ordered item (handles both indented "   - sub" and unindented "- sub" between 1. and 2.)
            // so ordered list numbering never resets back to 1.!
            if (listItems.length > 0 && listItems[0].ordered) {
              const nextRaw = peekNextNonEmpty(idx);
              const followedByOrdered = nextRaw ? /^\d+\.\s+/.test(nextRaw.trim()) : false;
              const followedByUl = nextRaw ? /^[-*•]\s+/.test(nextRaw.trim()) : false;
              if (indent >= 2 || followedByOrdered || followedByUl) {
                listItems[listItems.length - 1].subItems.push(ulMatch[1]);
                return;
              }
              flushList(`${key}-f1`);
            } else if (listItems.length > 0 && !listItems[0].ordered && indent >= 2) {
              listItems[listItems.length - 1].subItems.push(ulMatch[1]);
              return;
            }
            listItems.push({ ordered: false, text: ulMatch[1], subItems: [], extraParagraphs: [] });
            return;
          }

          if (olMatch) {
            const num = Number.parseInt(olMatch[1], 10);
            if (listItems.length > 0 && !listItems[0].ordered) {
              flushList(`${key}-f2`);
            }
            listItems.push({ ordered: true, num, text: olMatch[2], subItems: [], extraParagraphs: [] });
            return;
          }

          // Indented continuation paragraph inside an ordered list item
          if (listItems.length > 0 && listItems[0].ordered && indent >= 2) {
            listItems[listItems.length - 1].extraParagraphs.push(trimmed);
            return;
          }

          flushList(`${key}-f3`);

          if (trimmed.startsWith('### ')) {
            elements.push(
              <h4 key={key} className="font-semibold text-[14px] mt-2.5 mb-1">
                {renderInline(trimmed.slice(4))}
              </h4>,
            );
          } else if (trimmed.startsWith('## ')) {
            elements.push(
              <h3 key={key} className="font-semibold text-[15px] mt-3 mb-1">
                {renderInline(trimmed.slice(3))}
              </h3>,
            );
          } else if (trimmed.startsWith('# ')) {
            elements.push(
              <h2 key={key} className="font-bold text-[16px] mt-3 mb-1">
                {renderInline(trimmed.slice(2))}
              </h2>,
            );
          } else if (trimmed.startsWith('> ')) {
            elements.push(
              <blockquote
                key={key}
                className="pl-3 py-0.5 my-1 text-[13px]"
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
              <p key={key} className="my-0.5 whitespace-pre-wrap">
                {renderInline(line)}
              </p>,
            );
          }
        });

        flushList(`${i}-end`);
        return <React.Fragment key={i}>{elements}</React.Fragment>;
      })}
    </div>
  );
};
