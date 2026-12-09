import React, { useState } from 'react';
import { Check, Copy } from 'lucide-react';

interface Block {
  type: 'code' | 'text';
  lang?: string;
  content: string;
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
        let listItems: { ordered: boolean; text: string }[] = [];

        const flushList = (keyBase: string) => {
          if (listItems.length === 0) return;
          const ordered = listItems[0].ordered;
          const Tag = ordered ? 'ol' : 'ul';
          elements.push(
            <Tag
              key={keyBase}
              className={`${ordered ? 'list-decimal' : 'list-disc'} pl-5 space-y-1 my-1`}
            >
              {listItems.map((it, idx) => (
                <li key={idx}>{renderInline(it.text)}</li>
              ))}
            </Tag>,
          );
          listItems = [];
        };

        lines.forEach((rawLine, idx) => {
          const line = rawLine.trimEnd();
          const trimmed = line.trim();
          const key = `${i}-${idx}`;

          if (trimmed === '') {
            flushList(`${key}-flush`);
            return;
          }

          const ulMatch = trimmed.match(/^[-*•]\s+(.*)$/);
          const olMatch = trimmed.match(/^\d+\.\s+(.*)$/);
          if (ulMatch) {
            if (listItems.length > 0 && listItems[0].ordered) flushList(`${key}-f1`);
            listItems.push({ ordered: false, text: ulMatch[1] });
            return;
          }
          if (olMatch) {
            if (listItems.length > 0 && !listItems[0].ordered) flushList(`${key}-f2`);
            listItems.push({ ordered: true, text: olMatch[1] });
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
