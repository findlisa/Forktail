import React from 'react';
import type { WorkspaceFileEntry } from '../types';

export interface MentionToken {
  start: number;
  end: number;
  query: string;
}

export type MentionCategory = 'all' | 'code' | 'doc';

const DOC_EXTS = new Set([
  '.md',
  '.mdx',
  '.txt',
  '.json',
  '.yaml',
  '.yml',
  '.toml',
  '.ini',
  '.env',
  '.xml',
  '.csv',
  '.lock',
  '.config',
  '.conf',
  '.gitignore',
  '.dockerignore',
]);

/**
 * Detects an active `@query` mention token right before cursorPos.
 * Works immediately after Chinese/punctuation characters (e.g. "帮我看下@serv")
 * and only skips email-like tokens preceded by ASCII identifier characters [A-Za-z0-9._-].
 */
export function detectMentionAtCursor(text: string, cursorPos: number): MentionToken | null {
  if (cursorPos < 0 || cursorPos > text.length) return null;
  const before = text.slice(0, cursorPos);
  const atIdx = before.lastIndexOf('@');
  if (atIdx < 0) return null;
  if (atIdx > 0 && /[A-Za-z0-9._-]/.test(before[atIdx - 1])) return null;
  const query = before.slice(atIdx + 1);
  if (/\s/.test(query)) return null;
  return { start: atIdx, end: cursorPos, query };
}

export function classifyWorkspaceFile(entry: WorkspaceFileEntry): 'code' | 'doc' {
  const ext = (entry.ext || '').toLowerCase();
  const name = (entry.name || '').toLowerCase();
  if (
    DOC_EXTS.has(ext) ||
    name === 'dockerfile' ||
    name === 'makefile' ||
    name.startsWith('.env') ||
    name.endsWith('.config.js') ||
    name.endsWith('.config.ts') ||
    name.endsWith('.config.mjs')
  ) {
    return 'doc';
  }
  return 'code';
}

export function filterMentionFiles(
  files: WorkspaceFileEntry[],
  category: MentionCategory,
): WorkspaceFileEntry[] {
  if (category === 'all') return files;
  return files.filter((f) => classifyWorkspaceFile(f) === category);
}

export function renderHighlightedMatch(text: string, query: string): React.ReactNode {
  const q = query.trim();
  if (!q) return text;
  const lower = text.toLowerCase();
  const idx = lower.indexOf(q.toLowerCase());
  if (idx < 0) return text;
  return React.createElement(
    React.Fragment,
    null,
    text.slice(0, idx),
    React.createElement(
      'mark',
      {
        style: {
          background: 'var(--accent-soft)',
          color: 'var(--accent)',
          borderRadius: '3px',
          padding: '0 2px',
          fontWeight: 600,
        },
      },
      text.slice(idx, idx + q.length),
    ),
    text.slice(idx + q.length),
  );
}
