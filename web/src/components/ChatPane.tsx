import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  ArrowUpRight,
  BookOpen,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  CornerDownRight,
  Eye,
  FileCode2,
  FileText,
  GitBranch,
  Globe,
  Image as ImageIcon,
  Lightbulb,
  Loader2,
  Minimize2,
  PenLine,
  Search,
  ShieldCheck,
  SquareTerminal,
  Terminal as TermIcon,
  Undo2,
  Wrench,
  X,
  Zap,
} from 'lucide-react';
import type {
  AdapterStatus,
  AttachmentItem,
  ChatMessage,
  FileChange,
  LiveProgress,
  MessageAction,
  MessageUsage,
  Session,
  Step,
  TimelineStyle,
} from '../types';
import { MarkdownView } from './MarkdownView';
import { LinkifiedText } from './LinkText';
import { ModelIcon } from './ModelIcon';
import { parseLeadingSlashCommand } from './slashCommands';

interface ChatPaneProps {
  timelineStyle?: TimelineStyle;
  session: Session;
  adapter?: AdapterStatus;
  messages: ChatMessage[];
  diffFiles: FileChange[];
  streamingMessageId?: string | null;
  liveProgress?: LiveProgress | null;
  leadDisplayName?: string;
  leadAvatar?: string;
  userAvatar?: string;
  workerAvatar?: string;
  onActionClick?: (session: Session, message: ChatMessage, action: MessageAction) => Promise<void> | void;
  onRecallMessage?: (session: Session, message: ChatMessage, laterTurnsCount: number) => Promise<void> | void;
  recallingMessageId?: string | null;
  onOpenFile: (relPath: string, sourceWorktreeId?: string) => void;
  onOpenDiff: (initialFile?: string) => void;
  onScrolledUpChange?: (scrolledUp: boolean) => void;
  scrollToBottomSignal?: number;
}

function formatElapsedSeconds(totalSec: number): string {
  const s = Math.max(0, Math.floor(totalSec));
  if (s < 60) return `${s}s`;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const rem = s % 60;
  if (h > 0) return `${h}h ${m}m ${rem}s`;
  return `${m}m ${rem}s`;
}

// Deduplicate historical or streaming tool_progress heartbeat steps (e.g. call_xxx-heartbeat-1..8
// or repeated bare "Skill running" cards saved in legacy DB rows).
function deduplicateVisibleSteps(rawSteps: Step[]): Step[] {
  const out: Step[] = [];
  const byId = new Map<string, number>();

  for (const raw of rawSteps) {
    if (!raw || raw.id === 'usage') continue;
    const rawId = (raw.id || '').trim();
    const isHeartbeatId = /-heartbeat-\d+$/.test(rawId);
    const baseId = rawId.replace(/-heartbeat-\d+$/, '');
    const nameLower = (raw.name || '').trim().toLowerCase();
    const isBareRunning =
      raw.status === 'running' &&
      !(raw.input && raw.input.trim()) &&
      !(raw.output && raw.output.trim());

    // 1. Merge by normalized baseId if already seen.
    if (baseId && byId.has(baseId)) {
      const idx = byId.get(baseId)!;
      const cur = out[idx];
      const nextElapsed = Math.max(cur.elapsedSeconds || 0, raw.elapsedSeconds || 0);
      out[idx] = {
        ...cur,
        textOffset: cur.textOffset ?? raw.textOffset,
        name: cur.name || raw.name,
        input: cur.input || raw.input,
        output: cur.output || raw.output,
        status: isHeartbeatId ? cur.status : raw.status || cur.status,
        elapsedSeconds: nextElapsed > 0 ? nextElapsed : undefined,
        heartbeat: isHeartbeatId ? Boolean(raw.heartbeat || cur.heartbeat) : raw.heartbeat,
      };
      continue;
    }

    // 2. Drop legacy heartbeat / bare running duplicates when a matching step with the same tool name already exists.
    if (isHeartbeatId || (isBareRunning && raw.textOffset == null)) {
      let matchIdx = -1;
      if (nameLower) {
        for (let i = out.length - 1; i >= 0; i--) {
          if ((out[i].name || '').trim().toLowerCase() === nameLower) {
            matchIdx = i;
            break;
          }
        }
      }
      if (matchIdx >= 0) {
        const cur = out[matchIdx];
        const nextElapsed = Math.max(cur.elapsedSeconds || 0, raw.elapsedSeconds || 0);
        out[matchIdx] = {
          ...cur,
          elapsedSeconds: nextElapsed > 0 ? nextElapsed : undefined,
          heartbeat: cur.status === 'running' ? Boolean(raw.heartbeat || cur.heartbeat) : false,
        };
        continue;
      }
    }

    const normalized: Step = {
      ...raw,
      id: baseId || rawId,
    };
    if (normalized.id) {
      byId.set(normalized.id, out.length);
    }
    out.push(normalized);
  }
  return out;
}

// Hide legacy raw {"type":"tool_progress",...} JSON heartbeat lines saved in older DB messages.
function sanitizeLegacyStreamNoise(content: string): string {
  if (!content || !content.includes('tool_progress')) return content;
  const lines = content.replace(/\r\n/g, '\n').split('\n');
  const filtered = lines.filter((line) => {
    const t = line.trim();
    if (!t.startsWith('{') || !t.endsWith('}')) return true;
    return !/^\{\s*"type"\s*:\s*"tool_progress"\b/.test(t);
  });
  return filtered.join('\n').replace(/\n{3,}/g, '\n\n').trim();
}

function decodeHtmlUnicodeEscapes(raw: string): string {
  if (!raw) return '';
  return raw
    .replace(/\\u003e/gi, '>')
    .replace(/\\u003c/gi, '<')
    .replace(/\\u0026/gi, '&')
    .replace(/\\u003d/gi, '=');
}

function unescapeJSONStringFragment(raw: string): string {
  const out = raw.replace(/\\(u[0-9a-fA-F]{4}|["\\/bfnrt])/g, (_m, seq: string) => {
    switch (seq) {
      case '"':
        return '"';
      case '\\':
        return '\\';
      case '/':
        return '/';
      case 'b':
        return '\b';
      case 'f':
        return '\f';
      case 'n':
        return '\n';
      case 'r':
        return '\r';
      case 't':
        return '\t';
      default:
        if (seq.startsWith('u') && seq.length === 5) {
          const code = Number.parseInt(seq.slice(1), 16);
          if (!Number.isNaN(code)) return String.fromCharCode(code);
        }
        return seq;
    }
  });
  return decodeHtmlUnicodeEscapes(out);
}

function parseStepInputObject(raw?: string): Record<string, any> | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed.startsWith('{')) return null;
  try {
    const parsed = JSON.parse(trimmed);
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, any>;
    }
  } catch {
    // Fallback for truncated JSON strings (e.g. >1000 chars trimmed with "...")
    const obj: Record<string, string> = {};
    const keys = [
      'command',
      'description',
      'file_path',
      'path',
      'target_file',
      'notebook_path',
      'filename',
      'pattern',
      'glob',
      'type',
      'query',
    ];
    for (const key of keys) {
      const re = new RegExp(`"${key}"\\s*:\\s*"((?:[^"\\\\]|\\\\.)*)(?:"|$)`);
      const m = trimmed.match(re);
      if (m && m[1] !== undefined) {
        obj[key] = unescapeJSONStringFragment(m[1]);
      }
    }
    if (Object.keys(obj).length > 0) {
      return obj;
    }
  }
  return null;
}

interface FormattedStepInput {
  subtitle?: string;
  command?: string;
  filePath?: string;
  pattern?: string;
  meta?: string;
  raw?: string;
}

function formatStepInput(st: Step): FormattedStepInput | null {
  if (!st.input || !st.input.trim()) return null;
  const nameLower = (st.name || '').trim().toLowerCase();
  const obj = parseStepInputObject(st.input);

  // 1. Bash / PowerShell / shell commands
  if (nameLower === 'bash' || nameLower === 'powershell' || nameLower === 'run' || st.kind === 'command') {
    if (obj && typeof obj.command === 'string') {
      return {
        subtitle: typeof obj.description === 'string' && obj.description.trim()
          ? decodeHtmlUnicodeEscapes(obj.description.trim())
          : undefined,
        command: decodeHtmlUnicodeEscapes(obj.command),
      };
    }
    return { command: decodeHtmlUnicodeEscapes(st.input.trim()) };
  }

  // 2. File tools: Read / Edit / MultiEdit / Write / NotebookEdit / FileChange
  if (
    nameLower === 'read' ||
    nameLower === 'edit' ||
    nameLower === 'multiedit' ||
    nameLower === 'write' ||
    nameLower === 'notebookedit' ||
    nameLower === 'filechange' ||
    nameLower === 'read_file' ||
    nameLower === 'edit_file' ||
    nameLower === 'write_file'
  ) {
    if (obj) {
      const fp = obj.file_path || obj.path || obj.target_file || obj.notebook_path || obj.filename;
      if (typeof fp === 'string' && fp.trim()) {
        const metaParts: string[] = [];
        if (typeof obj.offset === 'number' && obj.offset > 0) metaParts.push(`L${obj.offset}`);
        if (typeof obj.limit === 'number' && obj.limit > 0) metaParts.push(`${obj.limit} 行`);
        if (obj.replace_all === true) metaParts.push('replace_all');
        return {
          filePath: decodeHtmlUnicodeEscapes(fp.trim()),
          meta: metaParts.length > 0 ? metaParts.join(' · ') : undefined,
        };
      }
    }
  }

  // 3. Search tools: Grep / Glob
  if (nameLower === 'grep' || nameLower === 'glob') {
    if (obj) {
      const pattern = obj.pattern || obj.query;
      if (typeof pattern === 'string' && pattern.trim()) {
        const metaParts: string[] = [];
        if (typeof obj.path === 'string' && obj.path.trim()) metaParts.push(`in ${obj.path.trim()}`);
        if (typeof obj.glob === 'string' && obj.glob.trim()) metaParts.push(`glob: ${obj.glob.trim()}`);
        if (typeof obj.type === 'string' && obj.type.trim()) metaParts.push(`type: ${obj.type.trim()}`);
        return {
          pattern: decodeHtmlUnicodeEscapes(pattern.trim()),
          meta: metaParts.length > 0 ? metaParts.join(' · ') : undefined,
        };
      }
    }
  }

  // 4. Generic clean fallback (never expose raw \u003e)
  if (obj) {
    const primary = obj.description || obj.subject || obj.query || obj.url || obj.path || obj.file_path;
    if (typeof primary === 'string' && primary.trim()) {
      return { raw: decodeHtmlUnicodeEscapes(primary.trim()) };
    }
  }
  return { raw: decodeHtmlUnicodeEscapes(st.input) };
}

type SemanticStepKind = 'compact' | 'thought' | 'read' | 'web_search' | 'search' | 'edit' | 'command' | 'worker' | 'tool';

function classifyStepKind(st: Step, formatted: FormattedStepInput | null): SemanticStepKind {
  const nameLower = (st.name || '').trim().toLowerCase();
  const kindLower = (st.kind || '').trim().toLowerCase();
  if (kindLower === 'compact' || nameLower === 'compact' || nameLower === 'context_compaction') {
    return 'compact';
  }
  if (kindLower === 'thought' || nameLower === 'thinking' || nameLower === 'reasoning' || nameLower === 'thought') {
    return 'thought';
  }
  const cmd = formatted?.command || '';
  if (
    /\b(?:marc|cove)(?:\.exe)?["\x27]?\s+worker\s+(?:spawn|start)\b/i.test(cmd) ||
    nameLower.includes('spawn_worker') ||
    nameLower === 'subagent' ||
    nameLower === 'agent' ||
    nameLower === 'task'
  ) {
    return 'worker';
  }
  if (
    nameLower === 'web_search' ||
    nameLower === 'websearch' ||
    nameLower === 'search_web' ||
    nameLower === 'webfetch' ||
    nameLower === 'web_fetch' ||
    nameLower === 'fetch_url' ||
    nameLower === 'google_search'
  ) {
    return 'web_search';
  }
  if (
    nameLower === 'read' ||
    nameLower === 'read_file' ||
    nameLower === 'view_file' ||
    nameLower === 'list_dir' ||
    nameLower === 'ls'
  ) {
    return 'read';
  }
  if (
    nameLower === 'grep' ||
    nameLower === 'glob' ||
    nameLower === 'find' ||
    nameLower === 'search' ||
    nameLower === 'ripgrep'
  ) {
    return 'search';
  }
  if (
    nameLower === 'edit' ||
    nameLower === 'multiedit' ||
    nameLower === 'write' ||
    nameLower === 'notebookedit' ||
    nameLower === 'filechange' ||
    nameLower === 'edit_file' ||
    nameLower === 'write_file' ||
    nameLower === 'apply_patch'
  ) {
    return 'edit';
  }
  if (
    kindLower === 'command' ||
    nameLower === 'bash' ||
    nameLower === 'powershell' ||
    nameLower === 'run' ||
    nameLower === 'terminal' ||
    nameLower === 'exec'
  ) {
    return 'command';
  }
  return 'tool';
}

function extractWorkerSpawnLabel(cmd?: string, fallback?: string): string {
  if (cmd) {
    const m = cmd.match(/--name\s+(?:"([^"]+)"|'([^']+)'|(\S+))/i);
    const found = m?.[1] || m?.[2] || m?.[3];
    if (found) return found;
  }
  return fallback || '子 Worker';
}

const ACTION_ICON_PRIORITY: Record<SemanticStepKind, number> = {
  edit: 1,
  worker: 2,
  command: 3,
  read: 4,
  web_search: 5,
  search: 6,
  tool: 7,
  thought: 8,
  compact: 9,
};

function actionVerbLabel(kind: SemanticStepKind, live: boolean): string {
  if (live) {
    switch (kind) {
      case 'edit':
        return '正在编辑文件';
      case 'worker':
        return '正在运行子 Worker';
      case 'command':
        return '正在运行命令';
      case 'read':
        return '正在读取文件';
      case 'web_search':
        return '正在搜索网页';
      case 'search':
        return '正在检索代码';
      case 'thought':
        return '正在思考';
      case 'compact':
        return '正在压缩上下文';
      default:
        return '正在执行工具';
    }
  }
  switch (kind) {
    case 'edit':
      return '编辑了文件';
    case 'worker':
      return '派发了子 Worker';
    case 'command':
      return '运行了命令';
    case 'read':
      return '已读取文件';
    case 'web_search':
      return '已搜索网页';
    case 'search':
      return '检索了代码';
    case 'thought':
      return '已思考';
    case 'compact':
      return '上下文已自动压缩';
    default:
      return '调用了工具';
  }
}

interface ActionGroupMeta {
  label: string;
  dominantKind: SemanticStepKind;
  hasError: boolean;
  hasRunning: boolean;
  activeStep: Step | null;
}

const shortAction: Record<SemanticStepKind, string> = {
  read: '读取', edit: '编辑', search: '检索', web_search: '搜索网页',
  command: '运行', worker: '派发', thought: '思考', tool: '调用工具', compact: '压缩',
};

function summarizeActionGroup(steps: Step[], isLiveGroup: boolean, style: TimelineStyle): ActionGroupMeta {
  const counts = new Map<SemanticStepKind, number>();
  const runningKinds = new Set<SemanticStepKind>();
  let dominantKind: SemanticStepKind = 'tool';
  let bestPriority = 999;
  let hasError = false;
  let hasCommandError = false;
  let hasRunning = false;
  let activeStep: Step | null = null;

  for (const st of steps) {
    const k = classifyStepKind(st, formatStepInput(st));
    counts.set(k, (counts.get(k) ?? 0) + 1);
    const p = ACTION_ICON_PRIORITY[k] ?? 99;
    if (p < bestPriority) {
      bestPriority = p;
      dominantKind = k;
    }
    if (st.status === 'error') {
      hasError = true;
      if (k === 'command') hasCommandError = true;
    }
    if (st.status === 'running') {
      hasRunning = true;
      runningKinds.add(k);
      activeStep = st;
    }
  }

  // Prefer concrete actions over thinking when both occur in a group.
  const seenKinds = [...counts.keys()];
  const nonThoughtKinds = seenKinds.filter((k) => k !== 'thought');
  const displayKinds = nonThoughtKinds.length > 0 ? nonThoughtKinds : seenKinds;

  let phrases: string[];
  if (isLiveGroup && hasRunning && !hasError) {
    phrases = [...runningKinds].map((k) => actionVerbLabel(k, true));
  } else {
    phrases = displayKinds.map((k) => {
      if (k === 'command' && hasCommandError) {
        return '命令执行失败';
      }
      if (style === 'compact') return shortAction[k];
      if (style === 'counts') return shortAction[k] + ' ' + counts.get(k) + ' 次';
      return actionVerbLabel(k, false);
    });
    if (hasError && !hasCommandError) {
      phrases.push('执行出错');
    }
  }

  return {
    label: phrases.length > 0 ? phrases.join(' · ') : `执行了 ${steps.length} 个步骤`,
    dominantKind,
    hasError,
    hasRunning,
    activeStep,
  };
}

function renderActionGroupIcon(kind: SemanticStepKind, hasError: boolean): React.ReactNode {
  const iconProps = { size: 15, strokeWidth: 1.65, className: 'shrink-0' };
  if (hasError) {
    return <AlertCircle {...iconProps} style={{ color: 'var(--status-err)' }} />;
  }
  switch (kind) {
    case 'edit':
      return <PenLine {...iconProps} />;
    case 'worker':
      return <GitBranch {...iconProps} />;
    case 'command':
      return <SquareTerminal {...iconProps} />;
    case 'read':
      return <BookOpen {...iconProps} />;
    case 'web_search':
      return <Globe {...iconProps} />;
    case 'search':
      return <Search {...iconProps} />;
    case 'thought':
      return <Lightbulb {...iconProps} />;
    case 'compact':
      return <Minimize2 {...iconProps} />;
    default:
      return <Wrench {...iconProps} />;
  }
}

function formatLiveStepHint(st: Step): string {
  const formatted = formatStepInput(st);
  const k = classifyStepKind(st, formatted);
  if (k === 'read' && formatted?.filePath) return `读取 ${formatted.filePath}`;
  if (k === 'edit' && formatted?.filePath) return `编辑 ${formatted.filePath}`;
  if (k === 'worker') return `派发子 Worker ${extractWorkerSpawnLabel(formatted?.command, formatted?.subtitle || st.name)}`;
  if (k === 'command') {
    const cmd = (formatted?.command || formatted?.raw || st.name || '').replace(/\s+/g, ' ').trim();
    return cmd ? `$ ${cmd}` : '正在执行命令…';
  }
  if (k === 'web_search' || k === 'search') {
    const q = formatted?.pattern || formatted?.raw || st.name;
    return `搜索 ${q}`;
  }
  if (k === 'thought') return '思考中…';
  return formatted?.subtitle || formatted?.raw || st.name || '执行中…';
}

function CompactionRow({ summary, running, createdAt }: {
  summary: string;
  running?: boolean;
  createdAt?: number;
}) {
  const [open, setOpen] = useState(false);
  const hasSummary = Boolean(summary?.trim());
  return (
    <div>
      <button
        type="button"
        disabled={!hasSummary}
        onClick={() => setOpen((prev) => !prev)}
        aria-expanded={hasSummary ? open : undefined}
        className="marc-action-row inline-flex items-center gap-2 px-2 py-1 -ml-2 rounded-lg text-[13.5px] text-left max-w-full enabled:cursor-pointer"
      >
        {running ? <Loader2 size={15} className="animate-spin shrink-0" /> : <Minimize2 size={15} strokeWidth={1.65} />}
        <span>{running ? '正在压缩上下文…' : '上下文已压缩'}</span>
        {hasSummary && (
          <span className="marc-action-hint inline-flex items-center gap-1 text-[12px] shrink-0">
            {createdAt != null && createdAt > 0 && <span>{formatTimestamp(createdAt)} ·</span>}
            <span>{open ? '收起摘要' : '查看摘要'}</span>
            <ChevronRight size={12.5} className="marc-action-chevron" />
          </span>
        )}
      </button>
      {open && hasSummary && (
        <div
          className="mt-1.5 ml-[7px] pl-4 border-l py-1 text-[12.5px] leading-relaxed"
          style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
        >
          <MarkdownView content={summary} />
        </div>
      )}
    </div>
  );
}

type TimelineBlock =
  | { kind: 'narrative'; key: string; content: string }
  | { kind: 'compact'; key: string; step: Step }
  | { kind: 'action_group'; key: string; steps: Step[] };

function buildTimelineBlocks(cleanContent: string, visibleSteps: Step[]): TimelineBlock[] {
  const blocks: TimelineBlock[] = [];
  let blockSeq = 0;
  if (!visibleSteps.length) {
    return cleanContent.trim() ? [{ kind: 'narrative', key: 'nar-0', content: cleanContent }] : [];
  }

  // Older messages lack offsets, so their steps stay together before the prose.
  const runes = Array.from(cleanContent);
  const totalRunes = runes.length;
  let cursor = 0;
  let pending: Step[] = [];

  const flushPending = () => {
    if (pending.length === 0) return;
    blocks.push({ kind: 'action_group', key: `grp-${pending[0].id || blockSeq++}`, steps: pending });
    pending = [];
  };

  const emitTextUpTo = (targetOffset: number) => {
    const clamped = Math.max(cursor, Math.min(totalRunes, targetOffset));
    if (clamped <= cursor) return;
    const seg = runes.slice(cursor, clamped).join('');
    cursor = clamped;
    if (!seg.trim()) return;
    flushPending();
    blocks.push({ kind: 'narrative', key: `nar-${blockSeq++}`, content: seg });
  };

  for (const st of visibleSteps) {
    const off = typeof st.textOffset === 'number' ? st.textOffset : cursor;
    emitTextUpTo(off);
    if (classifyStepKind(st, null) === 'compact') {
      flushPending();
      blocks.push({ kind: 'compact', key: `cmp-${st.id || blockSeq++}`, step: st });
    } else {
      pending.push(st);
    }
  }

  emitTextUpTo(totalRunes);
  flushPending();
  return blocks;
}

function isRelativeWorkspacePath(p: string): boolean {
  const clean = normalizeCandidatePath(p);
  if (!clean || clean.includes('://') || clean.includes('..')) {
    return false;
  }
  return !/\s/.test(clean);
}

function parseJSONArray<T>(raw?: string): T[] {
  if (!raw || raw === '[]') return [];
  try {
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed : [];
  } catch {
    return [];
  }
}

function formatDuration(ms?: number): string {
  if (ms === undefined || ms === null) return '';
  if (ms < 1000) return `${ms}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

function formatTimestamp(ms?: number): string {
  if (!ms) return '';
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function estimateOutputTokens(text: string): number {
  const trimmed = text.trim();
  if (!trimmed) return 0;
  // Mixed CJK + code averages ~2.6 UTF-16 chars per token
  return Math.max(1, Math.round(trimmed.length / 2.6));
}

function parseMessageSpeed(
  msg: ChatMessage,
  cleanContent: string,
): {
  tps: number;
  outputTokens: number;
  inputTokens: number;
  cacheTokens: number;
  estimated: boolean;
} | null {
  if (!msg.durationMs || msg.durationMs < 100) return null;
  let outputTokens = 0;
  let inputTokens = 0;
  let cacheTokens = 0;
  let estimated = false;
  if (msg.usageJson && msg.usageJson !== '{}') {
    try {
      const u: MessageUsage = JSON.parse(msg.usageJson);
      outputTokens = u.outputTokens || 0;
      inputTokens = u.inputTokens || 0;
      cacheTokens = (u.cacheReadTokens || 0) + (u.cacheCreationTokens || 0);
      estimated = !!u.estimated;
    } catch {
      // ignore invalid usageJson
    }
  }
  if (outputTokens <= 0) {
    outputTokens = estimateOutputTokens(cleanContent);
    estimated = true;
  }
  if (outputTokens <= 0) return null;
  const sec = msg.durationMs / 1000;
  return {
    tps: outputTokens / sec,
    outputTokens,
    inputTokens,
    cacheTokens,
    estimated,
  };
}

function normalizeCandidatePath(raw: string): string {
  let p = raw.trim().replace(/^["'`(<]+|["'`>),.;:]+$/g, '');
  p = p.replace(/(?:#L\d+(?:-L?\d+)?|:\d+(?::\d+)?)$/, '');
  p = p.replace(/\\/g, '/');
  if (p.startsWith('./')) p = p.slice(2);
  return p;
}

function isLikelyRelativeDocPath(p: string): boolean {
  if (!p || p.includes('://') || p.includes('..')) {
    return false;
  }
  if (p.length > 260 || /\s/.test(p)) return false;
  return /\.(md|mdx)$/i.test(p);
}

function extractDocumentCards(steps: Step[], content: string): { path: string; name: string; ext: string }[] {
  const seen = new Set<string>();
  const out: { path: string; name: string; ext: string }[] = [];

  const addPath = (raw: string) => {
    const clean = normalizeCandidatePath(raw);
    if (!isLikelyRelativeDocPath(clean)) return;
    const key = clean.toLowerCase();
    if (seen.has(key)) return;
    seen.add(key);
    const name = clean.split('/').pop() || clean;
    const ext = (name.split('.').pop() || 'MD').toUpperCase();
    out.push({ path: clean, name, ext });
  };

  // 1. Inspect tool step inputs (Write / Edit / Read / FileChange)
  const pathKeyRe = /"(?:file_path|path|target_file|filename)"\s*:\s*"([^"]+)"/gi;
  for (const st of steps) {
    if (!st.input) continue;
    let m: RegExpExecArray | null;
    while ((m = pathKeyRe.exec(st.input)) !== null) {
      addPath(m[1]);
    }
  }

  // 2. Inspect backticked paths in assistant markdown response
  const codeRefRe = /`([^`\n]+\.(?:md|mdx))`/gi;
  let m: RegExpExecArray | null;
  while ((m = codeRefRe.exec(content || '')) !== null) {
    addPath(m[1]);
  }

  return out.slice(0, 6);
}

function renderUserContentWithChips(
  text: string,
  mediaAtts: AttachmentItem[],
  onPreviewImg: (att: AttachmentItem) => void,
): React.ReactNode {
  const re = /\[(图片|文件)\s*#(\d+)\]/g;
  const parts: React.ReactNode[] = [];
  let last = 0;
  let m: RegExpExecArray | null;
  let k = 0;
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) {
      parts.push(<LinkifiedText key={`user-text-${k++}`} text={text.slice(last, m.index)} />);
    }
    const kind = m[1];
    const num = Number.parseInt(m[2], 10);
    const att = mediaAtts[num - 1];
    const isClickableImg = kind === '图片' && att && att.url;
    parts.push(
      <button
        key={`chip-${k++}`}
        type="button"
        onClick={() => {
          if (isClickableImg) onPreviewImg(att);
        }}
        className={`cove-img-chip ${isClickableImg ? 'cursor-pointer hover:border-[var(--accent)]' : 'cursor-default'}`}
        title={att ? `${att.name}${isClickableImg ? '（点击预览大图）' : ''}` : `${kind} #${num}`}
      >
        {kind === '图片' ? <ImageIcon size={12} /> : <FileText size={12} />}
        <span>{`${kind} #${num}`}</span>
      </button>,
    );
    last = m.index + m[0].length;
  }
  if (last < text.length) {
    parts.push(<LinkifiedText key={`user-text-${k++}`} text={text.slice(last)} />);
  }
  return parts.length > 0 ? parts : text;
}

function extractTurnEditedFiles(steps: Step[], diffFiles: FileChange[], isLatestAssistant: boolean): FileChange[] {
  const diffMap = new Map(diffFiles.map((f) => [f.path.toLowerCase(), f]));
  const editCounts = new Map<string, { path: string; count: number; matched?: FileChange }>();
  const editTools = new Set(['write', 'edit', 'multiedit', 'filechange', 'notebookedit', 'write_file', 'edit_file']);
  const pathKeyRe = /"(?:file_path|path|target_file|filename)"\s*:\s*"([^"]+)"/gi;

  const resolveDiffMatch = (cleanPath: string): FileChange | undefined => {
    const lower = cleanPath.toLowerCase();
    const direct = diffMap.get(lower);
    if (direct) return direct;
    // Match Windows/Unix absolute tool paths (e.g. D:/code/repo/src/App.tsx) against relative git diff paths
    for (const df of diffFiles) {
      const dfLower = df.path.toLowerCase();
      if (lower.endsWith('/' + dfLower) || lower === dfLower) {
        return df;
      }
    }
    return undefined;
  };

  for (const st of steps) {
    const nameLower = (st.name || '').toLowerCase();
    if (!editTools.has(nameLower)) continue;
    const src = (st.input || '') + '\n' + (st.output || '');
    const seenInStep = new Set<string>();
    let m: RegExpExecArray | null;
    while ((m = pathKeyRe.exec(src)) !== null) {
      const clean = normalizeCandidatePath(m[1]);
      if (!clean) continue;
      const matched = resolveDiffMatch(clean);
      const displayPath = matched ? matched.path : clean;
      // Skip unresolvable absolute paths outside the repo unless matched to a diff file
      if (!matched && (displayPath.startsWith('/') || /^[a-zA-Z]:\//.test(displayPath))) {
        continue;
      }
      const key = displayPath.toLowerCase();
      if (seenInStep.has(key)) continue;
      seenInStep.add(key);
      const prev = editCounts.get(key);
      if (prev) {
        prev.count += 1;
      } else {
        editCounts.set(key, { path: displayPath, count: 1, matched });
      }
    }
  }

  if (editCounts.size > 0) {
    const list: FileChange[] = [];
    for (const entry of editCounts.values()) {
      if (entry.matched) {
        list.push({
          ...entry.matched,
          hunks: entry.matched.hunks && entry.matched.hunks > 0 ? entry.matched.hunks : entry.count,
        });
      } else {
        list.push({ path: entry.path, status: 'M', additions: 0, deletions: 0, hunks: entry.count, untracked: false });
      }
    }
    return list;
  }

  if (isLatestAssistant && diffFiles.length > 0) {
    return diffFiles;
  }
  return [];
}

export const ChatPane: React.FC<ChatPaneProps> = ({
  session,
  adapter,
  messages,
  diffFiles,
  streamingMessageId,
  timelineStyle = 'verbs',
  liveProgress,
  leadDisplayName = 'Lead',
  onActionClick,
  onRecallMessage,
  recallingMessageId,
  onOpenFile,
  onOpenDiff,
  onScrolledUpChange,
  scrollToBottomSignal,
}) => {
  const containerRef = useRef<HTMLDivElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const scrollContentRef = useRef<HTMLDivElement>(null);
  const bottomRef = useRef<HTMLDivElement>(null);
  const turnRefs = useRef<Record<string, HTMLDivElement | null>>({});
  const pinnedToBottomRef = useRef(true);
  const needsInstantJumpRef = useRef(true);
  const lastScrollTopRef = useRef(0);
  const isAutoScrollingRef = useRef(false);
  const autoScrollRafRef = useRef<number | null>(null);
  const userDraggingScrollbarRef = useRef(false);
  const touchStartYRef = useRef<number | null>(null);
  const lastMsgCountRef = useRef(0);
  const streamFirstTextRef = useRef<{ msgId: string; startedAt: number } | null>(null);

  const [clickedActions, setClickedActions] = useState<Record<string, string[]>>({});
  const [previewImg, setPreviewImg] = useState<AttachmentItem | null>(null);
  const [copiedMsgId, setCopiedMsgId] = useState<string | null>(null);
  const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({});
  const [expandedSubSteps, setExpandedSubSteps] = useState<Record<string, boolean>>({});
  const [expandedDiffTurn, setExpandedDiffTurn] = useState<Record<string, boolean>>({});
  const [activeTurnId, setActiveTurnId] = useState<string | null>(null);
  const [hoveredTurn, setHoveredTurn] = useState<{ id: string; index: number; preview: string; top: number } | null>(null);
  const [nowMs, setNowMs] = useState<number>(() => Date.now());

  const isRunning = session.status === 'running' || session.status === 'starting';
  const isLead = session.role === 'lead';

  // User turns for left-edge dot-rail jump navigation
  const userTurns = useMemo(() => {
    const list: { id: string; index: number; preview: string }[] = [];
    for (const m of messages) {
      if (m.role !== 'user') continue;
      const clean = (m.content || '').replace(/\s+/g, ' ').trim();
      const preview = clean.length > 42 ? clean.slice(0, 42) + '…' : clean || '(附件消息)';
      list.push({ id: m.id, index: list.length + 1, preview });
    }
    return list;
  }, [messages]);

  const syncActiveTurn = useCallback(() => {
    const el = scrollRef.current;
    if (!el || userTurns.length === 0) {
      setActiveTurnId(null);
      return;
    }
    const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 64;
    if (nearBottom) {
      setActiveTurnId(userTurns[userTurns.length - 1].id);
      return;
    }
    const containerRect = el.getBoundingClientRect();
    const anchorY = containerRect.top + Math.min(160, containerRect.height * 0.28);
    let current = userTurns[0].id;
    for (const turn of userTurns) {
      const node = turnRefs.current[turn.id];
      if (!node) continue;
      if (node.getBoundingClientRect().top <= anchorY) {
        current = turn.id;
      } else {
        break;
      }
    }
    setActiveTurnId(current);
  }, [userTurns]);

  useEffect(() => {
    syncActiveTurn();
  }, [syncActiveTurn, session.id]);

  const handleJumpToTurn = (turnId: string) => {
    const node = turnRefs.current[turnId];
    if (!node) return;
    pinnedToBottomRef.current = false;
    setActiveTurnId(turnId);
    node.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };

  useEffect(() => {
    if (!isRunning) {
      streamFirstTextRef.current = null;
      return;
    }
    setNowMs(Date.now());
    const t = window.setInterval(() => setNowMs(Date.now()), 350);
    return () => window.clearInterval(t);
  }, [isRunning, session.id]);

  const jumpToBottom = useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    isAutoScrollingRef.current = true;
    el.scrollTop = Math.max(0, el.scrollHeight - el.clientHeight);
    lastScrollTopRef.current = el.scrollTop;
    if (autoScrollRafRef.current !== null) {
      window.cancelAnimationFrame(autoScrollRafRef.current);
    }
    autoScrollRafRef.current = window.requestAnimationFrame(() => {
      autoScrollRafRef.current = null;
      isAutoScrollingRef.current = false;
      if (scrollRef.current) {
        lastScrollTopRef.current = scrollRef.current.scrollTop;
      }
    });
  }, []);

  useEffect(() => {
    return () => {
      if (autoScrollRafRef.current !== null) {
        window.cancelAnimationFrame(autoScrollRafRef.current);
      }
    };
  }, []);

  const unpinImmediately = useCallback(() => {
    if (pinnedToBottomRef.current) {
      pinnedToBottomRef.current = false;
      onScrolledUpChange?.(true);
    }
  }, [onScrolledUpChange]);

  const handleWheel = useCallback(
    (e: React.WheelEvent<HTMLDivElement>) => {
      if (e.deltaY < 0) {
        unpinImmediately();
      }
    },
    [unpinImmediately],
  );

  const handlePointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      const el = scrollRef.current;
      if (!el) return;
      const rect = el.getBoundingClientRect();
      // clientWidth excludes the vertical scrollbar track, so clicking on/right of left+clientWidth hits the scrollbar.
      if (e.clientX >= rect.left + el.clientWidth - 2) {
        userDraggingScrollbarRef.current = true;
        unpinImmediately();
        const finishDrag = () => {
          userDraggingScrollbarRef.current = false;
          window.removeEventListener('pointerup', finishDrag);
          window.removeEventListener('mouseup', finishDrag);
          window.removeEventListener('pointercancel', finishDrag);
          window.removeEventListener('blur', finishDrag);
          window.removeEventListener('pointermove', checkReleased);
          const cur = scrollRef.current;
          if (cur) {
            const dist = cur.scrollHeight - cur.scrollTop - cur.clientHeight;
            lastScrollTopRef.current = cur.scrollTop;
            if (dist <= 16) {
              pinnedToBottomRef.current = true;
              onScrolledUpChange?.(false);
            }
          }
        };
        const checkReleased = (mv: PointerEvent) => {
          // Chromium on Windows may swallow pointerup on native scrollbars; detect release via buttons bitmask.
          if ((mv.buttons & 1) === 0) {
            finishDrag();
          }
        };
        window.addEventListener('pointerup', finishDrag);
        window.addEventListener('mouseup', finishDrag);
        window.addEventListener('pointercancel', finishDrag);
        window.addEventListener('blur', finishDrag);
        window.addEventListener('pointermove', checkReleased);
      }
    },
    [unpinImmediately, onScrolledUpChange],
  );

  const handleTouchStart = useCallback((e: React.TouchEvent<HTMLDivElement>) => {
    touchStartYRef.current = e.touches[0]?.clientY ?? null;
  }, []);

  const handleTouchMove = useCallback(
    (e: React.TouchEvent<HTMLDivElement>) => {
      if (touchStartYRef.current === null) return;
      const y = e.touches[0]?.clientY ?? touchStartYRef.current;
      if (y - touchStartYRef.current > 4) {
        unpinImmediately();
      }
    },
    [unpinImmediately],
  );

  const handleScroll = useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const curTop = el.scrollTop;
    const distFromBottom = el.scrollHeight - curTop - el.clientHeight;
    const prevTop = lastScrollTopRef.current;
    lastScrollTopRef.current = curTop;

    if (isAutoScrollingRef.current) {
      return;
    }

    // Scrolling up detaches from live output; scrolling back to the bottom resumes follow.
    if (curTop < prevTop - 1) {
      unpinImmediately();
    } else if (!userDraggingScrollbarRef.current && curTop > prevTop && distFromBottom <= 16) {
      // Only re-pin when the user actively scrolls back down to the bottom edge.
      if (!pinnedToBottomRef.current) {
        pinnedToBottomRef.current = true;
        onScrolledUpChange?.(false);
      }
    }
    syncActiveTurn();
  }, [onScrolledUpChange, syncActiveTurn, unpinImmediately]);

  // Instant jump to bottom on session switch, new user prompt, & live updates ONLY while pinned
  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el) return;

    // If the user just sent a new prompt, snap back to bottom to follow the new turn.
    const lastMsg = messages[messages.length - 1];
    if (messages.length > lastMsgCountRef.current && lastMsg?.role === 'user') {
      pinnedToBottomRef.current = true;
      onScrolledUpChange?.(false);
    }
    lastMsgCountRef.current = messages.length;

    if (needsInstantJumpRef.current) {
      jumpToBottom();
      if (messages.length > 0) {
        needsInstantJumpRef.current = false;
      }
      syncActiveTurn();
      return;
    }
    if (pinnedToBottomRef.current && !userDraggingScrollbarRef.current) {
      jumpToBottom();
      syncActiveTurn();
    }
  }, [
    session.id,
    messages.length,
    messages[messages.length - 1]?.content,
    messages[messages.length - 1]?.stepsJson,
    messages[messages.length - 1]?.actionsJson,
    jumpToBottom,
    onScrolledUpChange,
    syncActiveTurn,
  ]);

  // Keep the latest response visible when its rendered height changes after React commits,
  // such as streamed markdown, tool rows, or an image finishing its load.
  useEffect(() => {
    const content = scrollContentRef.current;
    if (!content || typeof ResizeObserver === 'undefined') return;
    let frame = 0;
    const observer = new ResizeObserver(() => {
      if (!pinnedToBottomRef.current || userDraggingScrollbarRef.current) return;
      if (frame) window.cancelAnimationFrame(frame);
      frame = window.requestAnimationFrame(() => {
        frame = 0;
        if (pinnedToBottomRef.current && !userDraggingScrollbarRef.current) jumpToBottom();
      });
    });
    observer.observe(content);
    return () => {
      observer.disconnect();
      if (frame) window.cancelAnimationFrame(frame);
    };
  }, [jumpToBottom, messages.length === 0]);

  useEffect(() => {
    if (!scrollToBottomSignal) return;
    pinnedToBottomRef.current = true;
    onScrolledUpChange?.(false);
    if (isRunning) {
      jumpToBottom();
    } else {
      isAutoScrollingRef.current = true;
      bottomRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
      window.setTimeout(() => {
        isAutoScrollingRef.current = false;
        if (scrollRef.current) {
          lastScrollTopRef.current = scrollRef.current.scrollTop;
        }
      }, 320);
    }
  }, [scrollToBottomSignal, isRunning, jumpToBottom, onScrolledUpChange]);

  useLayoutEffect(() => {
    pinnedToBottomRef.current = true;
    needsInstantJumpRef.current = true;
    userDraggingScrollbarRef.current = false;
    lastMsgCountRef.current = messages.length;
    onScrolledUpChange?.(false);
    jumpToBottom();
  }, [session.id, onScrolledUpChange, jumpToBottom]);

  const handleActionTrigger = async (msg: ChatMessage, act: MessageAction) => {
    if (act.kind === 'open_worker') {
      await onActionClick?.(session, msg, act);
      return;
    }
    if (isRunning) return;
    const prevIds = clickedActions[msg.id] || [];
    if (!act.nonBlocking && prevIds.length > 0) return;

    const alreadyRecorded = prevIds.includes(act.id);
    if (!alreadyRecorded) {
      setClickedActions((prev) => ({
        ...prev,
        [msg.id]: [...(prev[msg.id] || []), act.id],
      }));
    }
    try {
      await onActionClick?.(session, msg, act);
    } catch {
      if (!alreadyRecorded) {
        setClickedActions((prev) => {
          const filtered = (prev[msg.id] || []).filter((id) => id !== act.id);
          const next = { ...prev };
          if (filtered.length > 0) next[msg.id] = filtered;
          else delete next[msg.id];
          return next;
        });
      }
    }
  };

  const handleCopyMessage = async (msg: ChatMessage) => {
    try {
      await navigator.clipboard.writeText(msg.content || '');
      setCopiedMsgId(msg.id);
      setTimeout(() => setCopiedMsgId((cur) => (cur === msg.id ? null : cur)), 1600);
    } catch {
      // ignore
    }
  };

  const lastAssistantIdx = (() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      if (messages[i].role === 'assistant' && messages[i].model !== 'worker-report') return i;
    }
    return -1;
  })();

  return (
    <div ref={containerRef} className="relative flex-1 min-w-0 min-h-0 flex flex-col" style={{ background: 'var(--bg-canvas)' }}>
      {/* Left-edge Whisper-Quiet Vertical Dash Turn Navigator */}
      {userTurns.length > 0 && (
        <>
          <nav
            aria-label="对话轮次快捷跳转"
            className="hidden md:flex flex-col items-center gap-1.5 absolute left-3 top-1/2 -translate-y-1/2 z-20 max-h-[68%] overflow-y-auto py-2 px-0.5"
            style={{ scrollbarWidth: 'none' }}
          >
            {userTurns.map((turn) => {
              const isActive = (activeTurnId || userTurns[userTurns.length - 1]?.id) === turn.id;
              const isHovered = hoveredTurn?.id === turn.id;
              return (
                <button
                  key={turn.id}
                  type="button"
                  onClick={() => handleJumpToTurn(turn.id)}
                  onMouseEnter={(e) => {
                    const cRect = containerRef.current?.getBoundingClientRect();
                    const bRect = e.currentTarget.getBoundingClientRect();
                    const top = cRect ? bRect.top - cRect.top + bRect.height / 2 : 0;
                    setHoveredTurn({ ...turn, top });
                  }}
                  onMouseLeave={() => setHoveredTurn((cur) => (cur?.id === turn.id ? null : cur))}
                  aria-label={`跳转到第 ${turn.index} 轮: ${turn.preview}`}
                  className="p-1 cursor-pointer flex items-center justify-center shrink-0"
                >
                  <span
                    className="block rounded-full transition-all duration-150"
                    style={{
                      width: 3,
                      height: isActive ? 20 : isHovered ? 16 : 10,
                      background: isActive
                        ? 'var(--text-secondary)'
                        : isHovered
                          ? 'var(--text-muted)'
                          : 'var(--border-strong)',
                    }}
                  />
                </button>
              );
            })}
          </nav>

          {hoveredTurn && (
            <div
              className="cove-pop pointer-events-none hidden md:flex items-center gap-1.5 absolute left-9 -translate-y-1/2 px-2.5 py-1 rounded-lg text-[11.5px] whitespace-nowrap max-w-[280px] truncate z-30"
              style={{
                top: hoveredTurn.top,
                background: 'var(--bg-elevated)',
                color: 'var(--text-primary)',
                boxShadow: 'var(--shadow-popover)',
              }}
            >
              <span className="font-mono opacity-60 shrink-0">#{hoveredTurn.index}</span>
              <span className="truncate">{hoveredTurn.preview}</span>
            </div>
          )}
        </>
      )}

      <div
        ref={scrollRef}
        onScroll={handleScroll}
        onWheel={handleWheel}
        onPointerDown={handlePointerDown}
        onTouchStart={handleTouchStart}
        onTouchMove={handleTouchMove}
        style={{ overflowAnchor: 'none' }}
        className="flex-1 min-h-0 overflow-y-auto px-5 md:px-10 py-6"
      >
        {messages.length === 0 ? (
          <div ref={scrollContentRef} className="h-full flex flex-col items-center justify-center text-center max-w-md mx-auto py-10">
            <div className="mb-3.5">
              <div
                className="w-11 h-11 rounded-xl flex items-center justify-center"
                style={{
                  background: 'var(--bg-surface)',
                  boxShadow: 'var(--shadow-card)',
                  color: 'var(--accent)',
                }}
              >
                {adapter?.kind === 'shell' ? (
                  <TermIcon size={20} />
                ) : (
                  <ModelIcon
                    modelId={session.model || adapter?.defaultModel || adapter?.detectedDefault}
                    size={22}
                    variant="color"
                  />
                )}
              </div>
            </div>
            <div className="text-[16px] font-semibold tracking-tight mb-1.5 flex items-center gap-2" style={{ color: 'var(--text-primary)' }}>
              <span
                className={`w-2 h-2 shrink-0 ${isLead ? 'rounded-[2px]' : 'rounded-full'}`}
                style={{ background: 'var(--accent)' }}
              />
              <span>{isLead ? leadDisplayName : session.title}</span>
            </div>
            <div className="text-[13px] mb-2.5" style={{ color: 'var(--text-secondary)' }}>
              {adapter?.available
                ? `已就绪 · ${session.model || adapter.defaultModel || adapter.detectedDefault || adapter.command}`
                : `未检测到命令 "${adapter?.command ?? session.adapterId}"，可在「设置」中配置路径或环境变量`}
            </div>
            <div className="text-[12.5px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
              {isLead
                ? `可直接提问、用 @ 引用项目文件，或让 ${leadDisplayName} 拆分任务并派发多个隔离 Worktree 子 Worker 并行执行。`
                : '输入指令、输入 @ 引用工作区文件，或 Ctrl+V 粘贴 / 截取屏幕图片。Enter 发送 · Shift+Enter 换行'}
            </div>
          </div>
        ) : (
          <div ref={scrollContentRef} className="max-w-[900px] mx-auto space-y-7 pb-6">
            {messages.map((msg, idx) => {
              const isUser = msg.role === 'user';
              const isSystem = msg.role === 'system';
              const isWorkerReport = !isUser && !isSystem && msg.model === 'worker-report';
              const steps = parseJSONArray<Step>(msg.stepsJson);
              const actions = parseJSONArray<MessageAction>(msg.actionsJson);
              const attachments = parseJSONArray<AttachmentItem>(msg.attachmentsJson);
              const isLastStreaming =
                !isUser &&
                !isSystem &&
                !isWorkerReport &&
                isRunning &&
                (streamingMessageId ? msg.id === streamingMessageId : idx === lastAssistantIdx);
              const chosenActionIds = clickedActions[msg.id] || [];
              const hasLaterUserReply = messages.slice(idx + 1).some((m) => m.role === 'user');

              if (isSystem) {
                if (msg.model === 'context-compact') {
                  return <CompactionRow key={msg.id} summary={msg.content} createdAt={msg.createdAt} />;
                }
                const openWorkerAction = actions.find((a) => a.kind === 'open_worker');
                const isFailed = msg.content.includes('执行失败');
                return (
                  <div
                    key={msg.id}
                    className="max-w-[900px] mx-auto w-full flex flex-wrap items-center gap-x-2 gap-y-1 px-1 py-1 text-[12px]"
                    style={{ color: 'var(--text-secondary)' }}
                  >
                      <span
                        className="inline-flex items-center gap-1 font-medium shrink-0"
                        style={{ color: isFailed ? 'var(--status-err)' : 'var(--status-ok)' }}
                      >
                        <Check size={12} strokeWidth={2.5} />
                        <span>Worker 回报</span>
                      </span>
                      <span className="break-words">
                        <LinkifiedText text={msg.content} />
                      </span>
                      {openWorkerAction && (
                        <button
                          type="button"
                          onClick={() => handleActionTrigger(msg, openWorkerAction)}
                          className="inline-flex items-center gap-0.5 font-medium cursor-pointer hover:underline shrink-0"
                          style={{ color: 'var(--accent)' }}
                        >
                          <span>查看</span>
                          <ArrowUpRight size={11.5} />
                        </button>
                      )}
                  </div>
                );
              }

              if (isUser) {
                const fileRefs = attachments.filter((a) => a.type === 'file_ref');
                const mediaAtts = attachments.filter((a) => a.type !== 'file_ref');
                const laterTurnsCount = messages.slice(idx + 1).filter((m) => m.role === 'user').length;
                const isRecallingThis = recallingMessageId === msg.id;

                return (
                  <div
                    key={msg.id}
                    ref={(el) => {
                      turnRefs.current[msg.id] = el;
                    }}
                    className="group flex flex-col items-end scroll-mt-4"
                  >
                    <div
                      className="max-w-[86%] rounded-2xl px-4 py-3"
                      style={{
                        background: 'var(--user-bubble)',
                        color: 'var(--text-primary)',
                      }}
                    >
                      {fileRefs.length > 0 && (
                        <div className="flex flex-wrap gap-1.5 mb-2">
                          {fileRefs.map((ref, rIdx) => (
                            <button
                              key={ref.id || rIdx}
                              type="button"
                              onClick={() => ref.path && onOpenFile(ref.path)}
                              className="inline-flex items-center gap-1 px-2 py-[2px] rounded-md text-[11.5px] font-mono font-medium cursor-pointer hover:opacity-80 transition-opacity"
                              style={{
                                background: 'var(--bg-elevated)',
                                boxShadow: 'inset 0 0 0 1px var(--border)',
                                color: 'var(--accent)',
                              }}
                              title={`点击预览 ${ref.path}`}
                            >
                              <FileCode2 size={11} />
                              <span>@{ref.path || ref.name}</span>
                            </button>
                          ))}
                        </div>
                      )}

                      {mediaAtts.length > 0 && (
                        <div className="flex flex-wrap gap-2 mb-2">
                          {mediaAtts.map((att, aIdx) => {
                            const isImg = (att.mimeType || '').startsWith('image/');
                            if (isImg && att.url) {
                              return (
                                <button
                                  key={att.id || aIdx}
                                  type="button"
                                  onClick={() => setPreviewImg(att)}
                                  className="relative rounded-xl overflow-hidden border cursor-pointer hover:opacity-90 transition-opacity block"
                                  style={{ borderColor: 'var(--border-strong)' }}
                                  title={`点击预览 ${att.name}`}
                                >
                                  <img
                                    src={att.url}
                                    alt={att.name}
                                    className="w-20 h-20 object-cover block"
                                  />
                                  <span
                                    className="absolute bottom-1 left-1 px-1 rounded text-[10px] font-mono font-semibold"
                                    style={{ background: 'rgba(15, 23, 42, 0.72)', color: '#ffffff' }}
                                  >
                                    #{aIdx + 1}
                                  </span>
                                </button>
                              );
                            }
                            return (
                              <a
                                key={att.id || aIdx}
                                href={att.url}
                                target="_blank"
                                rel="noreferrer"
                                className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border text-[12px] hover:opacity-85"
                                style={{
                                  background: 'var(--bg-elevated)',
                                  borderColor: 'var(--border-strong)',
                                  color: 'var(--text-primary)',
                                }}
                              >
                                <FileText size={13} style={{ color: 'var(--accent)' }} />
                                <span className="max-w-[160px] truncate">{att.name}</span>
                                <span className="text-[10.5px] font-mono" style={{ color: 'var(--text-muted)' }}>
                                  #{aIdx + 1}
                                </span>
                              </a>
                            );
                          })}
                        </div>
                      )}

                      {msg.content && (() => {
                        const parsedSlash = parseLeadingSlashCommand(msg.content);
                        if (!parsedSlash) {
                          return (
                            <div className="whitespace-pre-wrap text-[14px] leading-[1.68] break-words">
                              {renderUserContentWithChips(msg.content, mediaAtts, (att) => setPreviewImg(att))}
                            </div>
                          );
                        }
                        const SlashIcon = parsedSlash.command.Icon;
                        return (
                          <div className="whitespace-pre-wrap text-[14px] leading-[1.68] break-words">
                            <span
                              className="inline-flex items-center gap-1 px-2 py-[1px] mr-1.5 rounded-md text-[12px] font-mono font-semibold align-baseline"
                              style={{
                                background: 'var(--accent-soft)',
                                boxShadow: 'inset 0 0 0 1px var(--accent-border)',
                                color: 'var(--accent)',
                              }}
                              title={parsedSlash.command.activeLabel}
                            >
                              <SlashIcon size={11.5} strokeWidth={2.2} />
                              <span>/{parsedSlash.command.name}</span>
                            </span>
                            {parsedSlash.body
                              ? renderUserContentWithChips(parsedSlash.body, mediaAtts, (att) => setPreviewImg(att))
                              : null}
                          </div>
                        );
                      })()}
                    </div>

                    {/* Whisper-quiet hover action strip for user turns (Copy & Recall) */}
                    <div
                      className={`mt-1 flex items-center gap-1 transition-opacity ${
                        isRecallingThis ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 focus-within:opacity-100'
                      }`}
                    >
                      {msg.content && (
                        <button
                          type="button"
                          onClick={() => handleCopyMessage(msg)}
                          className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md text-[11px] hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
                          style={{ color: copiedMsgId === msg.id ? 'var(--status-ok)' : 'var(--text-muted)' }}
                          title="复制提问内容"
                        >
                          {copiedMsgId === msg.id ? <Check size={11.5} /> : <Copy size={11.5} />}
                          <span>{copiedMsgId === msg.id ? '已复制' : '复制'}</span>
                        </button>
                      )}
                      {onRecallMessage && (
                        <button
                          type="button"
                          disabled={!!recallingMessageId}
                          onClick={() => onRecallMessage(session, msg, laterTurnsCount)}
                          className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md text-[11px] hover:bg-[var(--bg-hover)] cursor-pointer transition-colors disabled:opacity-50"
                          style={{ color: 'var(--text-muted)' }}
                          title={
                            laterTurnsCount > 0
                              ? `撤回本轮及后续 ${laterTurnsCount} 轮对话，内容放回输入框`
                              : isRunning
                                ? '停止当前生成并撤回本轮对话，内容放回输入框'
                                : '撤回本轮对话并放回输入框重新编辑'
                          }
                        >
                          {isRecallingThis ? (
                            <Loader2 size={11.5} className="animate-spin" />
                          ) : (
                            <Undo2 size={11.5} />
                          )}
                          <span>{isRecallingThis ? '撤回中...' : '撤回'}</span>
                        </button>
                      )}
                    </div>
                  </div>
                );
              }

              const cleanContent = steps.some((step) => step?.textOffset != null)
                ? msg.content || ''
                : sanitizeLegacyStreamNoise(msg.content || '');
              let workerReportWtId = actions.find((a) => a.kind === 'open_worker' && a.worktreeId)?.worktreeId;
              // For auto-woken Lead summaries, inherit the worktreeId from the immediately preceding system worker-done card.
              if (!workerReportWtId && isLead) {
                for (let back = idx - 1; back >= 0 && back >= idx - 2; back--) {
                  const prevMsg = messages[back];
                  if (prevMsg.role === 'user') break;
                  if (prevMsg.role === 'system') {
                    const prevActs = parseJSONArray<MessageAction>(prevMsg.actionsJson);
                    const found = prevActs.find((a) => a.kind === 'open_worker' && a.worktreeId)?.worktreeId;
                    if (found) {
                      workerReportWtId = found;
                      break;
                    }
                  }
                }
              }
              const docCards = !isLastStreaming ? extractDocumentCards(steps, cleanContent) : [];
              const turnChanges =
                !isLastStreaming && !isWorkerReport
                  ? extractTurnEditedFiles(steps, diffFiles, idx === lastAssistantIdx)
                  : [];
              const totalAdd = turnChanges.reduce((acc, f) => acc + (f.additions || 0), 0);
              const totalDel = turnChanges.reduce((acc, f) => acc + (f.deletions || 0), 0);
              const totalHunks = turnChanges.reduce((acc, f) => acc + (f.hunks || 0), 0);
              const diffBarOpen = !!expandedDiffTurn[msg.id];
              const visibleSteps = deduplicateVisibleSteps(steps);
              const timelineBlocks = buildTimelineBlocks(cleanContent, visibleSteps);
              const activeRunningStep = (() => {
                for (let i = visibleSteps.length - 1; i >= 0; i--) {
                  if (visibleSteps[i].status === 'running') return visibleSteps[i];
                }
                return null;
              })();
              const turnStartMs = liveProgress?.startedAt || (msg.createdAt > 0 ? msg.createdAt : nowMs);
              const wallElapsedSec = Math.max(0, Math.floor((nowMs - turnStartMs) / 1000));
              const effectiveElapsedSec = Math.max(
                wallElapsedSec,
                Math.floor(liveProgress?.elapsedSeconds || 0),
                Math.floor(activeRunningStep?.elapsedSeconds || 0),
              );
              const activeToolName = liveProgress?.toolName || activeRunningStep?.name || '';
              const hasHeartbeat = Boolean(liveProgress?.heartbeat || activeRunningStep?.heartbeat);
              const runningMetaParts: string[] = [];
              if (hasHeartbeat) runningMetaParts.push('心跳正常');
              runningMetaParts.push(`已运行 ${formatElapsedSeconds(effectiveElapsedSec)}`);
              const diffByPathLower = new Map(diffFiles.map((f) => [f.path.toLowerCase(), f]));

              return (
                <article key={msg.id} className="w-full space-y-4">
                  {/* Compact subtle header only for Sub-Worker Report cards (zero avatar clutter for normal turns) */}
                  {isWorkerReport && (
                    <div className="flex items-center gap-2 text-[12px]">
                      <span
                        className="w-2 h-2 rounded-full shrink-0"
                        style={{ background: 'var(--status-ok)' }}
                      />
                      <span className="font-semibold" style={{ color: 'var(--text-primary)' }}>
                        子 Worker 回报
                      </span>
                    </div>
                  )}

                  {timelineBlocks.length === 0 && isLastStreaming && (
                    <div className="py-1 flex items-center gap-2">
                      <span
                        className="w-2 h-2 rounded-full animate-pulse-dot shrink-0"
                        style={{ background: 'var(--accent)' }}
                      />
                      <span className="text-[13.5px] cove-shimmer" style={{ color: 'var(--text-secondary)' }}>
                        {activeToolName ? `正在执行 ${activeToolName}` : '正在思考与规划…'}
                      </span>
                      <span className="text-[12px] font-mono" style={{ color: 'var(--text-muted)' }}>
                        {runningMetaParts.join(' · ')}
                      </span>
                    </div>
                  )}

                  {timelineBlocks.map((block, bIdx) => {
                    if (block.kind === 'compact') {
                      return (
                        <CompactionRow
                          key={block.key}
                          running={isLastStreaming && block.step.status === 'running'}
                          summary={decodeHtmlUnicodeEscapes(block.step.output || '')}
                        />
                      );
                    }

                    if (block.kind === 'narrative') {
                      const showLiveSpeed = isLastStreaming && bIdx === timelineBlocks.length - 1;
                      return (
                        <div key={`${msg.id}:${block.key}`} className="px-0.5">
                          <MarkdownView content={block.content} />
                          {showLiveSpeed && (() => {
                            if (!streamFirstTextRef.current || streamFirstTextRef.current.msgId !== msg.id) {
                              streamFirstTextRef.current = { msgId: msg.id, startedAt: Date.now() };
                            }
                            const estTok = estimateOutputTokens(cleanContent);
                            const genSec = Math.max(0.25, (nowMs - streamFirstTextRef.current.startedAt) / 1000);
                            const liveTps = estTok / genSec;
                            return (
                              <div
                                className="mt-2 inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full border text-[11px] font-mono tabular-nums"
                                style={{
                                  background: 'var(--bg-surface)',
                                  borderColor: 'var(--border)',
                                  color: 'var(--text-muted)',
                                }}
                              >
                                <Zap size={11} style={{ color: 'var(--accent)' }} />
                                <span style={{ color: 'var(--accent)' }}>~{liveTps.toFixed(1)} tok/s</span>
                                <span>·</span>
                                <span>~{estTok} tok</span>
                                <span>·</span>
                                <span>{genSec.toFixed(1)}s</span>
                              </div>
                            );
                          })()}
                        </div>
                      );
                    }

                    // block.kind === 'action_group'
                    const groupKey = `${msg.id}:${block.key}`;
                    const isTailBlock = bIdx === timelineBlocks.length - 1;
                    const groupMeta = summarizeActionGroup(block.steps, isLastStreaming && isTailBlock, timelineStyle);
                    const isLiveGroup = isLastStreaming && isTailBlock && groupMeta.hasRunning && !groupMeta.hasError;
                    // Failed groups open automatically unless explicitly toggled.
                    const groupOpen = expandedSteps[groupKey] ?? groupMeta.hasError;
                    const liveStepTarget = groupMeta.activeStep;
                    const liveHint = isLiveGroup && !groupOpen && liveStepTarget ? formatLiveStepHint(liveStepTarget) : '';

                    return (
                      <div key={groupKey} className="w-full">
                        <button
                          type="button"
                          onClick={() =>
                            setExpandedSteps((prev) => ({
                              ...prev,
                              [groupKey]: !groupOpen,
                            }))
                          }
                          aria-expanded={groupOpen}
                          title={groupMeta.label}
                          data-testid="steps-summary-bar"
                          className="marc-action-row inline-flex items-center gap-2 px-2 py-1 -ml-2 rounded-lg text-[13.5px] leading-[1.5] cursor-pointer select-none text-left max-w-full"
                          style={
                            groupMeta.hasError
                              ? { color: 'var(--status-err)' }
                              : isLiveGroup
                                ? { color: 'var(--text-secondary)' }
                                : undefined
                          }
                        >
                          {isLiveGroup ? (
                            <>
                              <span
                                className="w-2 h-2 rounded-full animate-pulse-dot shrink-0"
                                style={{ background: 'var(--accent)' }}
                              />
                              <span className="cove-shimmer truncate">{groupMeta.label}</span>
                              <span className="text-[12px] font-mono shrink-0" style={{ color: 'var(--text-muted)' }}>
                                {runningMetaParts.join(' · ')}
                              </span>
                            </>
                          ) : (
                            <>
                              {renderActionGroupIcon(groupMeta.dominantKind, groupMeta.hasError)}
                              <span className="truncate">{groupMeta.label}</span>
                            </>
                          )}
                          <span className="marc-action-hint inline-flex items-center gap-1 text-[12px] shrink-0">
                            <span>{block.steps.length} 步</span>
                            <ChevronRight size={12.5} className="marc-action-chevron" />
                          </span>
                        </button>

                        {/* Quiet 1-line live step hint while running and folded */}
                        {liveHint && (
                          <div
                            className="mt-1 ml-[7px] pl-4 border-l text-[12px] font-mono truncate py-0.5"
                            style={{
                              borderColor: 'var(--border-strong)',
                              color: 'var(--text-muted)',
                            }}
                          >
                            {liveHint}
                          </div>
                        )}

                        {/* Expanded inline hairline step rail */}
                        {groupOpen && (
                          <div
                            className="mt-1.5 ml-[7px] pl-4 border-l space-y-2 py-0.5"
                            style={{
                              borderColor: groupMeta.hasError ? 'var(--status-err)' : 'var(--border-strong)',
                            }}
                          >
                            {block.steps.map((st, sIdx) => {
                              const formatted = formatStepInput(st);
                              const semKind = classifyStepKind(st, formatted);
                              const decodedOutput = st.output ? decodeHtmlUnicodeEscapes(st.output).trim() : '';
                              const subKey = `${msg.id}:${st.id || block.key + '-' + sIdx}`;
                              const isRunningStep = isLastStreaming && st.status === 'running';
                              const isErrorStep = st.status === 'error';

                              // 1. Thinking / Reasoning node
                              if (semKind === 'thought') {
                                const thoughtText = decodedOutput || formatted?.raw || '';
                                const thoughtOpen = expandedSubSteps[subKey] ?? false;
                                return (
                                  <div key={subKey} className="space-y-1">
                                    <button
                                      type="button"
                                      onClick={() =>
                                        thoughtText &&
                                        setExpandedSubSteps((prev) => ({ ...prev, [subKey]: !thoughtOpen }))
                                      }
                                      className={`inline-flex items-center gap-1.5 text-[12px] font-medium transition-colors ${
                                        thoughtText ? 'cursor-pointer hover:opacity-80' : 'cursor-default'
                                      }`}
                                      style={{ color: 'var(--text-muted)' }}
                                    >
                                      <Lightbulb size={13} className="shrink-0" />
                                      <span>
                                        {isRunningStep ? '思考中' : '已思考'}
                                        {typeof st.elapsedSeconds === 'number' && st.elapsedSeconds > 0
                                          ? ` ${formatElapsedSeconds(st.elapsedSeconds)}`
                                          : ''}
                                      </span>
                                      {thoughtText &&
                                        (thoughtOpen ? <ChevronDown size={12} /> : <ChevronRight size={12} />)}
                                    </button>
                                    {thoughtText && thoughtOpen && (
                                      <div
                                        className="pl-3 border-l-2 text-[12.5px] leading-[1.65] whitespace-pre-wrap break-words max-h-52 overflow-y-auto"
                                        style={{
                                          borderColor: 'var(--border-strong)',
                                          color: 'var(--text-muted)',
                                        }}
                                      >
                                        {thoughtText}
                                      </div>
                                    )}
                                  </div>
                                );
                              }

                              // 2. Read file node (single clean inline row)
                              if (semKind === 'read' && formatted?.filePath) {
                                const canOpen = isRelativeWorkspacePath(formatted.filePath);
                                return (
                                  <div
                                    key={subKey}
                                    className="flex items-center gap-2 text-[12px] py-0.5 min-w-0"
                                    style={{ color: 'var(--text-secondary)' }}
                                  >
                                    {isRunningStep ? (
                                      <Loader2 size={13} className="animate-spin shrink-0" style={{ color: 'var(--accent)' }} />
                                    ) : isErrorStep ? (
                                      <AlertCircle size={13} className="shrink-0" style={{ color: 'var(--status-err)' }} />
                                    ) : (
                                      <Eye size={13} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                                    )}
                                    <span className="shrink-0" style={{ color: 'var(--text-muted)' }}>
                                      读取了文件
                                    </span>
                                    {canOpen ? (
                                      <button
                                        type="button"
                                        onClick={() => onOpenFile(normalizeCandidatePath(formatted.filePath!), workerReportWtId)}
                                        className="font-mono text-[11.5px] truncate hover:underline cursor-pointer text-left"
                                        style={{ color: 'var(--text-secondary)' }}
                                        title={`点击预览 ${formatted.filePath}`}
                                      >
                                        {formatted.filePath}
                                      </button>
                                    ) : (
                                      <span className="font-mono text-[11.5px] truncate" style={{ color: 'var(--text-secondary)' }}>
                                        {formatted.filePath}
                                      </span>
                                    )}
                                    {formatted.meta && (
                                      <span className="text-[11px] shrink-0" style={{ color: 'var(--text-muted)' }}>
                                        {formatted.meta}
                                      </span>
                                    )}
                                  </div>
                                );
                              }

                              // 3. Search / Grep / Glob node (single clean inline row)
                              if (semKind === 'search' || semKind === 'web_search') {
                                return (
                                  <div
                                    key={subKey}
                                    className="flex items-center gap-2 text-[12px] py-0.5 min-w-0 flex-wrap"
                                    style={{ color: 'var(--text-secondary)' }}
                                  >
                                    {isRunningStep ? (
                                      <Loader2 size={13} className="animate-spin shrink-0" style={{ color: 'var(--accent)' }} />
                                    ) : (
                                      <Search size={13} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                                    )}
                                    <span className="shrink-0" style={{ color: 'var(--text-muted)' }}>
                                      {semKind === 'web_search' ? '搜索网页' : '搜索'}
                                    </span>
                                    <span
                                      className="font-mono text-[11.5px] truncate max-w-[320px]"
                                      style={{ color: 'var(--text-secondary)' }}
                                    >
                                      {formatted?.pattern || formatted?.raw || st.name}
                                    </span>
                                    {formatted?.meta && (
                                      <span className="text-[11px] truncate" style={{ color: 'var(--text-muted)' }}>
                                        {formatted.meta}
                                      </span>
                                    )}
                                  </div>
                                );
                              }

                              // 4. File Edit / Write node (single inline row with diff stats if known)
                              if (semKind === 'edit' && formatted?.filePath) {
                                const norm = normalizeCandidatePath(formatted.filePath);
                                const canOpen = isRelativeWorkspacePath(formatted.filePath);
                                const matchedDiff =
                                  diffByPathLower.get(norm.toLowerCase()) ||
                                  diffFiles.find((df) => norm.toLowerCase().endsWith('/' + df.path.toLowerCase()));
                                return (
                                  <div
                                    key={subKey}
                                    className="flex items-center gap-2 text-[12px] py-0.5 min-w-0"
                                  >
                                    {isRunningStep ? (
                                      <Loader2 size={13} className="animate-spin shrink-0" style={{ color: 'var(--accent)' }} />
                                    ) : isErrorStep ? (
                                      <AlertCircle size={13} className="shrink-0" style={{ color: 'var(--status-err)' }} />
                                    ) : (
                                      <PenLine size={13} className="shrink-0" style={{ color: 'var(--accent)' }} />
                                    )}
                                    <span className="shrink-0" style={{ color: 'var(--text-muted)' }}>
                                      编辑了文件
                                    </span>
                                    {canOpen ? (
                                      <button
                                        type="button"
                                        onClick={() => onOpenFile(norm, workerReportWtId)}
                                        className="font-mono text-[11.5px] font-medium truncate hover:underline cursor-pointer text-left"
                                        style={{ color: 'var(--text-primary)' }}
                                        title={`点击预览 ${formatted.filePath}`}
                                      >
                                        {formatted.filePath}
                                      </button>
                                    ) : (
                                      <span className="font-mono text-[11.5px] font-medium truncate" style={{ color: 'var(--text-primary)' }}>
                                        {formatted.filePath}
                                      </span>
                                    )}
                                    {matchedDiff && (matchedDiff.additions > 0 || matchedDiff.deletions > 0) && (
                                      <span className="inline-flex items-center gap-1 font-mono text-[11px] shrink-0">
                                        {matchedDiff.additions > 0 && (
                                          <span style={{ color: 'var(--status-ok)' }}>+{matchedDiff.additions}</span>
                                        )}
                                        {matchedDiff.deletions > 0 && (
                                          <span style={{ color: 'var(--status-err)' }}>-{matchedDiff.deletions}</span>
                                        )}
                                      </span>
                                    )}
                                  </div>
                                );
                              }

                              // 5. Sub-Worker Delegation node (MArc multi-agent signature)
                              if (semKind === 'worker') {
                                const workerLabel = extractWorkerSpawnLabel(formatted?.command, formatted?.subtitle || st.name);
                                const workerOutOpen = !!expandedSubSteps[subKey];
                                return (
                                  <div key={subKey} className="space-y-1">
                                    <button
                                      type="button"
                                      onClick={() =>
                                        decodedOutput &&
                                        setExpandedSubSteps((prev) => ({ ...prev, [subKey]: !workerOutOpen }))
                                      }
                                      className={`w-full px-1 py-0.5 rounded-md flex items-center gap-2.5 text-left text-[12px] ${
                                        decodedOutput ? 'cursor-pointer hover:bg-[var(--bg-hover)]' : 'cursor-default'
                                      }`}
                                    >
                                      <span
                                        className={`w-2 h-2 rounded-full shrink-0 ${isRunningStep ? 'cove-pulse-ring' : ''}`}
                                        style={{
                                          background: isErrorStep
                                            ? 'var(--status-err-dot)'
                                            : isRunningStep
                                              ? 'var(--status-ok-dot)'
                                              : 'var(--status-ok-dot)',
                                          color: isErrorStep
                                            ? 'var(--status-err-dot)'
                                            : 'var(--status-ok-dot)',
                                        }}
                                      />
                                      <span className="shrink-0" style={{ color: 'var(--text-muted)' }}>
                                        派发子 Worker
                                      </span>
                                      <span className="font-mono font-medium truncate flex-1" style={{ color: 'var(--text-primary)' }}>
                                        {workerLabel}
                                      </span>
                                      {typeof st.elapsedSeconds === 'number' && st.elapsedSeconds > 0 && (
                                        <span className="font-mono text-[11px] shrink-0" style={{ color: 'var(--text-muted)' }}>
                                          {formatElapsedSeconds(st.elapsedSeconds)}
                                        </span>
                                      )}
                                      {decodedOutput &&
                                        (workerOutOpen ? (
                                          <ChevronDown size={12.5} style={{ color: 'var(--text-muted)' }} />
                                        ) : (
                                          <ChevronRight size={12.5} style={{ color: 'var(--text-muted)' }} />
                                        ))}
                                    </button>
                                    {decodedOutput && workerOutOpen && (
                                      <pre
                                        className="m-0 ml-6 px-3 py-2 rounded-lg border font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-words max-h-36 overflow-y-auto"
                                        style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)', color: 'var(--text-secondary)' }}
                                      >
                                        {decodedOutput}
                                      </pre>
                                    )}
                                  </div>
                                );
                              }

                              // 6. Terminal / Command node (Codex-style event row; command details stay collapsed)
                              if (semKind === 'command') {
                                const cmdText = (formatted?.command || formatted?.raw || st.name || '').trim();
                                const cmdLabel = isErrorStep ? '命令执行失败' : formatted?.subtitle?.trim() || (isRunningStep ? '正在运行命令' : '运行了命令');
                                const cmdOpen = expandedSubSteps[subKey] ?? isErrorStep;
                                const canExpand = !!cmdText || !!decodedOutput;
                                return (
                                  <div key={subKey} className="space-y-1">
                                    <button
                                      type="button"
                                      onClick={() =>
                                        canExpand &&
                                        setExpandedSubSteps((prev) => ({ ...prev, [subKey]: !cmdOpen }))
                                      }
                                      className={`w-full px-1 py-0.5 rounded-md flex items-center gap-2 text-left transition-colors ${
                                        canExpand ? 'cursor-pointer hover:bg-[var(--bg-hover)]' : 'cursor-default'
                                      }`}
                                      title={formatted?.subtitle || cmdText}
                                    >
                                      <TermIcon size={12.5} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                                      <span
                                        className="text-[12.5px] truncate flex-1"
                                        style={{ color: 'var(--text-secondary)' }}
                                      >
                                        {cmdLabel}
                                      </span>
                                      {typeof st.elapsedSeconds === 'number' && st.elapsedSeconds > 0 && (
                                        <span className="font-mono text-[11px] shrink-0" style={{ color: 'var(--text-muted)' }}>
                                          {formatElapsedSeconds(st.elapsedSeconds)}
                                        </span>
                                      )}
                                      {isRunningStep ? (
                                        <Loader2 size={12.5} className="animate-spin shrink-0" style={{ color: 'var(--accent)' }} />
                                      ) : isErrorStep ? (
                                        <AlertCircle size={12.5} className="shrink-0" style={{ color: 'var(--status-err)' }} />
                                      ) : (
                                        <Check size={12.5} className="shrink-0" style={{ color: 'var(--status-ok)' }} />
                                      )}
                                      {canExpand && (cmdOpen ? (
                                        <ChevronDown size={12} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                                      ) : (
                                        <ChevronRight size={12} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                                      ))}
                                    </button>
                                    {cmdOpen && (
                                      <div
                                        className="ml-6 px-3 py-2 rounded-lg border space-y-1.5"
                                        style={{ background: 'var(--code-bg)', borderColor: 'var(--border)' }}
                                      >
                                        {cmdText && (
                                          <pre
                                            className="m-0 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-words max-h-36 overflow-y-auto"
                                            style={{ color: 'var(--text-primary)' }}
                                          >
                                            {cmdText}
                                          </pre>
                                        )}
                                        {decodedOutput && (
                                          <pre
                                            className="m-0 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-words max-h-40 overflow-y-auto"
                                            style={{ color: isErrorStep ? 'var(--status-err)' : 'var(--text-muted)' }}
                                          >
                                            {decodedOutput}
                                          </pre>
                                        )}
                                      </div>
                                    )}
                                  </div>
                                );
                              }

                              // 7. Generic tool node (quiet compact single-line row, click to inspect output)
                              const genericDetail = formatted?.subtitle || formatted?.raw || formatted?.filePath || formatted?.pattern || '';
                              const genericOpen = !!expandedSubSteps[subKey];
                              return (
                                <div key={subKey} className="space-y-1">
                                  <button
                                    type="button"
                                    onClick={() =>
                                      decodedOutput &&
                                      setExpandedSubSteps((prev) => ({ ...prev, [subKey]: !genericOpen }))
                                    }
                                    className={`w-full flex items-center gap-2 text-[12px] py-0.5 text-left min-w-0 ${
                                      decodedOutput ? 'cursor-pointer hover:opacity-85' : 'cursor-default'
                                    }`}
                                  >
                                    {isRunningStep ? (
                                      <Loader2 size={12.5} className="animate-spin shrink-0" style={{ color: 'var(--accent)' }} />
                                    ) : isErrorStep ? (
                                      <AlertCircle size={12.5} className="shrink-0" style={{ color: 'var(--status-err)' }} />
                                    ) : (
                                      <Wrench size={12.5} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                                    )}
                                    <span className="font-mono text-[11.5px] font-medium shrink-0" style={{ color: 'var(--text-secondary)' }}>
                                      {st.name}
                                    </span>
                                    {genericDetail && (
                                      <span className="text-[11.5px] truncate flex-1" style={{ color: 'var(--text-muted)' }}>
                                        {genericDetail}
                                      </span>
                                    )}
                                    {decodedOutput &&
                                      (genericOpen ? (
                                        <ChevronDown size={12} className="ml-auto shrink-0" style={{ color: 'var(--text-muted)' }} />
                                      ) : (
                                        <ChevronRight size={12} className="ml-auto shrink-0" style={{ color: 'var(--text-muted)' }} />
                                      ))}
                                  </button>
                                  {decodedOutput && genericOpen && (
                                    <pre
                                      className="m-0 pl-3 border-l-2 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-words max-h-36 overflow-y-auto"
                                      style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                                    >
                                      {decodedOutput}
                                    </pre>
                                  )}
                                </div>
                              );
                            })}
                          </div>
                        )}
                      </div>
                    );
                  })}

                  {isLastStreaming && timelineBlocks.at(-1)?.kind === 'action_group' && !activeRunningStep && (
                    <div className="flex items-center gap-2 text-[12px]" style={{ color: 'var(--text-muted)' }}>
                      <Loader2 size={13} className="animate-spin shrink-0" />
                      <span>正在生成回复…</span>
                      <span className="font-mono">{runningMetaParts.join(' · ')}</span>
                    </div>
                  )}

                  {/* Document / Markdown Cards */}
                  {docCards.length > 0 && (
                    <div className="space-y-2 pt-1">
                      {docCards.map((doc) => (
                        <div
                          key={doc.path}
                          className="flex items-center justify-between gap-3 px-3.5 py-2.5 rounded-[10px] transition-colors"
                          style={{
                            background: 'var(--bg-elevated)',
                            boxShadow: 'var(--shadow-card)',
                          }}
                        >
                          <div className="flex items-center gap-3 min-w-0">
                            <span
                              className="w-8 h-8 rounded-lg flex items-center justify-center shrink-0"
                              style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                            >
                              <FileText size={15} />
                            </span>
                            <div className="min-w-0">
                              <div className="text-[13px] font-medium truncate" style={{ color: 'var(--text-primary)' }}>
                                {doc.name}
                              </div>
                              <div className="text-[11.5px] flex items-center gap-1.5 truncate" style={{ color: 'var(--text-muted)' }}>
                                <span>文档 · {doc.ext}</span>
                                <span>·</span>
                                <span className="font-mono truncate">{doc.path}</span>
                              </div>
                            </div>
                          </div>

                          <button
                            type="button"
                            onClick={() => onOpenFile(doc.path, workerReportWtId)}
                            className="px-3 py-1 rounded-[7px] text-[12px] font-medium shrink-0 cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                            style={{
                              background: 'var(--bg-surface)',
                              boxShadow: 'inset 0 0 0 1px var(--border)',
                              color: 'var(--text-primary)',
                            }}
                          >
                            打开
                          </button>
                        </div>
                      ))}
                    </div>
                  )}

                  {/* Per-turn Changed Files Summary Bar */}
                  {turnChanges.length > 0 && (
                    <div
                      className="rounded-[10px] overflow-hidden"
                      style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                    >
                      <div className="px-3 py-2 flex items-center justify-between gap-2">
                        <button
                          type="button"
                          onClick={() =>
                            setExpandedDiffTurn((prev) => ({ ...prev, [msg.id]: !prev[msg.id] }))
                          }
                          className="flex items-center gap-2 text-[12.5px] font-medium cursor-pointer flex-1 text-left"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          {diffBarOpen ? <ChevronDown size={13.5} /> : <ChevronRight size={13.5} />}
                          <span>
                            {turnChanges.length} 个文件已更改
                            {totalHunks > 0 ? ` · 共 ${totalHunks} 处修改` : ''}
                          </span>
                          {(totalAdd > 0 || totalDel > 0) && (
                            <span className="font-mono text-[11.5px] ml-1 inline-flex items-center gap-1.5">
                              {totalAdd > 0 && <span style={{ color: 'var(--status-ok)' }}>+{totalAdd}</span>}
                              {totalDel > 0 && <span style={{ color: 'var(--status-err)' }}>-{totalDel}</span>}
                            </span>
                          )}
                        </button>
                        <button
                          type="button"
                          onClick={() => onOpenDiff(turnChanges[0]?.path)}
                          className="text-[12px] font-medium px-2 py-0.5 rounded-md hover:bg-[var(--bg-hover)] cursor-pointer shrink-0 transition-colors"
                          style={{ color: 'var(--accent)' }}
                        >
                          审查 Diff →
                        </button>
                      </div>

                      {diffBarOpen && (
                        <div
                          className="px-2 pb-2 pt-1 border-t space-y-0.5 max-h-52 overflow-y-auto"
                          style={{ borderColor: 'var(--border)' }}
                        >
                          {turnChanges.map((fc) => (
                            <div
                              key={fc.path}
                              className="group flex items-center gap-1 rounded-md hover:bg-[var(--bg-hover)] px-2 py-1"
                            >
                              <button
                                type="button"
                                onClick={() => onOpenDiff(fc.path)}
                                className="flex-1 min-w-0 flex items-center justify-between gap-2 text-left text-[12px] font-mono cursor-pointer"
                                style={{ color: 'var(--text-primary)' }}
                                title="点击在 Diff 窗口查看此文件差异"
                              >
                                <span className="truncate">{fc.path}</span>
                                <span className="shrink-0 flex items-center gap-1.5 text-[11px]">
                                  {fc.hunks && fc.hunks > 0 ? (
                                    <span
                                      className="font-sans text-[10.5px] px-1.5 py-[0.5px] rounded-md"
                                      style={{ background: 'var(--bg-elevated)', color: 'var(--text-muted)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                                    >
                                      {fc.hunks} 处
                                    </span>
                                  ) : null}
                                  {fc.additions > 0 && <span style={{ color: 'var(--status-ok)' }}>+{fc.additions}</span>}
                                  {fc.deletions > 0 && <span style={{ color: 'var(--status-err)' }}>-{fc.deletions}</span>}
                                </span>
                              </button>
                              <button
                                type="button"
                                onClick={() => onOpenFile(fc.path)}
                                className="px-1.5 py-0.5 rounded text-[10.5px] opacity-0 group-hover:opacity-100 hover:bg-[var(--bg-active)] cursor-pointer shrink-0 transition-opacity"
                                style={{ color: 'var(--text-muted)' }}
                                title="预览源文件全文"
                              >
                                源码
                              </button>
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  {/* Clickable Option Cards, Non-blocking Next Steps, Worker Report Actions & Permission Approval Actions */}
                  {actions.length > 0 && !isLastStreaming && (() => {
                    const allNonBlocking = actions.every((a) => !!a.nonBlocking);
                    return (
                      <div className="pt-1 space-y-1.5">
                        {allNonBlocking && (
                          <div className="text-[11.5px] flex items-center gap-1.5 select-none" style={{ color: 'var(--text-muted)' }}>
                            <span>快捷下一步</span>
                            <span style={{ color: 'var(--text-faint)' }}>·</span>
                            <span>可直接点选，也可在下方自由输入</span>
                          </div>
                        )}
                        <div className="flex flex-wrap gap-2">
                          {actions.map((act) => {
                            const isOpenWorker = act.kind === 'open_worker';
                            const isNonBlocking = !!act.nonBlocking;
                            const isSelected = !isOpenWorker && chosenActionIds.includes(act.id);
                            const isDisabled = isOpenWorker
                              ? false
                              : isNonBlocking
                                ? isRunning
                                : isWorkerReport
                                  ? chosenActionIds.length > 0 || isRunning
                                  : chosenActionIds.length > 0 || isRunning || hasLaterUserReply;
                            const isPrimary = act.style === 'primary';
                            const isGhost = act.style === 'ghost';

                            return (
                              <button
                                key={act.id}
                                type="button"
                                disabled={isDisabled}
                                onClick={() => handleActionTrigger(msg, act)}
                                className={`min-h-8 h-auto py-1.5 inline-flex items-center gap-1.5 px-3 rounded-[9px] text-[12.5px] font-medium transition-all text-left leading-snug ${
                                  isDisabled
                                    ? 'cursor-default'
                                    : isNonBlocking
                                      ? 'cursor-pointer hover:bg-[var(--accent-soft)] hover:text-[var(--accent)]'
                                      : 'cursor-pointer hover:opacity-90'
                                }`}
                                style={
                                  isSelected
                                    ? {
                                        background: 'var(--accent-soft)',
                                        boxShadow: 'inset 0 0 0 1px var(--accent-border)',
                                        color: 'var(--accent)',
                                        opacity: isDisabled ? 0.65 : 1,
                                      }
                                    : isNonBlocking
                                      ? {
                                          background: 'var(--bg-surface)',
                                          boxShadow: 'inset 0 0 0 1px var(--border-strong)',
                                          color: 'var(--text-primary)',
                                          opacity: isDisabled ? 0.5 : 1,
                                        }
                                      : isPrimary
                                        ? {
                                            background: 'var(--ink-bg)',
                                            color: 'var(--ink-fg)',
                                            opacity: isDisabled ? 0.5 : 1,
                                          }
                                        : isGhost
                                          ? {
                                              background: 'transparent',
                                              color: 'var(--text-secondary)',
                                              opacity: isDisabled ? 0.5 : 1,
                                            }
                                          : {
                                              background: 'var(--bg-elevated)',
                                              boxShadow: 'var(--shadow-card)',
                                              color: 'var(--text-primary)',
                                              opacity: isDisabled ? 0.55 : 1,
                                            }
                                }
                                title={
                                  isNonBlocking
                                    ? `点击发送：「${act.replyText || act.label}」（非阻塞，随时可直接在输入框发言）`
                                    : act.description || act.replyText || act.label
                                }
                              >
                                {isSelected ? (
                                  <Check size={13} className="shrink-0" />
                                ) : isOpenWorker ? (
                                  <ArrowUpRight size={13.5} className="shrink-0" />
                                ) : act.kind === 'set_permission_and_reply' ? (
                                  <ShieldCheck size={13.5} className="shrink-0" />
                                ) : (
                                  <CornerDownRight size={12.5} className="shrink-0 opacity-65" />
                                )}
                                <span>{act.label}</span>
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    );
                  })()}

                  {/* Whisper-quiet Metadata Footer */}
                  {!isLastStreaming && (() => {
                    const speed = !isWorkerReport ? parseMessageSpeed(msg, cleanContent) : null;
                    return (
                      <div
                        className="pt-0.5 flex flex-wrap items-center gap-2 text-[11.5px]"
                        style={{ color: 'var(--text-muted)' }}
                      >
                        {msg.content && (
                          <button
                            type="button"
                            onClick={() => handleCopyMessage(msg)}
                            className="inline-flex items-center gap-1 p-1 -ml-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
                            style={{ color: copiedMsgId === msg.id ? 'var(--status-ok)' : 'var(--text-muted)' }}
                            title="复制回答内容"
                          >
                            {copiedMsgId === msg.id ? <Check size={12.5} /> : <Copy size={12.5} />}
                          </button>
                        )}
                        {msg.createdAt > 0 && <span>{formatTimestamp(msg.createdAt)}</span>}
                        {msg.model && (
                          <>
                            <span style={{ color: 'var(--text-faint)' }}>·</span>
                            <span className="font-mono text-[11px]">{msg.model}</span>
                          </>
                        )}
                        {msg.durationMs !== undefined && (
                          <>
                            <span style={{ color: 'var(--text-faint)' }}>·</span>
                            <span className="font-mono text-[11px] tabular-nums">{formatDuration(msg.durationMs)}</span>
                          </>
                        )}
                        {speed && (
                          <>
                            <span style={{ color: 'var(--text-faint)' }}>·</span>
                            <span
                              className="font-mono text-[11px] tabular-nums"
                              title={`输出 ${speed.estimated ? '~' : ''}${speed.outputTokens.toLocaleString()} tokens · 耗时 ${formatDuration(msg.durationMs)} · 速度 ${speed.estimated ? '~' : ''}${speed.tps.toFixed(1)} tok/s${speed.inputTokens > 0 ? ` · 输入 ${speed.inputTokens.toLocaleString()}` : ''}${speed.cacheTokens > 0 ? ` · 缓存 ${speed.cacheTokens.toLocaleString()}` : ''}`}
                            >
                              {speed.estimated ? '~' : ''}
                              {speed.tps >= 100 ? Math.round(speed.tps) : speed.tps.toFixed(1)} tok/s
                            </span>
                          </>
                        )}
                      </div>
                    );
                  })()}
                </article>
              );
            })}
            <div ref={bottomRef} />
          </div>
        )}
      </div>

      {/* Lightbox preview for attached images */}
      {previewImg && previewImg.url && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center p-6"
          style={{ background: 'rgba(15, 23, 42, 0.72)' }}
          onMouseDown={() => setPreviewImg(null)}
        >
          <div
            className="relative max-w-[90vw] max-h-[88vh] rounded-2xl overflow-hidden border"
            style={{ background: 'var(--bg-elevated)', borderColor: 'var(--border-strong)' }}
            onMouseDown={(e) => e.stopPropagation()}
          >
            <div
              className="px-3.5 py-2 flex items-center justify-between gap-4 border-b text-[12.5px]"
              style={{ borderColor: 'var(--border)' }}
            >
              <span className="font-medium truncate">{previewImg.name}</span>
              <button
                type="button"
                onClick={() => setPreviewImg(null)}
                className="p-1 rounded-md hover:bg-[var(--bg-hover)] cursor-pointer"
                style={{ color: 'var(--text-secondary)' }}
              >
                <X size={15} />
              </button>
            </div>
            <img
              src={previewImg.url}
              alt={previewImg.name}
              className="max-w-[85vw] max-h-[80vh] object-contain block"
            />
          </div>
        </div>
      )}
    </div>
  );
};
