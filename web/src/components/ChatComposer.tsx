import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowUp,
  AtSign,
  Bot,
  Camera,
  Check,
  ChevronDown,
  FileCode2,
  FileText,
  Loader2,
  Paperclip,
  Plus,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Square,
  X,
} from 'lucide-react';
import { api } from '../api';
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

interface ChatComposerProps {
  session: Session;
  worktreeId: string | null;
  repoId: string | null;
  adapters: AdapterStatus[];
  activeAdapter?: AdapterStatus;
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
  onContextWindowChange: (contextWindow: number) => void;
  onOpenFile?: (relPath: string) => void;
  onNotify: (msg: string) => void;
  sending: boolean;
  isRunning: boolean;
  onSend: () => void;
  onStop: () => void;
  textareaRef: React.RefObject<HTMLTextAreaElement | null>;
}

const PERMISSION_OPTIONS: {
  value: PermissionMode;
  label: string;
  tag: string;
  desc: string;
  color: string;
}[] = [
  {
    value: 'plan',
    label: '只读规划',
    tag: 'Plan',
    desc: '仅读取分析代码，不修改文件也不执行命令',
    color: '#2563eb',
  },
  {
    value: 'default',
    label: '默认询问',
    tag: 'Default',
    desc: '遵循 CLI 默认策略，敏感操作需确认',
    color: '#64748b',
  },
  {
    value: 'acceptEdits',
    label: '允许改文件',
    tag: 'AcceptEdits',
    desc: '自动放行文件编辑，拦截危险命令',
    color: '#059669',
  },
  {
    value: 'bypassPermissions',
    label: '全部放行含 Bash',
    tag: 'Bypass',
    desc: '允许编辑文件与直接执行 Bash / 终端命令',
    color: '#d97706',
  },
];

const EFFORT_OPTIONS: { value: EffortLevel; label: string }[] = [
  { value: 'low', label: 'Low' },
  { value: 'medium', label: 'Medium' },
  { value: 'high', label: 'High' },
];

const CONTEXT_WINDOW_PRESETS: { value: number; label: string }[] = [
  { value: 0, label: '自动' },
  { value: 32_000, label: '32K' },
  { value: 64_000, label: '64K' },
  { value: 128_000, label: '128K' },
  { value: 200_000, label: '200K' },
  { value: 1_000_000, label: '1M' },
];

export function defaultContextWindowForModel(model: string, adapterKind?: string): number {
  const m = (model || '').toLowerCase();
  if (m.includes('gemini') || adapterKind === 'gemini') return 1_000_000;
  if (m.includes('claude') || adapterKind === 'claude') return 200_000;
  if (m.includes('deepseek-reasoner')) return 64_000;
  if (m.includes('deepseek') || adapterKind === 'claude-deepseek') return 128_000;
  if (adapterKind === 'trae') return 128_000;
  if (m.includes('gpt-5') || m.includes('codex') || adapterKind === 'codex') return 200_000;
  return 128_000;
}

function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(n % 1_000_000 === 0 ? 0 : 1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(n >= 100_000 ? 0 : 1)}K`;
  return String(n);
}

interface MentionToken {
  start: number;
  end: number;
  query: string;
}

function detectMentionAtCursor(text: string, cursorPos: number): MentionToken | null {
  if (cursorPos < 0 || cursorPos > text.length) return null;
  const before = text.slice(0, cursorPos);
  const atIdx = before.lastIndexOf('@');
  if (atIdx < 0) return null;
  if (atIdx > 0 && !/\s/.test(before[atIdx - 1])) return null;
  const query = before.slice(atIdx + 1);
  if (/\s/.test(query)) return null;
  return { start: atIdx, end: cursorPos, query };
}

export const ChatComposer: React.FC<ChatComposerProps> = ({
  session,
  worktreeId,
  repoId,
  adapters,
  activeAdapter,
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
  onContextWindowChange,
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
  const [addingCustom, setAddingCustom] = useState(false);
  const [customModel, setCustomModel] = useState('');
  const [dragOver, setDragOver] = useState(false);
  const [capturing, setCapturing] = useState(false);

  // @ File mention autocomplete state
  const [mention, setMention] = useState<MentionToken | null>(null);
  const [mentionFiles, setMentionFiles] = useState<WorkspaceFileEntry[]>([]);
  const [mentionLoading, setMentionLoading] = useState(false);
  const [mentionIdx, setMentionIdx] = useState(0);

  const fileInputRef = useRef<HTMLInputElement>(null);
  const plusRef = useRef<HTMLDivElement>(null);
  const permRef = useRef<HTMLDivElement>(null);
  const modelRef = useRef<HTMLDivElement>(null);
  const contextRef = useRef<HTMLDivElement>(null);
  const customInputRef = useRef<HTMLInputElement>(null);

  const permMode: PermissionMode = session.permissionMode || 'bypassPermissions';
  const effort: EffortLevel = session.effort || 'medium';
  const effortLabel = effort === 'low' ? 'Low' : effort === 'high' ? 'High' : 'Medium';
  const isLead = session.role === 'lead';

  // Auto-grow textarea height smoothly
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    const next = Math.min(Math.max(el.scrollHeight, 44), 184);
    el.style.height = `${next}px`;
  }, [prompt, textareaRef]);

  // Close popovers on outside click
  useEffect(() => {
    if (!plusOpen && !permOpen && !modelOpen && !contextOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (plusOpen && plusRef.current && !plusRef.current.contains(target)) {
        setPlusOpen(false);
      }
      if (permOpen && permRef.current && !permRef.current.contains(target)) {
        setPermOpen(false);
      }
      if (modelOpen && modelRef.current && !modelRef.current.contains(target)) {
        setModelOpen(false);
        setAddingCustom(false);
      }
      if (contextOpen && contextRef.current && !contextRef.current.contains(target)) {
        setContextOpen(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    return () => document.removeEventListener('mousedown', onMouseDown);
  }, [plusOpen, permOpen, modelOpen, contextOpen]);

  useEffect(() => {
    if (addingCustom) {
      setTimeout(() => customInputRef.current?.focus(), 20);
    }
  }, [addingCustom]);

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
        const nextText = (before + after).replace(/\s{2,}/g, ' ');
        onPromptChange(nextText);
        const nextCursor = Math.min(before.length, nextText.length);
        setTimeout(() => {
          const el = textareaRef.current;
          if (el) {
            el.focus();
            el.setSelectionRange(nextCursor, nextCursor);
          }
        }, 10);
      }
      setMention(null);
    },
    [mention, onAddFileRef, onPromptChange, prompt, textareaRef],
  );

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

    const modelName = session.model || activeAdapter?.defaultModel || '';
    const isDeepSeek =
      modelName.toLowerCase().includes('deepseek') || activeAdapter?.kind === 'claude-deepseek';
    const modelDefaultWindow = defaultContextWindowForModel(modelName, activeAdapter?.kind);
    // Claude Code's DeepSeek compatibility mode often emits a synthetic 1M contextWindow;
    // prefer the model's real default (64K/128K) for DeepSeek unless the user explicitly overrides it.
    const autoWindow =
      !isDeepSeek && reportedWindow > 0 ? reportedWindow : modelDefaultWindow;

    const selectedWindow = session.contextWindow || 0;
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

  const allModels = useMemo(() => {
    const list = [...(activeAdapter?.models || [])];
    if (session.model && !list.includes(session.model)) {
      list.push(session.model);
    }
    return list;
  }, [activeAdapter, session.model]);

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
    const cursor = el?.selectionStart ?? prompt.length;
    const before = prompt.slice(0, cursor);
    const after = prompt.slice(cursor);
    const needsSpace = before.length > 0 && !/\s$/.test(before);
    const insert = (needsSpace ? ' @' : '@');
    const nextText = before + insert + after;
    const nextCursor = before.length + insert.length;
    onPromptChange(nextText);
    setMention({ start: nextCursor - 1, end: nextCursor, query: '' });
    setTimeout(() => {
      if (el) {
        el.focus();
        el.setSelectionRange(nextCursor, nextCursor);
      }
    }, 10);
  };

  const handlePaste = async (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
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

  const commitCustomModel = () => {
    const trimmed = customModel.trim();
    if (trimmed) {
      onModelChange(trimmed);
    }
    setCustomModel('');
    setAddingCustom(false);
    setModelOpen(false);
  };

  const currentPermMeta = PERMISSION_OPTIONS.find((p) => p.value === permMode) ?? PERMISSION_OPTIONS[2];
  const canSend = (prompt.trim().length > 0 || attachments.length > 0) && !sending && !uploading && !capturing;

  // Context ring SVG geometry
  const ringRadius = 7.5;
  const ringCircumference = 2 * Math.PI * ringRadius;
  const ringOffset = ringCircumference * (1 - Math.min(1, usageStats.pct / 100));
  const ringStroke =
    usageStats.pct >= 85 ? '#dc2626' : usageStats.pct >= 60 ? '#d97706' : 'var(--accent)';

  const displayModel = session.model || activeAdapter?.defaultModel || activeAdapter?.name || '默认模型';
  const fileRefAttachments = attachments.filter((a) => a.type === 'file_ref');
  const mediaAttachments = attachments.filter((a) => a.type !== 'file_ref');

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
      className="cove-composer-card max-w-[820px] mx-auto rounded-2xl border transition-all relative"
      style={{
        background: 'var(--bg-elevated)',
        borderColor: dragOver ? 'var(--accent)' : 'var(--border-strong)',
        boxShadow: dragOver
          ? '0 0 0 3px var(--accent-soft), 0 4px 16px rgba(15, 23, 42, 0.06)'
          : '0 2px 12px rgba(15, 23, 42, 0.045)',
      }}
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

      {/* Floating @ Workspace File Autocomplete Popover */}
      {mention && (
        <div
          className="absolute bottom-[calc(100%+8px)] left-0 right-0 z-40 rounded-xl border overflow-hidden"
          style={{
            background: 'var(--bg-elevated)',
            borderColor: 'var(--border-strong)',
            boxShadow: 'var(--shadow-modal)',
          }}
        >
          <div
            className="px-3 py-1.5 border-b flex items-center justify-between text-[11.5px]"
            style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
          >
            <span className="inline-flex items-center gap-1.5 font-medium">
              <AtSign size={12} style={{ color: 'var(--accent)' }} />
              <span>引用工作区文件 {mention.query ? `“${mention.query}”` : ''}</span>
            </span>
            <span className="font-mono text-[10.5px]">↑↓ 选择 · Enter 确认 · Esc 关闭</span>
          </div>

          <div className="max-h-[220px] overflow-y-auto p-1">
            {mentionLoading ? (
              <div className="px-3 py-4 text-center text-[12px] flex items-center justify-center gap-1.5" style={{ color: 'var(--text-muted)' }}>
                <Loader2 size={13} className="animate-spin" />
                <span>搜索文件中...</span>
              </div>
            ) : mentionFiles.length === 0 ? (
              <div className="px-3 py-4 text-center text-[12px]" style={{ color: 'var(--text-muted)' }}>
                没有匹配的工作区文件
              </div>
            ) : (
              mentionFiles.map((f, idx) => {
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
                    className="w-full px-2.5 py-1.5 rounded-lg flex items-center gap-2 text-left cursor-pointer transition-colors"
                    style={{
                      background: active ? 'var(--bg-active)' : 'transparent',
                    }}
                  >
                    <FileCode2
                      size={13.5}
                      className="shrink-0"
                      style={{ color: active ? 'var(--accent)' : 'var(--text-muted)' }}
                    />
                    <span className="text-[12.5px] font-medium truncate" style={{ color: 'var(--text-primary)' }}>
                      {f.name}
                    </span>
                    {dir && (
                      <span className="text-[11.5px] font-mono truncate flex-1" style={{ color: 'var(--text-muted)' }}>
                        {dir}
                      </span>
                    )}
                  </button>
                );
              })
            )}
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
            <div className="flex flex-wrap items-center gap-2">
              {mediaAttachments.map((att, idx) => {
                const isImg = (att.mimeType || '').startsWith('image/');
                return (
                  <div
                    key={att.id}
                    className="relative group rounded-xl border overflow-hidden shrink-0"
                    style={{
                      borderColor: 'var(--border-strong)',
                      background: 'var(--bg-surface)',
                    }}
                    title={att.name}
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
                      className="absolute bottom-1 left-1 px-1 py-0.2 rounded text-[10px] font-mono font-semibold leading-tight"
                      style={{ background: 'rgba(15, 23, 42, 0.72)', color: '#ffffff' }}
                    >
                      #{idx + 1}
                    </span>

                    <button
                      type="button"
                      onClick={() => onRemoveAttachment(att.id)}
                      className="absolute top-1 right-1 w-4 h-4 rounded-full flex items-center justify-center cursor-pointer transition-opacity opacity-85 hover:opacity-100"
                      style={{ background: 'rgba(15, 23, 42, 0.76)', color: '#ffffff' }}
                      title="移除附件"
                    >
                      <X size={10} />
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

      {/* Middle: Clean borderless auto-growing textarea */}
      <textarea
        ref={textareaRef}
        rows={1}
        value={prompt}
        onChange={(e) => {
          const val = e.target.value;
          onPromptChange(val);
          const cursor = e.target.selectionStart ?? val.length;
          setMention(detectMentionAtCursor(val, cursor));
        }}
        onClick={(e) => {
          const el = e.currentTarget;
          setMention(detectMentionAtCursor(el.value, el.selectionStart ?? el.value.length));
        }}
        onKeyUp={(e) => {
          if (['ArrowUp', 'ArrowDown', 'Enter', 'Escape', 'Tab'].includes(e.key)) return;
          const el = e.currentTarget;
          setMention(detectMentionAtCursor(el.value, el.selectionStart ?? el.value.length));
        }}
        onPaste={handlePaste}
        onKeyDown={(e) => {
          if (mention && mentionFiles.length > 0) {
            if (e.key === 'ArrowDown') {
              e.preventDefault();
              setMentionIdx((i) => (i + 1) % mentionFiles.length);
              return;
            }
            if (e.key === 'ArrowUp') {
              e.preventDefault();
              setMentionIdx((i) => (i - 1 + mentionFiles.length) % mentionFiles.length);
              return;
            }
            if ((e.key === 'Enter' || e.key === 'Tab') && !e.nativeEvent.isComposing) {
              e.preventDefault();
              selectMentionFile(mentionFiles[mentionIdx] || mentionFiles[0]);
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

          if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            if (canSend) onSend();
          }
        }}
        placeholder={
          isLead
            ? '向主控 Agent 下达任务，输入 @ 引用项目文件，或 Ctrl+V 粘贴截图...'
            : `输入指令、输入 @ 引用工作区文件，或 Ctrl+V 粘贴截图给 ${session.title}...`
        }
        className="w-full px-4 pt-3 pb-1.5 bg-transparent outline-none resize-none text-[14px] leading-[1.6]"
        style={{ color: 'var(--text-primary)', minHeight: '44px', maxHeight: '184px' }}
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
                className="absolute bottom-[calc(100%+8px)] left-0 z-40 w-[224px] rounded-xl border p-1.5 space-y-0.5"
                style={{
                  background: 'var(--bg-elevated)',
                  borderColor: 'var(--border-strong)',
                  boxShadow: 'var(--shadow-modal)',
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
                    <div className="font-medium">📷 屏幕截图</div>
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
                  <FileCode2 size={14.5} style={{ color: '#059669' }} />
                  <div className="min-w-0">
                    <div className="font-medium">📄 引用工作区文件</div>
                    <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                      输入 @ 快速搜索并引用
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
              className="h-8 px-2 rounded-lg inline-flex items-center gap-1.5 text-[12px] font-medium transition-colors cursor-pointer hover:bg-[var(--bg-hover)]"
              style={{
                background:
                  permMode === 'bypassPermissions'
                    ? 'rgba(217, 119, 6, 0.12)'
                    : permMode === 'plan'
                      ? 'var(--accent-soft)'
                      : 'transparent',
                color:
                  permMode === 'bypassPermissions'
                    ? '#d97706'
                    : permMode === 'plan'
                      ? 'var(--accent)'
                      : 'var(--text-secondary)',
              }}
              title={`当前权限模式：${currentPermMeta.label} (${currentPermMeta.tag})`}
            >
              {permMode === 'bypassPermissions' ? (
                <ShieldAlert size={15} />
              ) : permMode === 'acceptEdits' ? (
                <ShieldCheck size={15} style={{ color: '#059669' }} />
              ) : (
                <Shield size={15} />
              )}
              {(permMode === 'bypassPermissions' || permMode === 'plan') && (
                <span className="hidden sm:inline text-[11.5px]">{currentPermMeta.label}</span>
              )}
            </button>

            {permOpen && (
              <div
                className="absolute bottom-[calc(100%+8px)] left-0 z-40 w-[270px] rounded-xl border p-1.5"
                style={{
                  background: 'var(--bg-elevated)',
                  borderColor: 'var(--border-strong)',
                  boxShadow: 'var(--shadow-modal)',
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

        {/* Right side: Borderless Model + Effort selector, Clickable Circular Context Ring, Circular Send/Stop */}
        <div className="flex items-center gap-1.5 shrink-0">
          {/* Borderless inline Model + Effort selector */}
          <div ref={modelRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setModelOpen((v) => !v);
                setPlusOpen(false);
                setPermOpen(false);
                setContextOpen(false);
              }}
              className="h-8 px-2.5 rounded-lg inline-flex items-center gap-1.5 text-[12px] transition-colors cursor-pointer hover:bg-[var(--bg-hover)]"
              style={{ color: 'var(--text-secondary)' }}
              title="切换模型、推理强度或 CLI 预设"
            >
              <span className="font-medium max-w-[165px] truncate" style={{ color: 'var(--text-primary)' }}>
                {displayModel}
              </span>
              <span className="text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
                {effortLabel}
              </span>
              <ChevronDown size={13} style={{ color: 'var(--text-muted)' }} />
            </button>

            {modelOpen && (
              <div
                className="absolute bottom-[calc(100%+8px)] right-0 z-40 w-[280px] rounded-xl border p-2 space-y-2"
                style={{
                  background: 'var(--bg-elevated)',
                  borderColor: 'var(--border-strong)',
                  boxShadow: 'var(--shadow-modal)',
                }}
              >
                {/* Effort segmented picker */}
                <div>
                  <div
                    className="px-1.5 pb-1 text-[10.5px] font-semibold uppercase tracking-wide"
                    style={{ color: 'var(--text-muted)' }}
                  >
                    推理强度 (Effort)
                  </div>
                  <div
                    className="grid grid-cols-3 gap-1 p-0.5 rounded-lg border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                  >
                    {EFFORT_OPTIONS.map((opt) => {
                      const active = opt.value === effort;
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          onClick={() => onEffortChange(opt.value)}
                          className="py-1 rounded-md text-[11.5px] font-medium cursor-pointer transition-colors"
                          style={{
                            background: active ? 'var(--bg-elevated)' : 'transparent',
                            color: active ? 'var(--text-primary)' : 'var(--text-muted)',
                            boxShadow: active ? '0 1px 2px rgba(15, 23, 42, 0.08)' : 'none',
                          }}
                        >
                          {opt.label}
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* Models for active adapter */}
                <div className="border-t pt-1.5" style={{ borderColor: 'var(--border)' }}>
                  <div
                    className="px-1.5 pb-1 text-[10.5px] font-semibold uppercase tracking-wide"
                    style={{ color: 'var(--text-muted)' }}
                  >
                    模型 ({activeAdapter?.name || session.adapterId})
                  </div>
                  <div className="max-h-[150px] overflow-y-auto space-y-0.5">
                    {allModels.length === 0 && (
                      <div className="px-2 py-1 text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
                        无预设模型
                      </div>
                    )}
                    {allModels.map((m) => {
                      const active = m === session.model;
                      return (
                        <button
                          key={m}
                          type="button"
                          onClick={() => {
                            onModelChange(m);
                            setModelOpen(false);
                          }}
                          className="w-full flex items-center justify-between gap-2 px-2 py-1.5 rounded-lg text-left text-[12px] font-mono cursor-pointer hover:bg-[var(--bg-hover)]"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'transparent',
                            color: active ? 'var(--accent)' : 'var(--text-primary)',
                          }}
                        >
                          <span className="truncate">{m}</span>
                          {active && <Check size={13} className="shrink-0" />}
                        </button>
                      );
                    })}
                  </div>

                  {/* Custom model inline input */}
                  <div className="mt-1">
                    {!addingCustom ? (
                      <button
                        type="button"
                        onClick={() => setAddingCustom(true)}
                        className="w-full flex items-center gap-1.5 px-2 py-1.5 rounded-lg text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
                        style={{ color: 'var(--accent)' }}
                      >
                        <Plus size={12} />
                        <span>输入自定义模型 ID...</span>
                      </button>
                    ) : (
                      <div className="flex items-center gap-1 px-1 py-1">
                        <input
                          ref={customInputRef}
                          type="text"
                          value={customModel}
                          onChange={(e) => setCustomModel(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter') {
                              e.preventDefault();
                              commitCustomModel();
                            } else if (e.key === 'Escape') {
                              setAddingCustom(false);
                            }
                          }}
                          placeholder="如 deepseek-chat / claude-opus-4-6"
                          className="flex-1 min-w-0 px-2 py-1 rounded-md text-[11.5px] font-mono border outline-none"
                          style={{
                            background: 'var(--bg-canvas)',
                            borderColor: 'var(--border-strong)',
                            color: 'var(--text-primary)',
                          }}
                        />
                        <button
                          type="button"
                          onClick={commitCustomModel}
                          className="px-2 py-1 rounded-md text-[11px] font-medium text-white cursor-pointer"
                          style={{ background: 'var(--accent)' }}
                        >
                          确定
                        </button>
                      </div>
                    )}
                  </div>
                </div>

                {/* Switch Adapter profile */}
                <div className="border-t pt-1.5" style={{ borderColor: 'var(--border)' }}>
                  <div
                    className="px-1.5 pb-1 text-[10.5px] font-semibold uppercase tracking-wide"
                    style={{ color: 'var(--text-muted)' }}
                  >
                    切换 CLI 预设
                  </div>
                  <div className="max-h-[120px] overflow-y-auto space-y-0.5">
                    {adapters.map((ad) => {
                      const active = ad.id === session.adapterId;
                      return (
                        <button
                          key={ad.id}
                          type="button"
                          onClick={() => {
                            if (!active) onAdapterChange(ad.id);
                            setModelOpen(false);
                          }}
                          className="w-full flex items-center justify-between gap-2 px-2 py-1 rounded-lg text-left text-[12px] cursor-pointer hover:bg-[var(--bg-hover)]"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'transparent',
                            color: active ? 'var(--accent)' : 'var(--text-secondary)',
                          }}
                        >
                          <span className="inline-flex items-center gap-1.5 truncate">
                            <Bot size={12} className="shrink-0" />
                            <span className="truncate">{ad.name}</span>
                          </span>
                          {active && <Check size={12} className="shrink-0" />}
                        </button>
                      );
                    })}
                  </div>
                </div>
              </div>
            )}
          </div>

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
              className="h-8 px-1.5 rounded-lg inline-flex items-center gap-1.5 hover:bg-[var(--bg-hover)] transition-colors cursor-pointer select-none"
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
                className="absolute bottom-[calc(100%+8px)] right-0 z-40 w-[290px] rounded-xl border p-3 space-y-3"
                style={{
                  background: 'var(--bg-elevated)',
                  borderColor: 'var(--border-strong)',
                  boxShadow: 'var(--shadow-modal)',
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
                    className="grid grid-cols-3 gap-1.5 pt-1 text-[11px] font-mono"
                    style={{ color: 'var(--text-secondary)' }}
                  >
                    <div className="rounded-lg px-2 py-1.5" style={{ background: 'var(--bg-surface)' }}>
                      <div className="text-[10px]" style={{ color: 'var(--text-muted)' }}>
                        Input
                      </div>
                      <div className="font-semibold">{formatTokens(usageStats.lastInput)}</div>
                    </div>
                    <div className="rounded-lg px-2 py-1.5" style={{ background: 'var(--bg-surface)' }}>
                      <div className="text-[10px]" style={{ color: 'var(--text-muted)' }}>
                        Cache
                      </div>
                      <div className="font-semibold">
                        {formatTokens(usageStats.lastCacheRead + usageStats.lastCacheCreate)}
                      </div>
                    </div>
                    <div className="rounded-lg px-2 py-1.5" style={{ background: 'var(--bg-surface)' }}>
                      <div className="text-[10px]" style={{ color: 'var(--text-muted)' }}>
                        Output
                      </div>
                      <div className="font-semibold">{formatTokens(usageStats.lastOutput)}</div>
                    </div>
                  </div>
                </div>

                {/* Context Window Size Selector */}
                <div className="border-t pt-2.5 space-y-1.5" style={{ borderColor: 'var(--border)' }}>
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
                          className="py-1.5 rounded-lg border text-[12px] font-mono font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                            borderColor: active ? 'var(--accent)' : 'var(--border)',
                            color: active ? 'var(--accent)' : 'var(--text-primary)',
                          }}
                        >
                          {preset.label}
                        </button>
                      );
                    })}
                  </div>
                </div>
              </div>
            )}
          </div>

          {/* Circular dark Send / Stop button */}
          {isRunning ? (
            <button
              type="button"
              onClick={onStop}
              className="w-8 h-8 rounded-full flex items-center justify-center transition-transform active:scale-95 cursor-pointer"
              style={{
                background: 'var(--text-primary)',
                color: 'var(--bg-canvas)',
              }}
              title="停止当前执行"
            >
              <Square size={11} fill="currentColor" />
            </button>
          ) : (
            <button
              type="button"
              disabled={!canSend}
              onClick={onSend}
              className="w-8 h-8 rounded-full flex items-center justify-center transition-all active:scale-95 cursor-pointer disabled:opacity-30 disabled:cursor-not-allowed"
              style={{
                background: 'var(--text-primary)',
                color: 'var(--bg-canvas)',
              }}
              title="发送 (Enter)"
            >
              <ArrowUp size={16} strokeWidth={2.4} />
            </button>
          )}
        </div>
      </div>
    </div>
  );
};
