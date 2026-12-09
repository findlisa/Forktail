import React, { useEffect, useRef } from 'react';
import { Bot, ChevronRight, Clock, Cpu, Loader2, Square, Terminal as TermIcon, User, Wrench } from 'lucide-react';
import type { AdapterStatus, ChatMessage, Session, Step } from '../types';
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
}

function parseSteps(stepsJson: string): Step[] {
  if (!stepsJson || stepsJson === '[]') return [];
  try {
    const parsed = JSON.parse(stepsJson);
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
}) => {
  const bottomRef = useRef<HTMLDivElement>(null);
  const isRunning = session.status === 'running' || session.status === 'starting';

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
  }, [messages.length, messages[messages.length - 1]?.content, messages[messages.length - 1]?.stepsJson]);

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
              在下方输入指令，Enter 发送 · Shift+Enter 换行
            </div>
          </div>
        ) : (
          <div className="max-w-3xl mx-auto space-y-4">
            {messages.map((msg, idx) => {
              const isUser = msg.role === 'user';
              const steps = parseSteps(msg.stepsJson);
              const isLastStreaming = !isUser && idx === messages.length - 1 && isRunning;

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
                      <div className="whitespace-pre-wrap text-[13.5px] leading-[1.55] break-words">{msg.content}</div>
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

                    {(msg.durationMs !== undefined || msg.model) && !isLastStreaming && (
                      <div
                        className="mt-2.5 pt-2 border-t flex items-center gap-3 text-[11px]"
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
    </div>
  );
};
