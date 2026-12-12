import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowUp,
  AtSign,
  BookOpen,
  Camera,
  Check,
  FileCode2,
  FileText,
  Loader2,
  Minimize2,
  Paperclip,
  Plus,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Slash,
  Square,
  X,
} from 'lucide-react';
import { api, getAdapterDisplayDefault, getAdapterModelInfos } from '../api';
import type {
  AdapterStatus,
  AttachmentItem,
  ChatMessage,
  EffortLevel,
  MessageUsage,
  PermissionMode,
  Session,
  WorkspaceFileEntry,
} from '../types';
import {
  detectMentionAtCursor,
  filterMentionFiles,
  renderHighlightedMatch,
  type MentionCategory,
  type MentionToken,
} from './mentionUtils';
import {
  CONTEXT_WINDOW_OPTIONS,
  DEFAULT_CONTEXT_WINDOW,
  ModelPickerPopover,
} from './ModelPickerPopover';
import {
  detectSlashAtCursor,
  filterSlashCommands,
  parseLeadingSlashCommand,
  type SlashCommandDef,
  type SlashToken,
} from './slashCommands';
import { ActiveSlashPill, SlashCommandPopover } from './SlashCommandPopover';

interface ChatComposerProps {
  session: Session;
  worktreeId: string | null;
  repoId: string | null;
  adapters: AdapterStatus[];
  activeAdapter?: AdapterStatus;
  leadDisplayName?: string;
  messages: ChatMessage[];
  prompt: string;
  onPromptChange: (val: string) => void;
  attachments: AttachmentItem[];
  uploading: boolean;
  onUploadFiles: (files: File[]) => Promise<void>;
  onAddFileRef: (entry: WorkspaceFileEntry) => void;
  onRemoveAttachment: (id: string) => void;
  onPermissionChange: (mode: PermissionMode) => void;
  onEffortChange: (effort: EffortLevel) => void;
  onModelChange: (model: string) => void;
  onAdapterChange: (adapterId: string) => void;
  onRefreshModels?: () => Promise<unknown>;
  onContextWindowChange: (contextWindow: number) => void;
  onCompactContext?: () => void;
  compacting?: boolean;
  onOpenLeadMemory?: () => void;
  onOpenFile?: (relPath: string) => void;
  onNotify: (msg: string) => void;
  sending: boolean;
  isRunning: boolean;
  onSend: () => void;
  onStop: () => void;
  textareaRef: React.RefObject<HTMLDivElement | null>;
}

const PERMISSION_OPTIONS: {
  value: PermissionMode;
  label: string;
  tag: string;
  desc: string;
  color: string;
}[] = [
  {
    value: 'default',
    label: '默认询问',
    tag: 'Default',
    desc: '遵循 CLI 默认策略，敏感操作需确认',
    color: 'var(--text-secondary)',
  },
  {
    value: 'acceptEdits',
    label: '允许改文件',
    tag: 'AcceptEdits',
    desc: '自动放行文件编辑，拦截危险命令',
    color: 'var(--status-ok)',
  },
  {
    value: 'plan',
    label: '只读规划',
    tag: 'Plan',
    desc: '仅读取分析代码，不修改文件也不执行命令',
    color: 'var(--accent)',
  },
  {
    value: 'bypassPermissions',
    label: '全部放行含 Bash',
    tag: 'Bypass',
    desc: '允许编辑文件与直接执行 Bash / 终端命令',
    color: 'var(--status-warn)',
  },
];

const CONTEXT_WINDOW_PRESETS = CONTEXT_WINDOW_OPTIONS;

export function defaultContextWindowForModel(model: string, adapterKind?: string): number {
  const m = (model || '').toLowerCase();
  if (m.includes('[1m]') || m.includes('gemini') || adapterKind === 'gemini') return 1_000_000;
  if (m.includes('claude') || adapterKind === 'claude') return 200_000;
  if (m.includes('deepseek-reasoner')) return 64_000;
  if (m.includes('deepseek') || adapterKind === 'claude-deepseek') return 128_000;
  if (adapterKind === 'codebuddy') return 200_000;
  if (adapterKind === 'opencode') return 200_000;
  if (adapterKind === 'trae') return 128_000;
  if (m.includes('gpt-5') || m.includes('gpt-6') || m.includes('codex') || adapterKind === 'codex') return 200_000;
  return 128_000;
}

function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(n % 1_000_000 === 0 ? 0 : 1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(n >= 100_000 ? 0 : 1)}K`;
  return String(n);
}

const ATT_TOKEN_RE = /\[(图片|文件)\s*#(\d+)\]/g;

const IMG_ICON_SVG =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="3" rx="2" ry="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/></svg>';
const FILE_ICON_SVG =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/></svg>';

function createAttChipElement(kind: string, num: number): HTMLSpanElement {
  const token = `[${kind} #${num}]`;
  const span = document.createElement('span');
  span.contentEditable = 'false';
  span.dataset.attToken = token;
  span.className = 'cove-img-chip';
  span.innerHTML = `${kind === '图片' ? IMG_ICON_SVG : FILE_ICON_SVG}<span>${kind} #${num}</span>`;
  return span;
}

function renderPromptIntoEditor(root: HTMLElement, text: string) {
  root.innerHTML = '';
  if (!text) return;
  const lines = text.split('\n');
  lines.forEach((line, lineIdx) => {
    if (lineIdx > 0) {
      root.appendChild(document.createElement('br'));
    }
    ATT_TOKEN_RE.lastIndex = 0;
    let last = 0;
    let m: RegExpExecArray | null;
    while ((m = ATT_TOKEN_RE.exec(line)) !== null) {
      if (m.index > last) {
        root.appendChild(document.createTextNode(line.slice(last, m.index)));
      }
      root.appendChild(createAttChipElement(m[1], Number.parseInt(m[2], 10)));
      last = m.index + m[0].length;
    }
    if (last < line.length) {
      root.appendChild(document.createTextNode(line.slice(last)));
    }
  });
}

function serializeEditor(root: HTMLElement): string {
  let out = '';
  const walk = (node: Node) => {
    if (node.nodeType === Node.TEXT_NODE) {
      out += (node.textContent || '').replace(/\u00A0/g, ' ');
      return;
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return;
    const el = node as HTMLElement;
    if (el.dataset.attToken) {
      out += el.dataset.attToken;
      return;
    }
    if (el.tagName === 'BR') {
      out += '\n';
      return;
    }
    const isBlock = el.tagName === 'DIV' || el.tagName === 'P';
    if (isBlock && out.length > 0 && !out.endsWith('\n')) {
      out += '\n';
    }
    el.childNodes.forEach(walk);
  };
  root.childNodes.forEach(walk);
  // Browsers often keep a lone trailing <br> in empty contentEditable elements.
  if (out === '\n' && !root.querySelector('[data-att-token]') && (root.textContent || '') === '') {
    return '';
  }
  return out;
}

function getEditorCaretOffset(root: HTMLElement): number {
  const sel = window.getSelection();
  if (!sel || sel.rangeCount === 0 || !root.contains(sel.focusNode)) {
    return serializeEditor(root).length;
  }
  const range = sel.getRangeAt(0);
  const pre = document.createRange();
  pre.selectNodeContents(root);
  pre.setEnd(range.endContainer, range.endOffset);
  const frag = pre.cloneContents();
  const tmp = document.createElement('div');
  tmp.appendChild(frag);
  return serializeEditor(tmp).length;
}

function setEditorCaretOffset(root: HTMLElement, targetOffset: number) {
  const sel = window.getSelection();
  if (!sel) return;
  let remaining = Math.max(0, targetOffset);

  const place = (parent: Node): boolean => {
    const children = Array.from(parent.childNodes);
    for (let i = 0; i < children.length; i++) {
      const node = children[i];
      if (node.nodeType === Node.TEXT_NODE) {
        const len = (node.textContent || '').length;
        if (remaining <= len) {
          const r = document.createRange();
          r.setStart(node, remaining);
          r.collapse(true);
          sel.removeAllRanges();
          sel.addRange(r);
          return true;
        }
        remaining -= len;
      } else if (node.nodeType === Node.ELEMENT_NODE) {
        const el = node as HTMLElement;
        if (el.dataset.attToken) {
          const len = el.dataset.attToken.length;
          if (remaining <= len) {
            const r = document.createRange();
            if (remaining === 0) r.setStartBefore(el);
            else r.setStartAfter(el);
            r.collapse(true);
            sel.removeAllRanges();
            sel.addRange(r);
            return true;
          }
          remaining -= len;
        } else if (el.tagName === 'BR') {
          if (remaining <= 1) {
            const r = document.createRange();
            if (remaining === 0) r.setStartBefore(el);
            else r.setStartAfter(el);
            r.collapse(true);
            sel.removeAllRanges();
            sel.addRange(r);
            return true;
          }
          remaining -= 1;
        } else if (place(el)) {
          return true;
        }
      }
    }
    return false;
  };

  if (!place(root)) {
    const r = document.createRange();
    r.selectNodeContents(root);
    r.collapse(false);
    sel.removeAllRanges();
    sel.addRange(r);
  }
}

export const ChatComposer: React.FC<ChatComposerProps> = ({
  session,
  worktreeId,
  repoId,
  adapters,
  activeAdapter,
  leadDisplayName = 'Lead',
  messages,
  prompt,
  onPromptChange,
  attachments,
  uploading,
  onUploadFiles,
  onAddFileRef,
  onRemoveAttachment,
  onPermissionChange,
  onEffortChange,
  onModelChange,
  onAdapterChange,
  onRefreshModels,
  onContextWindowChange,
  onCompactContext,
  compacting = false,
  onOpenLeadMemory,
  onOpenFile,
  onNotify,
  sending,
  isRunning,
  onSend,
  onStop,
  textareaRef,
}) => {
  const [plusOpen, setPlusOpen] = useState(false);
  const [permOpen, setPermOpen] = useState(false);
  const [modelOpen, setModelOpen] = useState(false);
  const [contextOpen, setContextOpen] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const [capturing, setCapturing] = useState(false);

  // @ File mention & / Slash command autocomplete state
  const [mention, setMention] = useState<MentionToken | null>(null);
  const [mentionFiles, setMentionFiles] = useState<WorkspaceFileEntry[]>([]);
  const [mentionLoading, setMentionLoading] = useState(false);
  const [mentionCategory, setMentionCategory] = useState<MentionCategory>('all');
  const [mentionIdx, setMentionIdx] = useState(0);
  const [slashToken, setSlashToken] = useState<SlashToken | null>(null);
  const [slashIdx, setSlashIdx] = useState(0);

  const filteredMentionFiles = useMemo(
    () => filterMentionFiles(mentionFiles, mentionCategory),
    [mentionFiles, mentionCategory],
  );
  const filteredSlashCommands = useMemo(
    () => (slashToken ? filterSlashCommands(slashToken.query) : []),
    [slashToken],
  );
  const activeSlashCmd = useMemo(() => {
    if (slashToken) return null;
    const parsed = parseLeadingSlashCommand(prompt);
    return parsed ? parsed : null;
  }, [prompt, slashToken]);

  const fileInputRef = useRef<HTMLInputElement>(null);
  const plusRef = useRef<HTMLDivElement>(null);
  const permRef = useRef<HTMLDivElement>(null);
  const contextRef = useRef<HTMLDivElement>(null);
  const isComposingRef = useRef(false);
  const lastDomPromptRef = useRef<string>('');
  const prevSessionIdRef = useRef<string>(session.id);
  const prevMediaIdsRef = useRef<string[]>([]);

  const permMode: PermissionMode = session.permissionMode || 'default';
  const effort: EffortLevel = session.effort || 'medium';
  const isLead = session.role === 'lead';

  const fileRefAttachments = useMemo(
    () => attachments.filter((a) => a.type === 'file_ref'),
    [attachments],
  );
  const mediaAttachments = useMemo(
    () => attachments.filter((a) => a.type !== 'file_ref'),
    [attachments],
  );

  // Sync external prompt changes (e.g. cleared after send, @mention select, chip insert) into contentEditable
  useEffect(() => {
    const el = textareaRef.current;
    if (!el || isComposingRef.current) return;
    if (prompt === lastDomPromptRef.current) return;
    renderPromptIntoEditor(el, prompt);
    lastDomPromptRef.current = prompt;
  }, [prompt, textareaRef]);

  const applyPromptWithCaret = useCallback(
    (nextText: string, nextCursor: number) => {
      const el = textareaRef.current;
      lastDomPromptRef.current = nextText;
      onPromptChange(nextText);
      if (el) {
        renderPromptIntoEditor(el, nextText);
        el.focus();
        setEditorCaretOffset(el, nextCursor);
      }
    },
    [onPromptChange, textareaRef],
  );

  const insertAttachmentToken = useCallback(
    (kind: '图片' | '文件', num: number) => {
      const el = textareaRef.current;
      const curText = el ? serializeEditor(el) : prompt;
      const cursor = el && document.activeElement === el ? getEditorCaretOffset(el) : curText.length;
      const before = curText.slice(0, cursor);
      const after = curText.slice(cursor);
      const token = `[${kind} #${num}]`;
      const leadSpace = before.length > 0 && !/[\s\n]$/.test(before) ? ' ' : '';
      const trailSpace = after.length === 0 || !/^[\s\n]/.test(after) ? ' ' : '';
      const inserted = `${leadSpace}${token}${trailSpace}`;
      const nextText = before + inserted + after;
      const nextCursor = before.length + inserted.length;
      applyPromptWithCaret(nextText, nextCursor);
    },
    [applyPromptWithCaret, prompt, textareaRef],
  );

  // Auto-insert inline [图片 #N] chip when new image/file attachments are added in the current session
  useEffect(() => {
    const curIds = mediaAttachments.map((a) => a.id);
    if (prevSessionIdRef.current !== session.id) {
      prevSessionIdRef.current = session.id;
      prevMediaIdsRef.current = curIds;
      return;
    }
    const prevSet = new Set(prevMediaIdsRef.current);
    const addedTokens: string[] = [];
    mediaAttachments.forEach((att, idx) => {
      if (!prevSet.has(att.id)) {
        const kind = (att.mimeType || '').startsWith('image/') ? '图片' : '文件';
        const tok = `[${kind} #${idx + 1}]`;
        if (!prompt.includes(tok)) {
          addedTokens.push(tok);
        }
      }
    });
    prevMediaIdsRef.current = curIds;

    if (addedTokens.length > 0) {
      const el = textareaRef.current;
      const curText = el ? serializeEditor(el) : prompt;
      const cursor = el && document.activeElement === el ? getEditorCaretOffset(el) : curText.length;
      const before = curText.slice(0, cursor);
      const after = curText.slice(cursor);
      const leadSpace = before.length > 0 && !/[\s\n]$/.test(before) ? ' ' : '';
      const joined = addedTokens.join(' ');
      const trailSpace = after.length === 0 || !/^[\s\n]/.test(after) ? ' ' : '';
      const inserted = `${leadSpace}${joined}${trailSpace}`;
      applyPromptWithCaret(before + inserted + after, before.length + inserted.length);
    }
  }, [mediaAttachments, session.id, prompt, applyPromptWithCaret, textareaRef]);

  const handleRemoveMediaAttachment = (attId: string, removedNum: number) => {
    const el = textareaRef.current;
    const curText = el ? serializeEditor(el) : prompt;
    // Remove tokens referencing removedNum and shift higher #N down by 1 so chips stay aligned
    let next = curText.replace(new RegExp(`\\s?\\[(图片|文件)\\s*#${removedNum}\\]`, 'g'), '');
    next = next.replace(ATT_TOKEN_RE, (_m, kind: string, rawNum: string) => {
      const n = Number.parseInt(rawNum, 10);
      if (n > removedNum) return `[${kind} #${n - 1}]`;
      return `[${kind} #${n}]`;
    });
    next = next.replace(/ {2,}/g, ' ');
    if (next !== curText) {
      lastDomPromptRef.current = next;
      onPromptChange(next);
      if (el) {
        renderPromptIntoEditor(el, next);
      }
    }
    onRemoveAttachment(attId);
  };

  // Close popovers on outside click
  useEffect(() => {
    if (!plusOpen && !permOpen && !contextOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (plusOpen && plusRef.current && !plusRef.current.contains(target)) {
        setPlusOpen(false);
      }
      if (permOpen && permRef.current && !permRef.current.contains(target)) {
        setPermOpen(false);
      }
      if (contextOpen && contextRef.current && !contextRef.current.contains(target)) {
        setContextOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      setPlusOpen(false);
      setPermOpen(false);
      setContextOpen(false);
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [plusOpen, permOpen, contextOpen]);

  // Fetch workspace files whenever @mention query changes
  useEffect(() => {
    if (!mention) {
      setMentionFiles([]);
      setMentionLoading(false);
      return;
    }
    let cancelled = false;
    setMentionLoading(true);
    const timer = window.setTimeout(() => {
      const fetcher =
        isLead && repoId
          ? api.searchRepoFiles(repoId, mention.query)
          : worktreeId
            ? api.searchWorktreeFiles(worktreeId, mention.query)
            : repoId
              ? api.searchRepoFiles(repoId, mention.query)
              : Promise.resolve([]);

      fetcher
        .then((list) => {
          if (!cancelled) {
            setMentionFiles(list);
            setMentionIdx(0);
          }
        })
        .catch(() => {
          if (!cancelled) setMentionFiles([]);
        })
        .finally(() => {
          if (!cancelled) setMentionLoading(false);
        });
    }, 80);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [mention?.query, isLead, repoId, worktreeId]);

  const selectMentionFile = useCallback(
    (entry: WorkspaceFileEntry) => {
      onAddFileRef(entry);
      if (mention) {
        const before = prompt.slice(0, mention.start);
        const after = prompt.slice(mention.end);
        const nextText = (before + after).replace(/ {2,}/g, ' ');
        const nextCursor = Math.min(before.length, nextText.length);
        applyPromptWithCaret(nextText, nextCursor);
      }
      setMention(null);
    },
    [mention, onAddFileRef, prompt, applyPromptWithCaret],
  );

  const selectSlashCommand = useCallback(
    (cmd: SlashCommandDef) => {
      const el = textareaRef.current;
      const curText = el ? serializeEditor(el) : prompt;
      const start = slashToken ? slashToken.start : 0;
      const end = slashToken ? slashToken.end : 0;
      const before = curText.slice(0, start);
      const after = curText.slice(end).replace(/^[ \t]+/, '');
      const inserted = `/${cmd.id} `;
      const nextText = before + inserted + after;
      applyPromptWithCaret(nextText, before.length + inserted.length);
      setSlashToken(null);
      setSlashIdx(0);
    },
    [slashToken, prompt, textareaRef, applyPromptWithCaret],
  );

  const handleClearActiveSlash = useCallback(() => {
    if (!activeSlashCmd) return;
    const nextText = activeSlashCmd.body;
    applyPromptWithCaret(nextText, 0);
  }, [activeSlashCmd, applyPromptWithCaret]);

  const handleTriggerSlashMenu = () => {
    setPlusOpen(false);
    const el = textareaRef.current;
    const curText = el ? serializeEditor(el) : prompt;
    const trimmed = curText.trimStart();
    if (trimmed.startsWith('/')) {
      const end = trimmed.search(/\s/);
      const tokenEnd = end < 0 ? curText.length : curText.length - trimmed.length + end;
      el?.focus();
      setSlashToken(detectSlashAtCursor(curText, tokenEnd) || { start: 0, end: 1, query: '' });
      setSlashIdx(0);
      return;
    }
    const nextText = trimmed ? `/ ${trimmed}` : '/';
    applyPromptWithCaret(nextText, 1);
    setSlashToken({ start: 0, end: 1, query: '' });
    setSlashIdx(0);
    setMention(null);
  };

  // Compute live context footprint, breakdown, and effective context window
  const usageStats = useMemo(() => {
    let lastInput = 0;
    let lastCacheRead = 0;
    let lastCacheCreate = 0;
    let lastOutput = 0;
    let estimated = false;
    let reportedWindow = 0;
    let latestFootprint = 0;

    for (const m of messages) {
      if (!m.usageJson || m.usageJson === '{}') continue;
      try {
        const u: MessageUsage = JSON.parse(m.usageJson);
        const fp =
          (u.inputTokens || 0) +
          (u.cacheReadTokens || 0) +
          (u.cacheCreationTokens || 0) +
          (u.outputTokens || 0);
        if (fp > 0) {
          lastInput = u.inputTokens || 0;
          lastCacheRead = u.cacheReadTokens || 0;
          lastCacheCreate = u.cacheCreationTokens || 0;
          lastOutput = u.outputTokens || 0;
          estimated = !!u.estimated;
          latestFootprint = fp;
        }
        if (u.contextWindow && u.contextWindow > 0) {
          reportedWindow = u.contextWindow;
        }
      } catch {
        // ignore invalid usageJson
      }
    }

    const activeTokens =
      session.contextTokens && session.contextTokens > 0
        ? session.contextTokens
        : latestFootprint;

    const modelName = session.model || getAdapterDisplayDefault(activeAdapter);
    const catalogInfo = getAdapterModelInfos(activeAdapter).find(
      (m) => m.id === modelName || (modelName && modelName.startsWith(m.id + '[')),
    );
    const catalogWindow = catalogInfo?.contextWindow || 0;
    const modelDefaultWindow =
      catalogWindow > 0 ? catalogWindow : defaultContextWindowForModel(modelName, activeAdapter?.kind);
    const autoWindow = reportedWindow > 0 ? reportedWindow : modelDefaultWindow;

    const selectedWindow = session.contextWindow ?? DEFAULT_CONTEXT_WINDOW;
    const effectiveWindow = selectedWindow > 0 ? selectedWindow : autoWindow;
    const pct =
      effectiveWindow > 0 ? Math.min(100, Math.round((activeTokens / effectiveWindow) * 100)) : 0;

    return {
      activeTokens,
      lastInput,
      lastCacheRead,
      lastCacheCreate,
      lastOutput,
      estimated,
      selectedWindow,
      autoWindow,
      effectiveWindow,
      pct,
    };
  }, [messages, session.contextTokens, session.contextWindow, session.model, activeAdapter]);

  const handleCaptureScreenshot = async () => {
    setPlusOpen(false);
    if (
      typeof navigator === 'undefined' ||
      !navigator.mediaDevices ||
      typeof navigator.mediaDevices.getDisplayMedia !== 'function'
    ) {
      onNotify('当前浏览器不支持屏幕捕获，请使用 Win+Shift+S 截屏后直接 Ctrl+V 粘贴');
      return;
    }

    setCapturing(true);
    let stream: MediaStream | null = null;
    try {
      stream = await navigator.mediaDevices.getDisplayMedia({
        video: { cursor: 'always' } as MediaTrackConstraints,
        audio: false,
      });
      const video = document.createElement('video');
      video.srcObject = stream;
      video.muted = true;
      await new Promise<void>((resolve, reject) => {
        video.onloadedmetadata = () => {
          video.play().then(() => resolve()).catch(reject);
        };
        video.onerror = () => reject(new Error('无法读取捕获画面'));
      });
      // Wait one animation frame for pixels to be ready
      await new Promise((r) => requestAnimationFrame(() => r(null)));

      const width = video.videoWidth || 1280;
      const height = video.videoHeight || 720;
      const canvas = document.createElement('canvas');
      canvas.width = width;
      canvas.height = height;
      const ctx = canvas.getContext('2d');
      if (!ctx) throw new Error('无法初始化画布');
      ctx.drawImage(video, 0, 0, width, height);

      const blob = await new Promise<Blob | null>((resolve) =>
        canvas.toBlob((b) => resolve(b), 'image/png'),
      );
      if (!blob) throw new Error('导出 PNG 失败');

      const file = new File([blob], `screenshot-${Date.now()}.png`, { type: 'image/png' });
      await onUploadFiles([file]);
    } catch {
      onNotify('已取消截图或捕获不可用（也可使用 Win+Shift+S 截屏后直接 Ctrl+V 粘贴）');
    } finally {
      if (stream) {
        stream.getTracks().forEach((t) => t.stop());
      }
      setCapturing(false);
    }
  };

  const handleTriggerFileMention = () => {
    setPlusOpen(false);
    const el = textareaRef.current;
    const curText = el ? serializeEditor(el) : prompt;
    const cursor = el && document.activeElement === el ? getEditorCaretOffset(el) : curText.length;
    const before = curText.slice(0, cursor);
    const after = curText.slice(cursor);
    const needsSpace = before.length > 0 && !/\s$/.test(before);
    const insert = needsSpace ? ' @' : '@';
    const nextText = before + insert + after;
    const nextCursor = before.length + insert.length;
    applyPromptWithCaret(nextText, nextCursor);
    setMention({ start: nextCursor - 1, end: nextCursor, query: '' });
  };

  const handlePaste = async (e: React.ClipboardEvent<HTMLDivElement>) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    const files: File[] = [];
    for (let i = 0; i < items.length; i++) {
      const item = items[i];
      if (item.kind === 'file') {
        const f = item.getAsFile();
        if (f) {
          const ext =
            f.type === 'image/jpeg'
              ? '.jpg'
              : f.type === 'image/webp'
                ? '.webp'
                : f.type === 'image/gif'
                  ? '.gif'
                  : '.png';
          const named = f.name ? f : new File([f], `paste-${Date.now()}${ext}`, { type: f.type || 'image/png' });
          files.push(named);
        }
      }
    }
    if (files.length > 0) {
      e.preventDefault();
      await onUploadFiles(files);
      return;
    }
    // Always paste as clean plain text so external HTML styles never leak into contentEditable
    const plain = e.clipboardData.getData('text/plain');
    if (plain) {
      e.preventDefault();
      const el = textareaRef.current;
      const curText = el ? serializeEditor(el) : prompt;
      const cursor = el ? getEditorCaretOffset(el) : curText.length;
      const before = curText.slice(0, cursor);
      const after = curText.slice(cursor);
      applyPromptWithCaret(before + plain + after, before.length + plain.length);
    }
  };

  const handleDrop = async (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragOver(false);
    const files = Array.from(e.dataTransfer.files || []);
    if (files.length > 0) {
      await onUploadFiles(files);
    }
  };

  const currentPermMeta = PERMISSION_OPTIONS.find((p) => p.value === permMode) ?? PERMISSION_OPTIONS[2];
  const canSend = (prompt.trim().length > 0 || attachments.length > 0) && !sending && !uploading && !capturing;

  // Context ring SVG geometry
  const ringRadius = 7.5;
  const ringCircumference = 2 * Math.PI * ringRadius;
  const ringOffset = ringCircumference * (1 - Math.min(1, usageStats.pct / 100));
  const ringStroke =
    usageStats.pct >= 85 ? 'var(--status-err, #b91c1c)' : usageStats.pct >= 60 ? 'var(--status-warn, #a16207)' : 'var(--accent)';

  return (
    <div
      onDragOver={(e) => {
        e.preventDefault();
        if (!dragOver) setDragOver(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node)) {
          setDragOver(false);
        }
      }}
      onDrop={handleDrop}
      className="cove-composer-card max-w-[760px] mx-auto rounded-2xl relative"
      style={
        dragOver
          ? {
              boxShadow: '0 0 0 3px var(--accent-ring), 0 0 0 1px var(--accent)',
            }
          : undefined
      }
    >
      {/* Hidden file picker */}
      <input
        ref={fileInputRef}
        type="file"
        multiple
        accept="image/png,image/jpeg,image/webp,image/gif,.txt,.md,.json"
        className="hidden"
        onChange={async (e) => {
          const files = Array.from(e.target.files || []);
          e.target.value = '';
          if (files.length > 0) {
            await onUploadFiles(files);
          }
        }}
      />

      {/* Floating / Slash Command Popover (/goal, /plan, /grill-me) */}
      {slashToken && filteredSlashCommands.length > 0 && !mention && (
        <SlashCommandPopover
          commands={filteredSlashCommands}
          activeIdx={Math.min(slashIdx, filteredSlashCommands.length - 1)}
          onHover={setSlashIdx}
          onSelect={selectSlashCommand}
        />
      )}

      {/* Floating @ Workspace File Autocomplete Popover */}
      {mention && (
        <div
          className="cove-pop absolute bottom-[calc(100%+8px)] left-0 right-0 z-40 rounded-2xl overflow-hidden"
          style={{
            background: 'var(--bg-elevated)',
            boxShadow: 'var(--shadow-popover)',
          }}
        >
          <div
            className="px-3.5 py-2 border-b flex flex-wrap items-center justify-between gap-2 text-[11.5px]"
            style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
          >
            <span className="inline-flex items-center gap-1.5 font-semibold" style={{ color: 'var(--accent)' }}>
              <AtSign size={12.5} />
              <span>搜索项目文件 {mention.query ? `“${mention.query}”` : ''}</span>
            </span>
            <div className="flex items-center gap-1">
              {(
                [
                  { id: 'all', label: '全部' },
                  { id: 'code', label: '代码' },
                  { id: 'doc', label: '配置/文档' },
                ] as { id: MentionCategory; label: string }[]
              ).map((cat) => {
                const active = mentionCategory === cat.id;
                return (
                  <button
                    key={cat.id}
                    type="button"
                    onMouseDown={(e) => {
                      e.preventDefault();
                      setMentionCategory(cat.id);
                      setMentionIdx(0);
                    }}
                    className="px-2 py-0.5 rounded-md text-[11px] font-medium cursor-pointer transition-colors"
                    style={{
                      background: active ? 'var(--accent)' : 'transparent',
                      color: active ? '#ffffff' : 'var(--text-muted)',
                    }}
                  >
                    {cat.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="max-h-[240px] overflow-y-auto p-1.5 space-y-0.5">
            {mentionLoading ? (
              <div className="px-3 py-5 text-center text-[12px] flex items-center justify-center gap-1.5" style={{ color: 'var(--text-muted)' }}>
                <Loader2 size={13} className="animate-spin" />
                <span>实时检索文件中...</span>
              </div>
            ) : filteredMentionFiles.length === 0 ? (
              <div className="px-3 py-5 text-center text-[12px]" style={{ color: 'var(--text-muted)' }}>
                没有匹配的工作区文件
              </div>
            ) : (
              filteredMentionFiles.map((f, idx) => {
                const active = idx === mentionIdx;
                const dir = f.path.includes('/') ? f.path.slice(0, f.path.lastIndexOf('/')) : '';
                return (
                  <button
                    key={f.path}
                    type="button"
                    onMouseDown={(e) => {
                      e.preventDefault();
                      selectMentionFile(f);
                    }}
                    onMouseEnter={() => setMentionIdx(idx)}
                    className="w-full px-2.5 py-1.5 rounded-xl flex items-center gap-2 text-left cursor-pointer transition-colors"
                    style={{
                      background: active ? 'var(--bg-active)' : 'transparent',
                    }}
                  >
                    <FileCode2
                      size={13.5}
                      className="shrink-0"
                      style={{ color: active ? 'var(--accent)' : 'var(--text-muted)' }}
                    />
                    <span className="text-[12.5px] font-medium shrink-0" style={{ color: 'var(--text-primary)' }}>
                      {renderHighlightedMatch(f.name, mention.query)}
                    </span>
                    {dir && (
                      <span className="text-[11.5px] font-mono truncate flex-1" style={{ color: 'var(--text-muted)' }}>
                        {renderHighlightedMatch(dir, mention.query)}
                      </span>
                    )}
                  </button>
                );
              })
            )}
          </div>

          <div
            className="px-3.5 py-1.5 border-t flex items-center justify-between text-[11px]"
            style={{ borderColor: 'var(--border)', background: 'var(--bg-surface)', color: 'var(--text-muted)' }}
          >
            <span>输入关键词即时筛选文件（支持中文后直接键入 @）</span>
            <span className="font-mono">↑↓ · Enter · Esc</span>
          </div>
        </div>
      )}

      {/* Drag overlay hint */}
      {dragOver && (
        <div
          className="absolute inset-0 z-20 rounded-2xl flex items-center justify-center pointer-events-none text-[13px] font-medium"
          style={{ background: 'var(--accent-soft)', color: 'var(--accent)', opacity: 0.92 }}
        >
          松开即可添加图片或文件附件
        </div>
      )}

      {/* Top row: @ File Reference Pills + Uploaded Attachment Thumbnails */}
      {(attachments.length > 0 || uploading || capturing) && (
        <div className="px-3.5 pt-3 pb-1 space-y-2">
          {fileRefAttachments.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              {fileRefAttachments.map((ref) => (
                <div
                  key={ref.id}
                  className="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-lg border text-[12px] font-mono"
                  style={{
                    background: 'var(--accent-soft)',
                    borderColor: 'var(--border-strong)',
                    color: 'var(--accent)',
                  }}
                >
                  <button
                    type="button"
                    onClick={() => ref.path && onOpenFile?.(ref.path)}
                    className="inline-flex items-center gap-1 cursor-pointer hover:underline"
                    title={`点击预览 ${ref.path}`}
                  >
                    <FileCode2 size={12} />
                    <span>@{ref.path || ref.name}</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => onRemoveAttachment(ref.id)}
                    className="p-0.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
                    style={{ color: 'var(--text-secondary)' }}
                    title="移除文件引用"
                  >
                    <X size={11} />
                  </button>
                </div>
              ))}
            </div>
          )}

          {(mediaAttachments.length > 0 || uploading || capturing) && (
            <div className="flex flex-wrap items-center gap-2.5 pt-0.5">
              {mediaAttachments.map((att, idx) => {
                const isImg = (att.mimeType || '').startsWith('image/');
                const num = idx + 1;
                return (
                  <div key={att.id} className="relative group shrink-0">
                    <button
                      type="button"
                      onClick={() => insertAttachmentToken(isImg ? '图片' : '文件', num)}
                      className="relative rounded-xl border overflow-hidden block cursor-pointer hover:border-[var(--accent)] transition-colors"
                      style={{
                        borderColor: 'var(--border-strong)',
                        background: 'var(--bg-surface)',
                      }}
                      title={`${att.name} — 点击在光标处插入 [${isImg ? '图片' : '文件'} #${num}] 引用`}
                    >
                      {isImg && att.url ? (
                        <img src={att.url} alt={att.name} className="w-14 h-14 object-cover block" />
                      ) : (
                        <div className="h-14 px-2.5 flex items-center gap-1.5 max-w-[150px]">
                          <FileText size={16} className="shrink-0" style={{ color: 'var(--accent)' }} />
                          <span className="text-[11.5px] truncate" style={{ color: 'var(--text-primary)' }}>
                            {att.name}
                          </span>
                        </div>
                      )}

                      <span
                        className="absolute bottom-1 left-1 px-1.5 py-[1px] rounded-md text-[10px] font-mono font-semibold leading-tight"
                        style={{ background: 'rgba(15, 23, 42, 0.72)', color: '#ffffff' }}
                      >
                        #{num}
                      </span>
                    </button>

                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        handleRemoveMediaAttachment(att.id, num);
                      }}
                      className="absolute -top-1.5 -right-1.5 w-5 h-5 rounded-full border flex items-center justify-center cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
                      style={{
                        background: 'var(--bg-elevated)',
                        borderColor: 'var(--border-strong)',
                        color: 'var(--text-secondary)',
                        boxShadow: '0 1px 3px rgba(15, 23, 42, 0.14)',
                      }}
                      title="移除附件"
                    >
                      <X size={11} />
                    </button>
                  </div>
                );
              })}

              {(uploading || capturing) && (
                <div
                  className="w-14 h-14 rounded-xl border flex flex-col items-center justify-center gap-1 text-[10px]"
                  style={{ borderColor: 'var(--border)', background: 'var(--bg-surface)', color: 'var(--text-muted)' }}
                >
                  <Loader2 size={15} className="animate-spin" />
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {/* Subtle high-context warning bar when >=75% full */}
      {usageStats.pct >= 75 && onCompactContext && !isRunning && (
        <div
          className="px-3.5 py-2 border-b flex flex-wrap items-center justify-between gap-2 text-[12px] rounded-t-2xl"
          style={{
            background: usageStats.pct >= 88 ? 'rgba(220, 38, 38, 0.08)' : 'rgba(217, 119, 6, 0.08)',
            borderColor: 'var(--border)',
            color: usageStats.pct >= 88 ? 'var(--status-err, #b91c1c)' : 'var(--status-warn, #a16207)',
          }}
        >
          <span>
            当前上下文占用已达 <b>{usageStats.pct}%</b>
            {isLead ? '，建议压缩上下文并沉淀交接记忆以保持主控响应速度' : '，可一键压缩重置上下文'}
          </span>
          <button
            type="button"
            disabled={compacting}
            onClick={onCompactContext}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[11.5px] font-medium cursor-pointer hover:opacity-85 disabled:opacity-50"
            style={{
              background: 'var(--bg-elevated)',
              borderColor: 'var(--border-strong)',
              color: 'var(--text-primary)',
            }}
          >
            {compacting ? <Loader2 size={12} className="animate-spin" /> : <Minimize2 size={12} />}
            <span>{compacting ? '压缩中...' : '一键压缩上下文'}</span>
          </button>
        </div>
      )}

      {/* Active Slash Command Mode Indicator */}
      {activeSlashCmd && (
        <ActiveSlashPill command={activeSlashCmd.command} onClear={handleClearActiveSlash} />
      )}

      {/* Middle: Rich contentEditable input supporting inline [图片 #N] chips + @file mentions + /slash commands */}
      <div
        ref={textareaRef}
        contentEditable
        suppressContentEditableWarning
        role="textbox"
        aria-multiline="true"
        data-placeholder={
          isLead
            ? `向 ${leadDisplayName} 下达任务，输入 / 选模式、@ 引用项目文件，或 Ctrl+V 粘贴截图...`
            : `输入指令、/ 选模式（/goal /plan /grill-me）、@ 引用文件，或 Ctrl+V 粘贴截图...`
        }
        onCompositionStart={() => {
          isComposingRef.current = true;
        }}
        onCompositionEnd={(e) => {
          isComposingRef.current = false;
          const el = e.currentTarget;
          const val = serializeEditor(el);
          lastDomPromptRef.current = val;
          onPromptChange(val);
          const pos = getEditorCaretOffset(el);
          setMention(detectMentionAtCursor(val, pos));
          const st = detectSlashAtCursor(val, pos);
          setSlashToken(st);
          if (st) setSlashIdx(0);
        }}
        onInput={(e) => {
          if (isComposingRef.current) return;
          const el = e.currentTarget;
          const val = serializeEditor(el);
          lastDomPromptRef.current = val;
          onPromptChange(val);
          const pos = getEditorCaretOffset(el);
          setMention(detectMentionAtCursor(val, pos));
          const st = detectSlashAtCursor(val, pos);
          setSlashToken(st);
          if (st) setSlashIdx(0);
        }}
        onClick={(e) => {
          const el = e.currentTarget;
          const val = serializeEditor(el);
          const pos = getEditorCaretOffset(el);
          setMention(detectMentionAtCursor(val, pos));
          setSlashToken(detectSlashAtCursor(val, pos));
        }}
        onKeyUp={(e) => {
          if (isComposingRef.current) return;
          if (['ArrowUp', 'ArrowDown', 'Enter', 'Escape', 'Tab'].includes(e.key)) return;
          const el = e.currentTarget;
          const val = serializeEditor(el);
          const pos = getEditorCaretOffset(el);
          setMention(detectMentionAtCursor(val, pos));
          setSlashToken(detectSlashAtCursor(val, pos));
        }}
        onPaste={handlePaste}
        onKeyDown={(e) => {
          if (slashToken && filteredSlashCommands.length > 0 && !mention) {
            if (e.key === 'ArrowDown') {
              e.preventDefault();
              setSlashIdx((i) => (i + 1) % filteredSlashCommands.length);
              return;
            }
            if (e.key === 'ArrowUp') {
              e.preventDefault();
              setSlashIdx((i) => (i - 1 + filteredSlashCommands.length) % filteredSlashCommands.length);
              return;
            }
            if ((e.key === 'Enter' || e.key === 'Tab') && !e.nativeEvent.isComposing && !isComposingRef.current) {
              e.preventDefault();
              selectSlashCommand(filteredSlashCommands[Math.min(slashIdx, filteredSlashCommands.length - 1)] || filteredSlashCommands[0]);
              return;
            }
            if (e.key === 'Escape') {
              e.preventDefault();
              setSlashToken(null);
              return;
            }
          } else if (slashToken && e.key === 'Escape') {
            e.preventDefault();
            setSlashToken(null);
            return;
          }

          if (mention && filteredMentionFiles.length > 0) {
            if (e.key === 'ArrowDown') {
              e.preventDefault();
              setMentionIdx((i) => (i + 1) % filteredMentionFiles.length);
              return;
            }
            if (e.key === 'ArrowUp') {
              e.preventDefault();
              setMentionIdx((i) => (i - 1 + filteredMentionFiles.length) % filteredMentionFiles.length);
              return;
            }
            if ((e.key === 'Enter' || e.key === 'Tab') && !e.nativeEvent.isComposing && !isComposingRef.current) {
              e.preventDefault();
              selectMentionFile(filteredMentionFiles[mentionIdx] || filteredMentionFiles[0]);
              return;
            }
            if (e.key === 'Escape') {
              e.preventDefault();
              setMention(null);
              return;
            }
          } else if (mention && e.key === 'Escape') {
            e.preventDefault();
            setMention(null);
            return;
          }

          if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && !isComposingRef.current) {
            e.preventDefault();
            if (canSend) onSend();
            return;
          }
          if (e.key === 'Enter' && e.shiftKey && !e.nativeEvent.isComposing && !isComposingRef.current) {
            e.preventDefault();
            const el = e.currentTarget;
            const curText = serializeEditor(el);
            const cursor = getEditorCaretOffset(el);
            const nextText = curText.slice(0, cursor) + '\n' + curText.slice(cursor);
            applyPromptWithCaret(nextText, cursor + 1);
          }
        }}
        className="cove-rich-input w-full px-4 pt-3.5 pb-2 bg-transparent outline-none text-[14px] leading-[1.65] overflow-y-auto"
        style={{ color: 'var(--text-primary)', minHeight: '78px', maxHeight: '240px' }}
      />

      {/* Bottom minimalist toolbar */}
      <div className="px-2.5 pb-2.5 pt-1 flex items-center justify-between gap-2">
        {/* Left side: + Popover (Screenshot / Upload / @FileRef) + Shield permission mode */}
        <div className="flex items-center gap-1 min-w-0">
          <div ref={plusRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setPlusOpen((v) => !v);
                setPermOpen(false);
                setModelOpen(false);
                setContextOpen(false);
              }}
              disabled={uploading || capturing}
              className="w-8 h-8 rounded-lg flex items-center justify-center hover:bg-[var(--bg-hover)] transition-colors cursor-pointer disabled:opacity-50"
              style={{
                color: plusOpen ? 'var(--accent)' : 'var(--text-secondary)',
                background: plusOpen ? 'var(--accent-soft)' : 'transparent',
              }}
              title="截图、上传文件或 @ 引用工作区文件"
            >
              <Plus size={17} />
            </button>

            {plusOpen && (
              <div
                className="cove-pop absolute bottom-[calc(100%+8px)] left-0 z-40 w-[224px] rounded-xl p-1.5 space-y-0.5"
                style={{
                  background: 'var(--bg-elevated)',
                  boxShadow: 'var(--shadow-popover)',
                }}
              >
                <button
                  type="button"
                  onClick={handleCaptureScreenshot}
                  className="w-full px-2.5 py-2 rounded-lg flex items-center gap-2.5 text-left text-[12.5px] hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
                  style={{ color: 'var(--text-primary)' }}
                >
                  <Camera size={14.5} style={{ color: 'var(--accent)' }} />
                  <div className="min-w-0">
                    <div className="font-medium">屏幕截图</div>
                    <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                      捕获窗口或屏幕直接附带
                    </div>
                  </div>
                </button>

                <button
                  type="button"
                  onClick={() => {
                    setPlusOpen(false);
                    fileInputRef.current?.click();
                  }}
                  className="w-full px-2.5 py-2 rounded-lg flex items-center gap-2.5 text-left text-[12.5px] hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
                  style={{ color: 'var(--text-primary)' }}
                >
                  <Paperclip size={14.5} style={{ color: 'var(--text-secondary)' }} />
                  <div className="min-w-0">
                    <div className="font-medium">上传图片 / 文件</div>
                    <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                      支持 Ctrl+V 粘贴与拖拽
                    </div>
                  </div>
                </button>

                <button
                  type="button"
                  onClick={handleTriggerFileMention}
                  className="w-full px-2.5 py-2 rounded-lg flex items-center gap-2.5 text-left text-[12.5px] hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
                  style={{ color: 'var(--text-primary)' }}
                >
                  <FileCode2 size={14.5} style={{ color: 'var(--status-ok)' }} />
                  <div className="min-w-0">
                    <div className="font-medium">引用工作区文件</div>
                    <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                      输入 @ 快速搜索并引用
                    </div>
                  </div>
                </button>

                <button
                  type="button"
                  onClick={handleTriggerSlashMenu}
                  className="w-full px-2.5 py-2 rounded-lg flex items-center gap-2.5 text-left text-[12.5px] hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
                  style={{ color: 'var(--text-primary)' }}
                >
                  <Slash size={14.5} style={{ color: 'var(--accent)' }} />
                  <div className="min-w-0">
                    <div className="font-medium">斜杠执行模式</div>
                    <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                      /goal · /plan · /grill-me
                    </div>
                  </div>
                </button>
              </div>
            )}
          </div>

          {/* Shield Permission Mode Picker */}
          <div ref={permRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setPermOpen((v) => !v);
                setPlusOpen(false);
                setModelOpen(false);
                setContextOpen(false);
              }}
              className="h-7 px-2 rounded-md inline-flex items-center gap-1.5 text-[12px] font-medium transition-colors cursor-pointer hover:opacity-90"
              style={{
                background:
                  permMode === 'bypassPermissions'
                    ? 'var(--status-warn-bg)'
                    : permMode === 'plan'
                      ? 'var(--accent-soft)'
                      : permMode === 'acceptEdits'
                        ? 'var(--status-ok-bg)'
                        : 'transparent',
                color:
                  permMode === 'bypassPermissions'
                    ? 'var(--status-warn)'
                    : permMode === 'plan'
                      ? 'var(--accent)'
                      : permMode === 'acceptEdits'
                        ? 'var(--status-ok)'
                        : 'var(--text-secondary)',
              }}
              title={`当前权限模式：${currentPermMeta.label} (${currentPermMeta.tag})`}
            >
              {permMode === 'bypassPermissions' ? (
                <ShieldAlert size={13.5} />
              ) : permMode === 'acceptEdits' ? (
                <ShieldCheck size={13.5} />
              ) : (
                <Shield size={13.5} />
              )}
              {(permMode === 'bypassPermissions' || permMode === 'plan' || permMode === 'acceptEdits') && (
                <span className="hidden sm:inline text-[11.5px]">{currentPermMeta.label}</span>
              )}
            </button>

            {permOpen && (
              <div
                className="cove-pop absolute bottom-[calc(100%+8px)] left-0 z-40 w-[264px] rounded-xl p-1.5"
                style={{
                  background: 'var(--bg-elevated)',
                  boxShadow: 'var(--shadow-popover)',
                }}
              >
                <div
                  className="px-2.5 py-1 text-[11px] font-semibold uppercase tracking-wide"
                  style={{ color: 'var(--text-muted)' }}
                >
                  权限模式
                </div>
                {PERMISSION_OPTIONS.map((opt) => {
                  const active = opt.value === permMode;
                  return (
                    <button
                      key={opt.value}
                      type="button"
                      onClick={() => {
                        onPermissionChange(opt.value);
                        setPermOpen(false);
                      }}
                      className="w-full text-left px-2.5 py-2 rounded-lg flex items-start gap-2.5 transition-colors cursor-pointer hover:bg-[var(--bg-hover)]"
                      style={{
                        background: active ? 'var(--accent-soft)' : 'transparent',
                      }}
                    >
                      <span className="w-2 h-2 rounded-full mt-1.5 shrink-0" style={{ background: opt.color }} />
                      <div className="flex-1 min-w-0">
                        <div className="flex items-center justify-between gap-1">
                          <span
                            className="text-[12.5px] font-medium"
                            style={{ color: active ? 'var(--accent)' : 'var(--text-primary)' }}
                          >
                            {opt.label}
                          </span>
                          <span className="text-[10.5px] font-mono" style={{ color: 'var(--text-muted)' }}>
                            {opt.tag}
                          </span>
                        </div>
                        <div className="text-[11px] mt-0.5 leading-snug" style={{ color: 'var(--text-muted)' }}>
                          {opt.desc}
                        </div>
                      </div>
                      {active && <Check size={14} className="mt-0.5 shrink-0" style={{ color: 'var(--accent)' }} />}
                    </button>
                  );
                })}
              </div>
            )}
          </div>
        </div>

        {/* Right side: Unified Model + Context Window + Effort selector, Circular Context Ring, Send/Stop */}
        <div className="flex items-center gap-1.5 shrink-0">
          <ModelPickerPopover
            adapters={adapters}
            activeAdapter={activeAdapter}
            selectedAdapterId={session.adapterId}
            selectedModel={session.model}
            effort={effort}
            contextWindow={usageStats.selectedWindow}
            open={modelOpen}
            onToggleOpen={() => {
              setModelOpen((v) => !v);
              setPlusOpen(false);
              setPermOpen(false);
              setContextOpen(false);
            }}
            onClose={() => setModelOpen(false)}
            onAdapterChange={onAdapterChange}
            onModelChange={onModelChange}
            onEffortChange={onEffortChange}
            onContextWindowChange={onContextWindowChange}
            onRefreshModels={onRefreshModels ? () => onRefreshModels() : undefined}
            onNotify={onNotify}
          />

          {/* Clickable Circular Context Usage Ring + Popover */}
          <div ref={contextRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setContextOpen((v) => !v);
                setPlusOpen(false);
                setPermOpen(false);
                setModelOpen(false);
              }}
              className="h-8 px-1.5 rounded-md inline-flex items-center gap-1.5 hover:bg-[var(--bg-hover)] transition-colors cursor-pointer select-none"
              title={`上下文占用 ${formatTokens(usageStats.activeTokens)} / ${formatTokens(usageStats.effectiveWindow)} (${usageStats.pct}%) · 点击调整上下文窗口`}
              aria-label="上下文占用与窗口大小"
            >
              <svg width="19" height="19" viewBox="0 0 20 20" className="-rotate-90 shrink-0">
                <circle
                  cx="10"
                  cy="10"
                  r={ringRadius}
                  fill="none"
                  stroke="var(--border-strong)"
                  strokeWidth="2.2"
                />
                {usageStats.pct > 0 && (
                  <circle
                    cx="10"
                    cy="10"
                    r={ringRadius}
                    fill="none"
                    stroke={ringStroke}
                    strokeWidth="2.2"
                    strokeLinecap="round"
                    strokeDasharray={ringCircumference}
                    strokeDashoffset={ringOffset}
                    style={{ transition: 'stroke-dashoffset 0.35s ease' }}
                  />
                )}
              </svg>
              {usageStats.activeTokens > 0 && (
                <span className="text-[11px] font-mono tabular-nums" style={{ color: 'var(--text-muted)' }}>
                  {usageStats.pct}%
                </span>
              )}
            </button>

            {contextOpen && (
              <div
                className="cove-pop absolute bottom-[calc(100%+8px)] right-0 z-40 w-[296px] rounded-xl p-3 space-y-2.5"
                style={{
                  background: 'var(--bg-elevated)',
                  boxShadow: 'var(--shadow-popover)',
                }}
              >
                <div className="space-y-1.5">
                  <div className="flex items-center justify-between text-[12px]">
                    <span className="font-semibold" style={{ color: 'var(--text-primary)' }}>
                      上下文占用
                      {usageStats.estimated && (
                        <span className="ml-1 font-normal text-[11px]" style={{ color: 'var(--text-muted)' }}>
                          (估算)
                        </span>
                      )}
                    </span>
                    <span className="font-mono text-[12px] font-medium" style={{ color: ringStroke }}>
                      {formatTokens(usageStats.activeTokens)} / {formatTokens(usageStats.effectiveWindow)} · {usageStats.pct}%
                    </span>
                  </div>

                  {/* Progress bar */}
                  <div className="h-1.5 rounded-full overflow-hidden" style={{ background: 'var(--bg-hover)' }}>
                    <div
                      className="h-full rounded-full transition-all duration-300"
                      style={{ width: `${usageStats.pct}%`, background: ringStroke }}
                    />
                  </div>

                  {/* Token breakdown */}
                  <div
                    className="grid grid-cols-3 gap-2 pt-1 text-[11px] font-mono"
                    style={{ color: 'var(--text-secondary)' }}
                  >
                    <div className="px-1 py-1">
                      <div className="text-[10px]" style={{ color: 'var(--text-muted)' }}>
                        Input
                      </div>
                      <div className="font-semibold">{formatTokens(usageStats.lastInput)}</div>
                    </div>
                    <div className="px-1 py-1">
                      <div className="text-[10px]" style={{ color: 'var(--text-muted)' }}>
                        Cache
                      </div>
                      <div className="font-semibold">
                        {formatTokens(usageStats.lastCacheRead + usageStats.lastCacheCreate)}
                      </div>
                    </div>
                    <div className="px-1 py-1">
                      <div className="text-[10px]" style={{ color: 'var(--text-muted)' }}>
                        Output
                      </div>
                      <div className="font-semibold">{formatTokens(usageStats.lastOutput)}</div>
                    </div>
                  </div>
                </div>

                {/* Context Window Size Selector */}
                <div className="border-t pt-2.5 space-y-1.5" style={{ borderColor: 'var(--border-subtle)' }}>
                  <div className="flex items-center justify-between text-[11px]">
                    <span className="font-semibold uppercase tracking-wide" style={{ color: 'var(--text-muted)' }}>
                      上下文窗口大小
                    </span>
                    <span className="font-mono" style={{ color: 'var(--text-muted)' }}>
                      默认 {formatTokens(usageStats.autoWindow)}
                    </span>
                  </div>
                  <div className="grid grid-cols-3 gap-1.5">
                    {CONTEXT_WINDOW_PRESETS.map((preset) => {
                      const active = usageStats.selectedWindow === preset.value;
                      return (
                        <button
                          key={preset.value}
                          type="button"
                          onClick={() => onContextWindowChange(preset.value)}
                          className="py-1.5 rounded-md text-[12px] font-mono font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                            color: active ? 'var(--accent)' : 'var(--text-primary)',
                            boxShadow: active ? 'inset 0 0 0 1px var(--accent-border)' : 'none',
                          }}
                        >
                          {preset.label}
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* Context Compact & Lead Memory Actions */}
                {(onCompactContext || (isLead && onOpenLeadMemory)) && (
                  <div className="border-t pt-2.5 space-y-1.5" style={{ borderColor: 'var(--border-subtle)' }}>
                    {onCompactContext && (
                      <button
                        type="button"
                        disabled={isRunning || compacting}
                        onClick={() => {
                          setContextOpen(false);
                          onCompactContext();
                        }}
                        className="w-full px-2.5 py-1.5 rounded-lg text-[12px] font-medium inline-flex items-center justify-center gap-1.5 cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
                        style={{
                          background: 'var(--bg-surface)',
                          color: 'var(--text-primary)',
                        }}
                      >
                        {compacting ? <Loader2 size={13} className="animate-spin" /> : <Minimize2 size={13} />}
                        <span>
                          {compacting
                            ? '正在生成交接记忆...'
                            : isLead
                              ? '一键压缩上下文（保留交接记忆）'
                              : '重置底层会话上下文'}
                        </span>
                      </button>
                    )}
                    {isLead && onOpenLeadMemory && (
                      <button
                        type="button"
                        onClick={() => {
                          setContextOpen(false);
                          onOpenLeadMemory();
                        }}
                        className="w-full px-2.5 py-1.5 rounded-lg text-[12px] font-medium inline-flex items-center justify-center gap-1.5 cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                        style={{
                          background: 'transparent',
                          color: 'var(--text-secondary)',
                        }}
                      >
                        <BookOpen size={13} />
                        <span>查看 / 编辑项目记忆 (MEMORY.md)</span>
                      </button>
                    )}
                  </div>
                )}
              </div>
            )}
          </div>

          {/* Circular Monochrome Ink Send / Stop button */}
          {isRunning ? (
            <button
              type="button"
              onClick={onStop}
              className="w-8 h-8 rounded-full flex items-center justify-center transition-transform active:scale-95 cursor-pointer hover:opacity-90"
              style={{
                background: 'var(--ink-bg)',
                color: 'var(--ink-fg)',
              }}
              title="停止当前执行"
            >
              <Square size={10.5} fill="currentColor" />
            </button>
          ) : (
            <button
              type="button"
              disabled={!canSend}
              onClick={onSend}
              className="w-8 h-8 rounded-full flex items-center justify-center transition-all active:scale-95 cursor-pointer disabled:opacity-30 disabled:cursor-not-allowed hover:opacity-90"
              style={{
                background: 'var(--ink-bg)',
                color: 'var(--ink-fg)',
              }}
              title="发送 (Enter)"
            >
              <ArrowUp size={15} strokeWidth={2.4} />
            </button>
          )}
        </div>
      </div>
    </div>
  );
};
