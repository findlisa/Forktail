import React, { useEffect, useRef, useState } from 'react';
import {
  Bot,
  Check,
  ChevronRight,
  Clock,
  CornerDownRight,
  Cpu,
  FileText,
  Loader2,
  ShieldCheck,
  Square,
  Terminal as TermIcon,
  User,
  Wrench,
  X,
} from 'lucide-react';
import type {
  AdapterStatus,
  AttachmentItem,
  ChatMessage,
  MessageAction,
  MessageUsage,
  Session,
  Step,
} from '../types';
import { MarkdownView } from './MarkdownView';
import { ModelSelector } from './ModelSelector';

interface ChatPaneProps {
  session: Session;
  sessionsInWorktree: Session[];
  adapter?: AdapterStatus;
  messages: ChatMessage[];
  splitMode: boolean;
  paneLabel?: string;
  onSelectSession?: (sessionId: string) => void;
  onModelChange: (sessionId: string, model: string) => void;
  onStop: (sessionId: string) => void;
  onActionClick?: (session: Session, message: ChatMessage, action: MessageAction) => Promise<void> | void;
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

function parseUsage(raw?: string): MessageUsage | null {
  if (!raw || raw === '{}') return null;
  try {
    const u = JSON.parse(raw);
    if (u && ((u.inputTokens || 0) > 0 || (u.outputTokens || 0) > 0 || (u.cacheReadTokens || 0) > 0)) {
      return u;
    }
    return null;
  } catch {
    return null;
  }
}

function formatDuration(ms?: number): string {
  if (ms === undefined || ms === null) return '';
  if (ms < 1000) return `${ms}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

function formatTokShort(n: number): string {
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`;
  return String(n);
}

export const ChatPane: React.FC<ChatPaneProps> = ({
  session,
  sessionsInWorktree,
  adapter,
  messages,
  splitMode,
  paneLabel,
  onSelectSession,
  onModelChange,
  onStop,
  onActionClick,
}) => {
  const bottomRef = useRef<HTMLDivElement>(null);
  const [clickedActions, setClickedActions] = useState<Record<string, string>>({});
  const [previewImg, setPreviewImg] = useState<AttachmentItem | null>(null);
  const isRunning = session.status === 'running' || session.status === 'starting';

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
  }, [
    messages.length,
    messages[messages.length - 1]?.content,
    messages[messages.length - 1]?.stepsJson,
    messages[messages.length - 1]?.actionsJson,
  ]);

  const handleActionTrigger = async (msg: ChatMessage, act: MessageAction) => {
    if (clickedActions[msg.id] || isRunning) return;
    setClickedActions((prev) => ({ ...prev, [msg.id]: act.id }));
    try {
      await onActionClick?.(session, msg, act);
    } catch {
      // Allow retry if request failed
      setClickedActions((prev) => {
        const next = { ...prev };
        delete next[msg.id];
        return next;
      });
    }
  };

  return (
    <div className="flex-1 min-w-0 min-h-0 flex flex-col" style={{ background: 'var(--bg-canvas)' }}>
      {splitMode && (
        <div
          className="h-9 px-3 flex items-center justify-between gap-2 shrink-0 border-b"
          style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
        >
          <div className="flex items-center gap-2 min-w-0">
            {paneLabel && (
              <span
                className="text-[10.5px] font-semibold uppercase tracking-wider px-1.5 py-0.5 rounded"
                style={{ background: 'var(--bg-hover)', color: 'var(--text-secondary)' }}
              >
                {paneLabel}
              </span>
            )}
            {onSelectSession ? (
              <select
                value={session.id}
                onChange={(e) => onSelectSession(e.target.value)}
                className="text-[12px] font-medium bg-transparent outline-none cursor-pointer max-w-[160px] truncate"
                style={{ color: 'var(--text-primary)' }}
              >
                {sessionsInWorktree.map((s) => (
                  <option
                    key={s.id}
                    value={s.id}
                    style={{ background: 'var(--bg-elevated)', color: 'var(--text-primary)' }}
                  >
                    {s.title}
                  </option>
                ))}
              </select>
            ) : (
              <span className="text-[12px] font-medium truncate">{session.title}</span>
            )}
          </div>

          <div className="flex items-center gap-2 shrink-0">
            <ModelSelector
              compact
              value={session.model}
              models={adapter?.models || []}
              placeholder={adapter?.defaultModel || '默认模型'}
              onChange={(m) => onModelChange(session.id, m)}
            />
            {isRunning && (
              <button
                type="button"
                onClick={() => onStop(session.id)}
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded text-[11.5px] font-medium text-white cursor-pointer"
                style={{ background: '#dc2626' }}
                title="停止当前生成"
              >
                <Square size={10} fill="currentColor" />
                <span>停止</span>
              </button>
            )}
          </div>
        </div>
      )}

      <div className="flex-1 min-h-0 overflow-y-auto px-4 py-4">
        {messages.length === 0 ? (
          <div className="h-full flex flex-col items-center justify-center text-center max-w-md mx-auto py-8">
            <div
              className="w-11 h-11 rounded-xl flex items-center justify-center mb-3"
              style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
            >
              {adapter?.kind === 'shell' ? <TermIcon size={22} /> : <Bot size={22} />}
            </div>
            <div className="text-[15px] font-semibold mb-1">{session.title}</div>
            <div className="text-[12.5px] mb-3" style={{ color: 'var(--text-secondary)' }}>
              {adapter?.available
                ? `已就绪 · ${session.model || adapter.defaultModel || adapter.command}`
                : `未检测到命令 "${adapter?.command ?? session.adapterId}"，可在「⚙ 设置」中配置绝对路径或环境变量`}
            </div>
            <div className="text-[12px]" style={{ color: 'var(--text-muted)' }}>
              在下方输入指令或粘贴截图，Enter 发送 · Shift+Enter 换行
            </div>
          </div>
        ) : (
          <div className="max-w-3xl mx-auto space-y-4">
            {messages.map((msg, idx) => {
              const isUser = msg.role === 'user';
              const steps = parseJSONArray<Step>(msg.stepsJson);
              const actions = parseJSONArray<MessageAction>(msg.actionsJson);
              const attachments = parseJSONArray<AttachmentItem>(msg.attachmentsJson);
              const usage = parseUsage(msg.usageJson);
              const isLastStreaming = !isUser && idx === messages.length - 1 && isRunning;
              const chosenActionId = clickedActions[msg.id];
              const hasLaterUserReply = idx < messages.length - 1;

              if (isUser) {
                return (
                  <div key={msg.id} className="flex justify-end">
                    <div
                      className="max-w-[84%] rounded-2xl rounded-tr-sm px-3.5 py-2.5 border"
                      style={{
                        background: 'var(--user-bubble)',
                        borderColor: 'var(--user-bubble-border)',
                        color: 'var(--text-primary)',
                      }}
                    >
                      <div className="flex items-center gap-1.5 mb-1 text-[11px]" style={{ color: 'var(--text-muted)' }}>
                        <User size={11} />
                        <span>你</span>
                      </div>

                      {attachments.length > 0 && (
                        <div className="flex flex-wrap gap-2 mb-2">
                          {attachments.map((att, aIdx) => {
                            const isImg = (att.mimeType || '').startsWith('image/');
                            if (isImg) {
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
                        <div className="whitespace-pre-wrap text-[13.5px] leading-[1.55] break-words">
                          {msg.content}
                        </div>
                      )}
                    </div>
                  </div>
                );
              }

              return (
                <div key={msg.id} className="flex justify-start">
                  <div
                    className="w-full rounded-xl px-4 py-3 border"
                    style={{
                      background: 'var(--bg-surface)',
                      borderColor: 'var(--border)',
                    }}
                  >
                    <div className="flex items-center justify-between gap-2 mb-2">
                      <div className="flex items-center gap-2 text-[12px] font-medium">
                        <span
                          className="w-5 h-5 rounded-md flex items-center justify-center"
                          style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                        >
                          <Bot size={13} />
                        </span>
                        <span>{session.title}</span>
                        {isLastStreaming && (
                          <span
                            className="inline-flex items-center gap-1 text-[11px] font-normal px-1.5 py-0.5 rounded-full"
                            style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                          >
                            <Loader2 size={11} className="animate-spin" />
                            <span>执行中...</span>
                          </span>
                        )}
                      </div>
                      {msg.model && (
                        <span
                          className="text-[11px] font-mono px-1.5 py-0.5 rounded"
                          style={{ background: 'var(--bg-hover)', color: 'var(--text-secondary)' }}
                        >
                          {msg.model}
                        </span>
                      )}
                    </div>

                    {steps.length > 0 && (
                      <details
                        className="mb-2.5 rounded-lg border text-[12px]"
                        style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border)' }}
                      >
                        <summary
                          className="px-2.5 py-1.5 cursor-pointer select-none flex items-center gap-1.5 font-medium"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          <Wrench size={12} style={{ color: 'var(--accent)' }} />
                          <span>执行步骤与工具调用 ({steps.length})</span>
                          <ChevronRight size={12} className="ml-auto opacity-60" />
                        </summary>
                        <div className="px-2.5 pb-2 pt-1 space-y-1.5 border-t" style={{ borderColor: 'var(--border)' }}>
                          {steps.map((st, sIdx) => (
                            <div
                              key={st.id || sIdx}
                              className="rounded px-2 py-1.5 font-mono text-[11.5px]"
                              style={{ background: 'var(--bg-surface)', border: '1px solid var(--border)' }}
                            >
                              <div className="flex items-center justify-between gap-2">
                                <span className="font-semibold" style={{ color: 'var(--text-primary)' }}>
                                  {st.name}
                                </span>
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
                              </div>
                              {st.input && (
                                <div
                                  className="mt-1 whitespace-pre-wrap break-all opacity-80 max-h-24 overflow-y-auto"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  {st.input}
                                </div>
                              )}
                              {st.output && (
                                <div
                                  className="mt-1 pt-1 border-t whitespace-pre-wrap break-all max-h-32 overflow-y-auto"
                                  style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                                >
                                  {st.output}
                                </div>
                              )}
                            </div>
                          ))}
                        </div>
                      </details>
                    )}

                    {msg.content ? (
                      <MarkdownView content={msg.content} />
                    ) : isLastStreaming ? (
                      <div className="text-[12.5px] italic" style={{ color: 'var(--text-muted)' }}>
                        正在等待输出...
                      </div>
                    ) : null}

                    {/* Clickable Option Cards & Permission Approval Actions */}
                    {actions.length > 0 && !isLastStreaming && (
                      <div className="mt-3 pt-2.5 border-t flex flex-wrap gap-2" style={{ borderColor: 'var(--border)' }}>
                        {actions.map((act) => {
                          const isSelected = chosenActionId === act.id;
                          const isDisabled = !!chosenActionId || isRunning || hasLaterUserReply;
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

                    {(msg.durationMs !== undefined || msg.model || usage) && !isLastStreaming && (
                      <div
                        className="mt-2.5 pt-2 border-t flex flex-wrap items-center gap-3 text-[11px]"
                        style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                      >
                        {msg.model && (
                          <span className="inline-flex items-center gap-1 font-mono">
                            <Cpu size={11} />
                            {msg.model}
                          </span>
                        )}
                        {msg.durationMs !== undefined && (
                          <span className="inline-flex items-center gap-1">
                            <Clock size={11} />
                            {formatDuration(msg.durationMs)}
                          </span>
                        )}
                        {usage && (
                          <span className="font-mono">
                            {formatTokShort((usage.inputTokens || 0) + (usage.cacheReadTokens || 0))} in /{' '}
                            {formatTokShort(usage.outputTokens || 0)} out
                          </span>
                        )}
                      </div>
                    )}
                  </div>
                </div>
              );
            })}
            <div ref={bottomRef} />
          </div>
        )}
      </div>

      {/* Lightbox preview for attached images */}
      {previewImg && (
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
