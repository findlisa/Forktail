import React from 'react';
import { openInExternalBrowser } from '../browserUrl';

const BARE_URL_RE = /https?:\/\/[^\s<>"'`]+/g;
const TRAILING_PUNCT = new Set(Array.from('.,;:!?，。；：！？、'));
const CLOSERS: Record<string, string> = {
  ')': '(',
  ']': '[',
  '}': '{',
  '）': '（',
  '】': '【',
  '》': '《',
};

/** Splits trailing sentence punctuation off a bare URL (balanced parens are preserved). */
export function trimBareUrl(raw: string): { url: string; trailing: string } {
  let end = raw.length;
  while (end > 0) {
    const ch = raw[end - 1];
    if (TRAILING_PUNCT.has(ch)) {
      end -= 1;
      continue;
    }
    const opener = CLOSERS[ch];
    if (opener) {
      const head = raw.slice(0, end);
      const opens = head.split(opener).length - 1;
      const closes = head.split(ch).length - 1;
      if (closes > opens) {
        end -= 1;
        continue;
      }
    }
    break;
  }
  return { url: raw.slice(0, end), trailing: raw.slice(end) };
}

export interface TextSegment {
  kind: 'text' | 'url';
  value: string;
}

/** Splits plain text into renderable text/URL segments. */
export function splitBareUrls(text: string): TextSegment[] {
  const segments: TextSegment[] = [];
  let last = 0;
  BARE_URL_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = BARE_URL_RE.exec(text)) !== null) {
    const { url, trailing } = trimBareUrl(match[0]);
    if (url.length <= 'https://'.length) continue;
    if (match.index > last) {
      segments.push({ kind: 'text', value: text.slice(last, match.index) });
    }
    segments.push({ kind: 'url', value: url });
    if (trailing) segments.push({ kind: 'text', value: trailing });
    last = match.index + match[0].length;
  }
  if (last < text.length) {
    segments.push({ kind: 'text', value: text.slice(last) });
  }
  return segments;
}

interface SmartLinkProps {
  href: string;
  children: React.ReactNode;
  className?: string;
  title?: string;
}

/**
 * Anchor that opens web links in the system browser while preserving normal behavior
 * for non-web links and modifier-key clicks.
 */
export const SmartLink: React.FC<SmartLinkProps> = ({
  href,
  children,
  className = 'underline decoration-1 underline-offset-2 hover:opacity-80 break-all',
  title,
}) => {
  return (
    <a
      href={href}
      target="_blank"
      rel="noreferrer noopener"
      title={title ?? href}
      className={className}
      style={{ color: 'var(--accent)' }}
      onClick={(event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        if (!/^https?:\/\//i.test(href)) return;
        event.preventDefault();
        openInExternalBrowser(href);
      }}
    >
      {children}
    </a>
  );
};

/** Renders plain text while turning bare http(s) URLs into system-browser links. */
export const LinkifiedText: React.FC<{ text: string }> = ({ text }) => {
  const segments = splitBareUrls(text);
  return (
    <>
      {segments.map((segment, idx) =>
        segment.kind === 'url' ? (
          <SmartLink key={idx} href={segment.value}>
            {segment.value}
          </SmartLink>
        ) : (
          <React.Fragment key={idx}>{segment.value}</React.Fragment>
        ),
      )}
    </>
  );
};
