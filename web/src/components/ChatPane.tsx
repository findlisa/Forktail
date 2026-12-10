import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  ArrowUpRight,
  Bot,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  CornerDownRight,
  Crown,
  FileCode2,
  FileText,
  Loader2,
  Search,
  ShieldCheck,
  Terminal as TermIcon,
  Wrench,
  X,
} from 'lucide-react';
import type {
  AdapterStatus,
  AttachmentItem,
  ChatMessage,
  FileChange,
  LiveProgress,
  MessageAction,
  Session,
  Step,
} from '../types';
import { MarkdownView } from './MarkdownView';

interface ChatPaneProps {
  session: Session;
  adapter?: AdapterStatus;
  messages: ChatMessage[];
  diffFiles: FileChange[];
  streamingMessageId?: string | null;
  liveProgress?: LiveProgress | null;
  onActionClick?: (session: Session, message: ChatMessage, action: MessageAction) => Promise<void> | void;
  onOpenFile: (relPath: string) => void;
  onOpenDiff: () => void;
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
    if (isHeartbeatId || isBareRunning) {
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

function isRelativeWorkspacePath(p: string): boolean {
  const clean = normalizeCandidatePath(p);
  if (!clean || clean.includes('://') || clean.startsWith('/') || /^[a-zA-Z]:\//.test(clean) || clean.includes('..')) {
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

function normalizeCandidatePath(raw: string): string {
  let p = raw.trim().replace(/^["'`(<]+|["'`>),.;:]+$/g, '');
  p = p.replace(/\\/g, '/');
  if (p.startsWith('./')) p = p.slice(2);
  return p;
}

function isLikelyRelativeDocPath(p: string): boolean {
  if (!p || p.includes('://') || p.startsWith('/') || /^[a-zA-Z]:\//.test(p) || p.includes('..')) {
    return false;
  }
  if (p.length > 180 || /\s/.test(p)) return false;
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

function extractTurnEditedFiles(steps: Step[], diffFiles: FileChange[], isLatestAssistant: boolean): FileChange[] {
  const diffMap = new Map(diffFiles.map((f) => [f.path.toLowerCase(), f]));
  const editedPaths = new Set<string>();
  const editTools = new Set(['write', 'edit', 'multiedit', 'filechange', 'notebookedit', 'write_file', 'edit_file']);
  const pathKeyRe = /"(?:file_path|path|target_file|filename)"\s*:\s*"([^"]+)"/gi;

  for (const st of steps) {
    const nameLower = (st.name || '').toLowerCase();
    if (!editTools.has(nameLower)) continue;
    const src = (st.input || '') + '\n' + (st.output || '');
    let m: RegExpExecArray | null;
    while ((m = pathKeyRe.exec(src)) !== null) {
      const clean = normalizeCandidatePath(m[1]);
      if (clean && !clean.startsWith('/') && !/^[a-zA-Z]:\//.test(clean)) {
        editedPaths.add(clean);
      }
    }
  }

  if (editedPaths.size > 0) {
    const list: FileChange[] = [];
    for (const p of editedPaths) {
      const matched = diffMap.get(p.toLowerCase());
      if (matched) {
        list.push(matched);
      } else {
        list.push({ path: p, status: 'M', additions: 0, deletions: 0, untracked: false });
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
  liveProgress,
  onActionClick,
  onOpenFile,
  onOpenDiff,
  onScrolledUpChange,
  scrollToBottomSignal,
}) => {
  const scrollRef = useRef<HTMLDivElement>(null);
  const bottomRef = useRef<HTMLDivElement>(null);
  const pinnedToBottomRef = useRef(true);

  const [clickedActions, setClickedActions] = useState<Record<string, string>>({});
  const [previewImg, setPreviewImg] = useState<AttachmentItem | null>(null);
  const [copiedMsgId, setCopiedMsgId] = useState<string | null>(null);
  const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({});
  const [expandedDiffTurn, setExpandedDiffTurn] = useState<Record<string, boolean>>({});
  const [nowMs, setNowMs] = useState<number>(() => Date.now());

  const isRunning = session.status === 'running' || session.status === 'starting';
  const isLead = session.role === 'lead';

  useEffect(() => {
    if (!isRunning) return;
    setNowMs(Date.now());
    const t = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [isRunning, session.id]);

  const handleScroll = useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    const isNearBottom = distFromBottom < 80;
    pinnedToBottomRef.current = isNearBottom;
    onScrolledUpChange?.(!isNearBottom);
  }, [onScrolledUpChange]);

  useEffect(() => {
    if (pinnedToBottomRef.current) {
      bottomRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
    }
  }, [
    messages.length,
    messages[messages.length - 1]?.content,
    messages[messages.length - 1]?.stepsJson,
    messages[messages.length - 1]?.actionsJson,
  ]);

  useEffect(() => {
    if (!scrollToBottomSignal) return;
    pinnedToBottomRef.current = true;
    bottomRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
    onScrolledUpChange?.(false);
  }, [scrollToBottomSignal, onScrolledUpChange]);

  useEffect(() => {
    pinnedToBottomRef.current = true;
    onScrolledUpChange?.(false);
  }, [session.id, onScrolledUpChange]);

  const handleActionTrigger = async (msg: ChatMessage, act: MessageAction) => {
    if (act.kind === 'open_worker') {
      await onActionClick?.(session, msg, act);
      return;
    }
    if (clickedActions[msg.id] || isRunning) return;
    setClickedActions((prev) => ({ ...prev, [msg.id]: act.id }));
    try {
      await onActionClick?.(session, msg, act);
    } catch {
      setClickedActions((prev) => {
        const next = { ...prev };
        delete next[msg.id];
        return next;
      });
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
    <div className="flex-1 min-w-0 min-h-0 flex flex-col" style={{ background: 'var(--bg-canvas)' }}>
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        className="flex-1 min-h-0 overflow-y-auto px-5 py-6"
      >
        {messages.length === 0 ? (
          <div className="h-full flex flex-col items-center justify-center text-center max-w-md mx-auto py-10">
            <div
              className="w-12 h-12 rounded-2xl flex items-center justify-center mb-3.5"
              style={{
                background: isLead ? 'rgba(217, 119, 6, 0.12)' : 'var(--accent-soft)',
                color: isLead ? '#b45309' : 'var(--accent)',
              }}
            >
              {isLead ? <Crown size={23} /> : adapter?.kind === 'shell' ? <TermIcon size={22} /> : <Bot size={22} />}
            </div>
            <div className="text-[16px] font-semibold mb-1.5" style={{ color: 'var(--text-primary)' }}>
              {isLead ? '项目主控 Agent' : session.title}
            </div>
            <div className="text-[13px] mb-3" style={{ color: 'var(--text-secondary)' }}>
              {adapter?.available
                ? `已就绪 · ${session.model || adapter.defaultModel || adapter.command}`
                : `未检测到命令 "${adapter?.command ?? session.adapterId}"，可在「设置」中配置路径或环境变量`}
            </div>
            <div className="text-[12.5px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
              {isLead
                ? '可直接提问、用 @ 引用项目文件，或让我为你拆分任务并派发多个隔离 Worktree 子 Worker 并行执行。'
                : '输入指令、输入 @ 引用工作区文件，或 Ctrl+V 粘贴 / 截取屏幕图片。Enter 发送 · Shift+Enter 换行'}
            </div>
          </div>
        ) : (
          <div className="max-w-[820px] mx-auto space-y-6 pb-4">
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
              const chosenActionId = clickedActions[msg.id];
              const hasLaterUserReply = messages.slice(idx + 1).some((m) => m.role === 'user');

              if (isSystem) {
                const openWorkerAction = actions.find((a) => a.kind === 'open_worker');
                const isFailed = msg.content.includes('执行失败');
                return (
                  <div key={msg.id} className="flex justify-center">
                    <div
                      className="inline-flex flex-wrap items-center gap-2 px-3.5 py-1.5 rounded-full border text-[12px]"
                      style={{
                        background: 'var(--bg-surface)',
                        borderColor: 'var(--border)',
                        color: 'var(--text-secondary)',
                      }}
                    >
                      <span
                        className="inline-flex items-center gap-1 font-semibold shrink-0"
                        style={{ color: isFailed ? '#dc2626' : '#059669' }}
                      >
                        <Check size={12.5} />
                        <span>Worker 完成回报</span>
                      </span>
                      <span className="break-words">{msg.content}</span>
                      {openWorkerAction && (
                        <button
                          type="button"
                          onClick={() => handleActionTrigger(msg, openWorkerAction)}
                          className="inline-flex items-center gap-0.5 px-2 py-0.5 rounded-full border text-[11px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] transition-colors shrink-0"
                          style={{
                            background: 'var(--bg-elevated)',
                            borderColor: 'var(--border-strong)',
                            color: 'var(--accent)',
                          }}
                        >
                          <span>查看 Worker</span>
                          <ArrowUpRight size={11} />
                        </button>
                      )}
                    </div>
                  </div>
                );
              }

              if (isUser) {
                const fileRefs = attachments.filter((a) => a.type === 'file_ref');
                const mediaAtts = attachments.filter((a) => a.type !== 'file_ref');

                return (
                  <div key={msg.id} className="flex justify-end">
                    <div
                      className="max-w-[82%] rounded-2xl rounded-tr-sm px-4 py-3 border"
                      style={{
                        background: 'var(--user-bubble)',
                        borderColor: 'var(--user-bubble-border)',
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
                              className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md border text-[12px] font-mono cursor-pointer hover:opacity-80 transition-opacity"
                              style={{
                                background: 'var(--bg-elevated)',
                                borderColor: 'var(--border-strong)',
                                color: 'var(--accent)',
                              }}
                              title={`点击预览 ${ref.path}`}
                            >
                              <FileCode2 size={12} />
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

                      {msg.content && (
                        <div className="whitespace-pre-wrap text-[14px] leading-[1.68] break-words">
                          {msg.content}
                        </div>
                      )}
                    </div>
                  </div>
                );
              }

              const cleanContent = sanitizeLegacyStreamNoise(msg.content || '');
              const docCards = !isLastStreaming && !isWorkerReport ? extractDocumentCards(steps, cleanContent) : [];
              const turnChanges =
                !isLastStreaming && !isWorkerReport
                  ? extractTurnEditedFiles(steps, diffFiles, idx === lastAssistantIdx)
                  : [];
              const totalAdd = turnChanges.reduce((acc, f) => acc + (f.additions || 0), 0);
              const totalDel = turnChanges.reduce((acc, f) => acc + (f.deletions || 0), 0);
              const diffBarOpen = !!expandedDiffTurn[msg.id];
              const visibleSteps = deduplicateVisibleSteps(steps);
              const stepsOpen = !!expandedSteps[msg.id];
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
              const runningSummaryText = (() => {
                const parts: string[] = [
                  activeToolName
                    ? `正在执行 ${activeToolName}`
                    : `${session.title} 正在思考与执行`,
                ];
                if (hasHeartbeat) {
                  parts.push('心跳正常');
                }
                parts.push(`已运行 ${formatElapsedSeconds(effectiveElapsedSec)}`);
                if (visibleSteps.length > 0) {
                  parts.push(`共 ${visibleSteps.length} 个步骤`);
                }
                return parts.join(' · ');
              })();

              return (
                <article
                  key={msg.id}
                  className={
                    isWorkerReport
                      ? 'w-full space-y-2.5 rounded-xl border px-4 py-3'
                      : 'w-full space-y-3'
                  }
                  style={
                    isWorkerReport
                      ? { background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }
                      : undefined
                  }
                >
                  {/* Default-collapsed sleek single-line step/heartbeat summary bar */}
                  {(isLastStreaming || visibleSteps.length > 0) && (
                    <div
                      className="rounded-xl border text-[12.5px] overflow-hidden"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                    >
                      {visibleSteps.length > 0 ? (
                        <button
                          type="button"
                          onClick={() =>
                            setExpandedSteps((prev) => ({ ...prev, [msg.id]: !prev[msg.id] }))
                          }
                          aria-expanded={stepsOpen}
                          data-testid="steps-summary-bar"
                          className="w-full px-3 py-2 cursor-pointer select-none flex items-center gap-2 font-medium text-left hover:bg-[var(--bg-hover)] transition-colors"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          {isLastStreaming ? (
                            <>
                              <span
                                className="w-2 h-2 rounded-full animate-pulse-dot shrink-0"
                                style={{ background: '#10b981' }}
                              />
                              <Loader2 size={13} className="animate-spin shrink-0" style={{ color: 'var(--accent)' }} />
                              <span className="truncate">{runningSummaryText}</span>
                            </>
                          ) : (
                            <>
                              <Check size={13.5} className="shrink-0" style={{ color: '#059669' }} />
                              <span className="truncate">{`已执行 ${visibleSteps.length} 个步骤`}</span>
                            </>
                          )}
                          {stepsOpen ? (
                            <ChevronDown size={13.5} className="ml-auto shrink-0 opacity-60" />
                          ) : (
                            <ChevronRight size={13.5} className="ml-auto shrink-0 opacity-60" />
                          )}
                        </button>
                      ) : (
                        <div
                          className="px-3 py-2 flex items-center gap-2 font-medium"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          <span
                            className="w-2 h-2 rounded-full animate-pulse-dot shrink-0"
                            style={{ background: '#10b981' }}
                          />
                          <Loader2 size={13} className="animate-spin shrink-0" style={{ color: 'var(--accent)' }} />
                          <span className="truncate">{runningSummaryText}</span>
                        </div>
                      )}

                      {visibleSteps.length > 0 && stepsOpen && (
                        <div
                          className="px-3 pb-2.5 pt-2 space-y-1.5 border-t"
                          style={{ borderColor: 'var(--border)' }}
                        >
                          {visibleSteps.map((st, sIdx) => {
                            const formatted = formatStepInput(st);
                            const decodedOutput = st.output ? decodeHtmlUnicodeEscapes(st.output) : '';
                            return (
                              <div
                                key={st.id || sIdx}
                                className="rounded-lg px-2.5 py-2 text-[11.5px] border"
                                style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border)' }}
                              >
                                <div className="flex items-center justify-between gap-2 font-mono">
                                  <span className="font-semibold flex items-center gap-1.5" style={{ color: 'var(--text-primary)' }}>
                                    <Wrench size={11.5} className="opacity-65 shrink-0" />
                                    <span>{st.name}</span>
                                  </span>
                                  <span className="inline-flex items-center gap-1.5 shrink-0">
                                    {typeof st.elapsedSeconds === 'number' && st.elapsedSeconds > 0 && (
                                      <span className="text-[10.5px]" style={{ color: 'var(--text-muted)' }}>
                                        {formatElapsedSeconds(st.elapsedSeconds)}
                                      </span>
                                    )}
                                    <span
                                      className="text-[10.5px] px-1.5 py-0.2 rounded"
                                      style={{
                                        color:
                                          st.status === 'error'
                                            ? '#dc2626'
                                            : st.status === 'running'
                                              ? 'var(--accent)'
                                              : '#059669',
                                      }}
                                    >
                                      {st.status}
                                    </span>
                                  </span>
                                </div>
                                {formatted && (
                                  <div className="mt-1.5 space-y-1">
                                    {formatted.subtitle && (
                                      <div
                                        className="text-[11.5px] font-sans leading-snug"
                                        style={{ color: 'var(--text-secondary)' }}
                                      >
                                        {formatted.subtitle}
                                      </div>
                                    )}
                                    {formatted.command && (
                                      <pre
                                        className="rounded-md px-2.5 py-1.5 font-mono text-[11.5px] whitespace-pre-wrap break-words leading-relaxed max-h-40 overflow-y-auto m-0"
                                        style={{
                                          background: 'var(--bg-surface)',
                                          color: 'var(--text-primary)',
                                        }}
                                      >
                                        {formatted.command}
                                      </pre>
                                    )}
                                    {formatted.filePath && (
                                      <div className="flex items-center flex-wrap gap-1.5 font-mono text-[11.5px]">
                                        {isRelativeWorkspacePath(formatted.filePath) ? (
                                          <button
                                            type="button"
                                            onClick={() => onOpenFile(normalizeCandidatePath(formatted.filePath!))}
                                            className="inline-flex items-center gap-1 text-left hover:underline cursor-pointer break-all"
                                            style={{ color: 'var(--accent)' }}
                                          >
                                            <FileCode2 size={12} className="shrink-0" />
                                            <span>{formatted.filePath}</span>
                                          </button>
                                        ) : (
                                          <span
                                            className="inline-flex items-center gap-1 break-all"
                                            style={{ color: 'var(--text-secondary)' }}
                                          >
                                            <FileCode2 size={12} className="shrink-0 opacity-75" />
                                            <span>{formatted.filePath}</span>
                                          </span>
                                        )}
                                        {formatted.meta && (
                                          <span
                                            className="text-[10.5px] px-1.5 py-0.2 rounded"
                                            style={{ background: 'var(--bg-surface)', color: 'var(--text-muted)' }}
                                          >
                                            {formatted.meta}
                                          </span>
                                        )}
                                      </div>
                                    )}
                                    {formatted.pattern && (
                                      <div className="flex items-center flex-wrap gap-1.5 font-mono text-[11.5px]">
                                        <span
                                          className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded break-all"
                                          style={{ background: 'var(--bg-surface)', color: 'var(--text-primary)' }}
                                        >
                                          <Search size={11} className="shrink-0 opacity-75" />
                                          <span>{formatted.pattern}</span>
                                        </span>
                                        {formatted.meta && (
                                          <span className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                                            {formatted.meta}
                                          </span>
                                        )}
                                      </div>
                                    )}
                                    {formatted.raw && (
                                      <div
                                        className="font-mono whitespace-pre-wrap break-words opacity-85 max-h-28 overflow-y-auto"
                                        style={{ color: 'var(--text-secondary)' }}
                                      >
                                        {formatted.raw}
                                      </div>
                                    )}
                                  </div>
                                )}
                                {decodedOutput && (
                                  <div
                                    className="mt-1.5 pt-1.5 border-t font-mono whitespace-pre-wrap break-words max-h-32 overflow-y-auto"
                                    style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                                  >
                                    {decodedOutput}
                                  </div>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </div>
                  )}

                  {/* Clean, borderless assistant prose directly on the canvas */}
                  {cleanContent ? (
                    <div className="px-0.5">
                      <MarkdownView content={cleanContent} />
                    </div>
                  ) : isLastStreaming ? (
                    <div className="text-[13px] italic px-0.5" style={{ color: 'var(--text-muted)' }}>
                      正在等待输出...
                    </div>
                  ) : null}

                  {/* Document / Markdown Cards */}
                  {docCards.length > 0 && (
                    <div className="space-y-2 pt-1">
                      {docCards.map((doc) => (
                        <div
                          key={doc.path}
                          className="flex items-center justify-between gap-3 px-3.5 py-2.5 rounded-xl border transition-colors"
                          style={{
                            background: 'var(--bg-elevated)',
                            borderColor: 'var(--border)',
                            boxShadow: '0 1px 2px rgba(15, 23, 42, 0.03)',
                          }}
                        >
                          <div className="flex items-center gap-3 min-w-0">
                            <span
                              className="w-8 h-8 rounded-lg flex items-center justify-center shrink-0"
                              style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                            >
                              <FileText size={16} />
                            </span>
                            <div className="min-w-0">
                              <div className="text-[13.5px] font-medium truncate" style={{ color: 'var(--text-primary)' }}>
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
                            onClick={() => onOpenFile(doc.path)}
                            className="px-3 py-1 rounded-lg border text-[12px] font-medium shrink-0 cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                            style={{
                              background: 'var(--bg-canvas)',
                              borderColor: 'var(--border-strong)',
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
                      className="rounded-xl border overflow-hidden"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                    >
                      <div className="px-3 py-2 flex items-center justify-between gap-2">
                        <button
                          type="button"
                          onClick={() =>
                            setExpandedDiffTurn((prev) => ({ ...prev, [msg.id]: !prev[msg.id] }))
                          }
                          className="flex items-center gap-1.5 text-[12.5px] font-medium cursor-pointer flex-1 text-left"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          {diffBarOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                          <span>{turnChanges.length} 个文件已更改</span>
                          {(totalAdd > 0 || totalDel > 0) && (
                            <span className="font-mono text-[12px] ml-1 inline-flex items-center gap-1.5">
                              {totalAdd > 0 && <span style={{ color: '#059669' }}>+{totalAdd}</span>}
                              {totalDel > 0 && <span style={{ color: '#dc2626' }}>-{totalDel}</span>}
                            </span>
                          )}
                        </button>
                        <button
                          type="button"
                          onClick={onOpenDiff}
                          className="text-[11.5px] font-medium px-2 py-0.5 rounded-md hover:bg-[var(--bg-hover)] cursor-pointer"
                          style={{ color: 'var(--accent)' }}
                        >
                          查看 Diff
                        </button>
                      </div>

                      {diffBarOpen && (
                        <div className="px-3 pb-2 pt-1 border-t space-y-1" style={{ borderColor: 'var(--border)' }}>
                          {turnChanges.map((fc) => (
                            <button
                              key={fc.path}
                              type="button"
                              onClick={() => onOpenFile(fc.path)}
                              className="w-full flex items-center justify-between gap-2 px-2 py-1 rounded-lg hover:bg-[var(--bg-hover)] text-left text-[12px] font-mono cursor-pointer"
                              style={{ color: 'var(--text-primary)' }}
                            >
                              <span className="truncate">{fc.path}</span>
                              <span className="shrink-0 flex items-center gap-1 text-[11px]">
                                {fc.additions > 0 && <span style={{ color: '#059669' }}>+{fc.additions}</span>}
                                {fc.deletions > 0 && <span style={{ color: '#dc2626' }}>-{fc.deletions}</span>}
                              </span>
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  {/* Clickable Option Cards, Worker Report Actions & Permission Approval Actions */}
                  {actions.length > 0 && !isLastStreaming && (
                    <div className="pt-1 flex flex-wrap gap-2">
                      {actions.map((act) => {
                        const isOpenWorker = act.kind === 'open_worker';
                        const isSelected = !isOpenWorker && chosenActionId === act.id;
                        const isDisabled = isOpenWorker
                          ? false
                          : isWorkerReport
                            ? !!chosenActionId || isRunning
                            : !!chosenActionId || isRunning || hasLaterUserReply;
                        const isPrimary = act.style === 'primary';
                        const isGhost = act.style === 'ghost';

                        return (
                          <button
                            key={act.id}
                            type="button"
                            disabled={isDisabled}
                            onClick={() => handleActionTrigger(msg, act)}
                            className={`inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-[12.5px] font-medium border transition-all text-left ${
                              isDisabled ? 'cursor-default' : 'cursor-pointer hover:-translate-y-[0.5px]'
                            }`}
                            style={
                              isSelected
                                ? {
                                    background: 'var(--accent-soft)',
                                    borderColor: 'var(--accent)',
                                    color: 'var(--accent)',
                                  }
                                : isPrimary
                                  ? {
                                      background: 'var(--accent)',
                                      borderColor: 'var(--accent)',
                                      color: '#ffffff',
                                      opacity: isDisabled ? 0.55 : 1,
                                      boxShadow: isDisabled ? 'none' : '0 2px 6px rgba(37, 99, 235, 0.22)',
                                    }
                                  : isGhost
                                    ? {
                                        background: 'transparent',
                                        borderColor: 'var(--border)',
                                        color: 'var(--text-secondary)',
                                        opacity: isDisabled ? 0.5 : 1,
                                      }
                                    : {
                                        background: 'var(--bg-elevated)',
                                        borderColor: 'var(--border-strong)',
                                        color: 'var(--text-primary)',
                                        opacity: isDisabled ? 0.55 : 1,
                                      }
                            }
                            title={act.description || act.replyText || act.label}
                          >
                            {isSelected ? (
                              <Check size={14} className="shrink-0" />
                            ) : isOpenWorker ? (
                              <ArrowUpRight size={14} className="shrink-0" />
                            ) : act.kind === 'set_permission_and_reply' ? (
                              <ShieldCheck size={14} className="shrink-0" />
                            ) : act.kind === 'switch_terminal' ? (
                              <TermIcon size={14} className="shrink-0" />
                            ) : (
                              <CornerDownRight size={13} className="shrink-0 opacity-75" />
                            )}
                            <span>{act.label}</span>
                          </button>
                        );
                      })}
                    </div>
                  )}

                  {/* Minimal message footer: copy + MM/DD HH:mm + model & duration */}
                  {!isLastStreaming && (
                    <div
                      className="pt-0.5 flex flex-wrap items-center gap-2.5 text-[11.5px]"
                      style={{ color: 'var(--text-muted)' }}
                    >
                      {msg.content && (
                        <button
                          type="button"
                          onClick={() => handleCopyMessage(msg)}
                          className="inline-flex items-center gap-1 px-1.5 py-0.5 -ml-1.5 rounded-md hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
                          style={{ color: copiedMsgId === msg.id ? '#059669' : 'var(--text-muted)' }}
                          title="复制回答内容"
                        >
                          {copiedMsgId === msg.id ? <Check size={12.5} /> : <Copy size={12.5} />}
                        </button>
                      )}
                      {msg.createdAt > 0 && <span>{formatTimestamp(msg.createdAt)}</span>}
                      {(msg.model || msg.durationMs !== undefined) && (
                        <span className="font-mono text-[11px]">
                          {[msg.model, msg.durationMs !== undefined ? formatDuration(msg.durationMs) : '']
                            .filter(Boolean)
                            .join(' · ')}
                        </span>
                      )}
                    </div>
                  )}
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
