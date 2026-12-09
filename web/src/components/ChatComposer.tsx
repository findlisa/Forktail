import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowUp,
  Bot,
  Check,
  ChevronDown,
  Columns2,
  FileText,
  Loader2,
  Plus,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Square,
  X,
} from 'lucide-react';
import type {
  AdapterStatus,
  AttachmentItem,
  ChatMessage,
  EffortLevel,
  MessageUsage,
  PermissionMode,
  Session,
} from '../types';

interface ChatComposerProps {
  session: Session;
  secondarySession: Session | null;
  splitMode: boolean;
  broadcastSplit: boolean;
  onToggleBroadcast: (next: boolean) => void;
  adapters: AdapterStatus[];
  activeAdapter?: AdapterStatus;
  messages: ChatMessage[];
  prompt: string;
  onPromptChange: (val: string) => void;
  attachments: AttachmentItem[];
  uploading: boolean;
  onUploadFiles: (files: File[]) => Promise<void>;
  onRemoveAttachment: (id: string) => void;
  onPermissionChange: (mode: PermissionMode) => void;
  onEffortChange: (effort: EffortLevel) => void;
  onModelChange: (model: string) => void;
  onAdapterChange: (adapterId: string) => void;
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

function estimateContextWindow(model: string, adapterKind?: string): number {
  const m = (model || '').toLowerCase();
  if (m.includes('gemini') || adapterKind === 'gemini') return 1_000_000;
  if (m.includes('claude') || adapterKind === 'claude') return 200_000;
  if (m.includes('deepseek')) return 128_000;
  if (m.includes('gpt-5') || m.includes('codex')) return 200_000;
  return 128_000;
}

function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

export const ChatComposer: React.FC<ChatComposerProps> = ({
  session,
  secondarySession,
  splitMode,
  broadcastSplit,
  onToggleBroadcast,
  adapters,
  activeAdapter,
  messages,
  prompt,
  onPromptChange,
  attachments,
  uploading,
  onUploadFiles,
  onRemoveAttachment,
  onPermissionChange,
  onEffortChange,
  onModelChange,
  onAdapterChange,
  sending,
  isRunning,
  onSend,
  onStop,
  textareaRef,
}) => {
  const [permOpen, setPermOpen] = useState(false);
  const [modelOpen, setModelOpen] = useState(false);
  const [addingCustom, setAddingCustom] = useState(false);
  const [customModel, setCustomModel] = useState('');
  const [dragOver, setDragOver] = useState(false);

  const fileInputRef = useRef<HTMLInputElement>(null);
  const permRef = useRef<HTMLDivElement>(null);
  const modelRef = useRef<HTMLDivElement>(null);
  const customInputRef = useRef<HTMLInputElement>(null);

  const permMode: PermissionMode = session.permissionMode || 'acceptEdits';
  const effort: EffortLevel = session.effort || 'medium';
  const effortLabel = effort === 'low' ? 'Low' : effort === 'high' ? 'High' : 'Medium';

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
    if (!permOpen && !modelOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (permOpen && permRef.current && !permRef.current.contains(target)) {
        setPermOpen(false);
      }
      if (modelOpen && modelRef.current && !modelRef.current.contains(target)) {
        setModelOpen(false);
        setAddingCustom(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    return () => document.removeEventListener('mousedown', onMouseDown);
  }, [permOpen, modelOpen]);

  useEffect(() => {
    if (addingCustom) {
      setTimeout(() => customInputRef.current?.focus(), 20);
    }
  }, [addingCustom]);

  // Compute cumulative token usage & context ratio
  const usageStats = useMemo(() => {
    let totalIn = 0;
    let totalOut = 0;
    let latestContextTokens = 0;
    let contextWindow = estimateContextWindow(session.model || activeAdapter?.defaultModel || '', activeAdapter?.kind);

    for (const m of messages) {
      if (!m.usageJson || m.usageJson === '{}') continue;
      try {
        const u: MessageUsage = JSON.parse(m.usageJson);
        const inTok = (u.inputTokens || 0) + (u.cacheReadTokens || 0) + (u.cacheCreationTokens || 0);
        const outTok = u.outputTokens || 0;
        totalIn += inTok;
        totalOut += outTok;
        if (inTok + outTok > 0) {
          latestContextTokens = inTok + outTok;
        }
        if (u.contextWindow && u.contextWindow > 0) {
          contextWindow = u.contextWindow;
        }
      } catch {
        // ignore invalid usageJson
      }
    }

    const activeTokens = latestContextTokens > 0 ? latestContextTokens : totalIn + totalOut;
    const pct = contextWindow > 0 ? Math.min(100, Math.round((activeTokens / contextWindow) * 100)) : 0;
    return { totalIn, totalOut, activeTokens, contextWindow, pct };
  }, [messages, session.model, activeAdapter]);

  const allModels = useMemo(() => {
    const list = [...(activeAdapter?.models || [])];
    if (session.model && !list.includes(session.model)) {
      list.push(session.model);
    }
    return list;
  }, [activeAdapter, session.model]);

  const handlePaste = async (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    const files: File[] = [];
    for (let i = 0; i < items.length; i++) {
      const item = items[i];
      if (item.kind === 'file') {
        const f = item.getAsFile();
        if (f) {
          // Ensure pasted screenshots get a clean filename
          const ext = f.type === 'image/jpeg' ? '.jpg' : f.type === 'image/webp' ? '.webp' : f.type === 'image/gif' ? '.gif' : '.png';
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
  const canSend = (prompt.trim().length > 0 || attachments.length > 0) && !sending && !uploading;

  // Context ring SVG geometry
  const ringRadius = 7.5;
  const ringCircumference = 2 * Math.PI * ringRadius;
  const ringOffset = ringCircumference * (1 - Math.min(1, usageStats.pct / 100));
  const ringStroke =
    usageStats.pct >= 85 ? '#dc2626' : usageStats.pct >= 60 ? '#d97706' : 'var(--accent)';

  const displayModel = session.model || activeAdapter?.defaultModel || activeAdapter?.name || '默认模型';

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
      className="cove-composer-card max-w-4xl mx-auto rounded-2xl border transition-all relative"
      style={{
        background: 'var(--bg-elevated)',
        borderColor: dragOver ? 'var(--accent)' : 'var(--border-strong)',
        boxShadow: dragOver
          ? '0 0 0 3px var(--accent-soft), 0 4px 16px rgba(15, 23, 42, 0.06)'
          : '0 2px 10px rgba(15, 23, 42, 0.04)',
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

      {/* Drag overlay hint */}
      {dragOver && (
        <div
          className="absolute inset-0 z-20 rounded-2xl flex items-center justify-center pointer-events-none text-[13px] font-medium"
          style={{ background: 'var(--accent-soft)', color: 'var(--accent)', opacity: 0.92 }}
        >
          松开即可添加图片或文件附件
        </div>
      )}

      {/* Top row: Attachment thumbnails */}
      {(attachments.length > 0 || uploading) && (
        <div className="px-3.5 pt-3 pb-1 flex flex-wrap items-center gap-2">
          {attachments.map((att, idx) => {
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
                {isImg ? (
                  <img
                    src={att.url}
                    alt={att.name}
                    className="w-14 h-14 object-cover block"
                  />
                ) : (
                  <div className="h-14 px-2.5 flex items-center gap-1.5 max-w-[150px]">
                    <FileText size={16} className="shrink-0" style={{ color: 'var(--accent)' }} />
                    <span className="text-[11.5px] truncate" style={{ color: 'var(--text-primary)' }}>
                      {att.name}
                    </span>
                  </div>
                )}

                {/* #1 index badge */}
                <span
                  className="absolute bottom-1 left-1 px-1 py-0.2 rounded text-[10px] font-mono font-semibold leading-tight"
                  style={{ background: 'rgba(15, 23, 42, 0.72)', color: '#ffffff' }}
                >
                  #{idx + 1}
                </span>

                {/* Top-right × remove button */}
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

          {uploading && (
            <div
              className="w-14 h-14 rounded-xl border flex items-center justify-center"
              style={{ borderColor: 'var(--border)', background: 'var(--bg-surface)', color: 'var(--text-muted)' }}
            >
              <Loader2 size={16} className="animate-spin" />
            </div>
          )}
        </div>
      )}

      {/* Middle: Clean borderless auto-growing textarea */}
      <textarea
        ref={textareaRef}
        rows={1}
        value={prompt}
        onChange={(e) => onPromptChange(e.target.value)}
        onPaste={handlePaste}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            if (canSend) onSend();
          }
        }}
        placeholder={
          splitMode && broadcastSplit && secondarySession
            ? `同时发送给「${session.title}」与「${secondarySession.title}」... (Ctrl+V 可直接粘贴截图)`
            : `输入指令、拖拽或 Ctrl+V 粘贴截图给 ${session.title}...`
        }
        className="w-full px-4 pt-3 pb-1.5 bg-transparent outline-none resize-none text-[13.5px] leading-[1.55]"
        style={{ color: 'var(--text-primary)', minHeight: '44px', maxHeight: '184px' }}
      />

      {/* Bottom minimalist toolbar */}
      <div className="px-2.5 pb-2.5 pt-1 flex items-center justify-between gap-2">
        {/* Left side: + upload, Shield permission mode, optional split sync chip */}
        <div className="flex items-center gap-1 min-w-0">
          <button
            type="button"
            onClick={() => fileInputRef.current?.click()}
            disabled={uploading}
            className="w-8 h-8 rounded-lg flex items-center justify-center hover:bg-[var(--bg-hover)] transition-colors cursor-pointer disabled:opacity-50"
            style={{ color: 'var(--text-secondary)' }}
            title="添加图片或本地文件（PNG/JPEG/WebP/GIF/TXT/MD/JSON，≤10MB）"
          >
            <Plus size={17} />
          </button>

          {/* Shield Permission Mode Picker */}
          <div ref={permRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setPermOpen((v) => !v);
                setModelOpen(false);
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
                      <span
                        className="w-2 h-2 rounded-full mt-1.5 shrink-0"
                        style={{ background: opt.color }}
                      />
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
                      {active && (
                        <Check size={14} className="mt-0.5 shrink-0" style={{ color: 'var(--accent)' }} />
                      )}
                    </button>
                  );
                })}
              </div>
            )}
          </div>

          {/* Split-mode sync toggle chip */}
          {splitMode && secondarySession && (
            <button
              type="button"
              onClick={() => onToggleBroadcast(!broadcastSplit)}
              className="h-7 px-2.5 ml-0.5 rounded-full inline-flex items-center gap-1 text-[11.5px] font-medium border transition-colors cursor-pointer"
              style={{
                background: broadcastSplit ? 'var(--accent-soft)' : 'transparent',
                borderColor: broadcastSplit ? 'var(--accent)' : 'var(--border)',
                color: broadcastSplit ? 'var(--accent)' : 'var(--text-muted)',
              }}
              title="开启后将提示词同时发送到左右双屏做 A/B 对比"
            >
              <Columns2 size={12} />
              <span>同步双屏</span>
            </button>
          )}
        </div>

        {/* Right side: Borderless Model + Effort selector, Circular Context Ring, Circular Send/Stop */}
        <div className="flex items-center gap-2 shrink-0">
          {/* Borderless inline Model + Effort selector */}
          <div ref={modelRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setModelOpen((v) => !v);
                setPermOpen(false);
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

          {/* Circular Context Usage Ring */}
          <div
            className="w-7 h-7 rounded-full flex items-center justify-center select-none"
            title={
              usageStats.totalIn > 0 || usageStats.totalOut > 0
                ? `上下文占用 ${usageStats.pct}% (${formatTokens(usageStats.activeTokens)} / ${formatTokens(usageStats.contextWindow)})\n累计输入: ${usageStats.totalIn.toLocaleString()} tokens\n累计输出: ${usageStats.totalOut.toLocaleString()} tokens`
                : `上下文窗口: ${formatTokens(usageStats.contextWindow)} tokens (0% 已用)`
            }
          >
            <svg width="20" height="20" viewBox="0 0 20 20" className="-rotate-90">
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
