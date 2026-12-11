import React from 'react';
import { ClipboardList, MessageSquareQuote, Timer } from 'lucide-react';

export type SlashCommandId = 'goal' | 'plan' | 'grill-me';

export interface SlashCommandDef {
  id: SlashCommandId;
  name: string;
  description: string;
  activeLabel: string;
  readOnly: boolean;
  keywords: string[];
  Icon: React.ComponentType<{ size?: number; strokeWidth?: number; className?: string; style?: React.CSSProperties }>;
}

export interface SlashToken {
  start: number;
  end: number;
  query: string;
}

export const SLASH_COMMANDS: SlashCommandDef[] = [
  {
    id: 'goal',
    name: 'goal',
    description: '持续推进直到指定目标彻底完成并自测闭环',
    activeLabel: '目标闭环模式 · 持续推进直到完成',
    readOnly: false,
    keywords: ['goal', 'finish', 'complete', '目标', '闭环', '完成'],
    Icon: Timer,
  },
  {
    id: 'plan',
    name: 'plan',
    description: '先深度调研并输出实施计划，确认后再改代码',
    activeLabel: '先规划模式 · 本轮只读调研与出方案',
    readOnly: true,
    keywords: ['plan', 'design', 'spec', '规划', '方案', '计划'],
    Icon: ClipboardList,
  },
  {
    id: 'grill-me',
    name: 'grill-me',
    description: '先反向追问关键决策与边界，对齐后再动手',
    activeLabel: '追问对齐模式 · 先提问澄清再动手',
    readOnly: true,
    keywords: ['grill', 'grill-me', 'interview', 'ask', 'align', '追问', '对齐', '访谈'],
    Icon: MessageSquareQuote,
  },
];

/**
 * Detects an active `/query` slash command token at the very start of the composer
 * while the cursor is still inside the command name (before the first space/newline).
 */
export function detectSlashAtCursor(text: string, cursorPos: number): SlashToken | null {
  if (cursorPos < 0 || cursorPos > text.length) return null;
  const before = text.slice(0, cursorPos);
  const m = before.match(/^(\s*)\/([^\s]*)$/);
  if (!m) return null;
  const start = m[1].length;
  return {
    start,
    end: cursorPos,
    query: m[2] || '',
  };
}

export function filterSlashCommands(query: string): SlashCommandDef[] {
  const q = query.trim().toLowerCase();
  if (!q) return SLASH_COMMANDS;
  return SLASH_COMMANDS.filter(
    (cmd) =>
      cmd.id.includes(q) ||
      cmd.description.toLowerCase().includes(q) ||
      cmd.keywords.some((k) => k.toLowerCase().includes(q)),
  );
}

/**
 * Parses a committed leading slash command (e.g. "/plan 重构鉴权" or "/grill-me").
 */
export function parseLeadingSlashCommand(
  text: string,
): { command: SlashCommandDef; body: string; prefixLen: number } | null {
  const m = text.match(/^(\s*)\/([A-Za-z0-9-]+)(?:([ \t\r\n]+)([\s\S]*))?$/);
  if (!m) return null;
  const id = m[2].toLowerCase();
  const cmd = SLASH_COMMANDS.find((c) => c.id === id);
  if (!cmd) return null;
  const hasSeparator = Boolean(m[3]);
  // When user is still typing exact "/plan" without space, treat as committed only for bubble display or when space exists.
  const prefixLen = m[1].length + 1 + m[2].length + (hasSeparator ? m[3].length : 0);
  return {
    command: cmd,
    body: m[4] || '',
    prefixLen,
  };
}
