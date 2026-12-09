import React from 'react';
import { Bot, CheckCircle2, Sparkles, Terminal, X, XCircle } from 'lucide-react';
import type { AdapterStatus } from '../types';

interface NewAgentModalProps {
  adapters: AdapterStatus[];
  onSelect: (adapter: AdapterStatus) => void;
  onClose: () => void;
}

export const NewAgentModal: React.FC<NewAgentModalProps> = ({ adapters, onSelect, onClose }) => {
  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4"
      style={{ background: 'rgba(15, 23, 42, 0.42)' }}
      onMouseDown={onClose}
    >
      <div
        className="w-full max-w-2xl rounded-2xl border overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          borderColor: 'var(--border-strong)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div
          className="px-5 py-3.5 flex items-center justify-between border-b"
          style={{ borderColor: 'var(--border)' }}
        >
          <div>
            <h3 className="text-[15px] font-semibold">新建 Agent / 终端会话</h3>
            <p className="text-[12px]" style={{ color: 'var(--text-muted)' }}>
              选择一个 CLI 预设在当前 Worktree 目录启动（每个会话独立隔离环境变量）
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
          >
            <X size={16} />
          </button>
        </div>

        <div className="p-5 grid grid-cols-1 sm:grid-cols-2 gap-3 max-h-[70vh] overflow-y-auto">
          {adapters.map((ad) => (
            <button
              key={ad.id}
              type="button"
              onClick={() => onSelect(ad)}
              className="text-left p-3.5 rounded-xl border transition-all cursor-pointer hover:border-[var(--accent)]"
              style={{
                background: 'var(--bg-surface)',
                borderColor: 'var(--border)',
              }}
            >
              <div className="flex items-start justify-between gap-2 mb-1.5">
                <div className="flex items-center gap-2">
                  <span
                    className="w-7 h-7 rounded-lg flex items-center justify-center shrink-0"
                    style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                  >
                    {ad.kind === 'shell' ? (
                      <Terminal size={15} />
                    ) : ad.kind === 'trae' ? (
                      <Sparkles size={15} />
                    ) : (
                      <Bot size={15} />
                    )}
                  </span>
                  <div>
                    <div className="text-[13.5px] font-semibold leading-tight">{ad.name}</div>
                    <div className="text-[11px] font-mono mt-0.5" style={{ color: 'var(--text-muted)' }}>
                      {ad.command}
                    </div>
                  </div>
                </div>

                <span
                  className="inline-flex items-center gap-1 text-[11px] font-medium px-2 py-0.5 rounded-full shrink-0"
                  style={{
                    background: ad.available ? 'rgba(16,185,129,0.12)' : 'rgba(148,163,184,0.16)',
                    color: ad.available ? '#059669' : 'var(--text-muted)',
                  }}
                >
                  {ad.available ? <CheckCircle2 size={11} /> : <XCircle size={11} />}
                  <span>{ad.available ? '已就绪' : '未检测到'}</span>
                </span>
              </div>

              {(ad.models?.length ?? 0) > 0 ? (
                <div className="mt-2 flex flex-wrap gap-1">
                  {(ad.models || []).slice(0, 3).map((m) => (
                    <span
                      key={m}
                      className="text-[10.5px] font-mono px-1.5 py-0.5 rounded"
                      style={{
                        background: 'var(--bg-canvas)',
                        border: '1px solid var(--border)',
                        color: 'var(--text-secondary)',
                      }}
                    >
                      {m}
                    </span>
                  ))}
                </div>
              ) : (
                <div className="mt-2 text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
                  交互式本地命令行 / 脚本执行
                </div>
              )}
            </button>
          ))}
        </div>
      </div>
    </div>
  );
};
