import React, { useMemo, useState } from 'react';
import { CheckCircle2, ChevronDown, ChevronUp, Circle, Loader2 } from 'lucide-react';
import type { TodoItem } from '../types';

interface TaskChecklistProps {
  todos: TodoItem[];
  open?: boolean;
  onToggle?: () => void;
}

export const TaskChecklist: React.FC<TaskChecklistProps> = ({ todos, open, onToggle }) => {
  const [internalCollapsed, setInternalCollapsed] = useState(false);

  const safeTodos = Array.isArray(todos) ? todos : [];
  const completedCount = useMemo(
    () => safeTodos.filter((t) => t.status === 'completed').length,
    [safeTodos],
  );

  if (safeTodos.length === 0) return null;
  if (open === false) return null;

  const collapsed = open === undefined ? internalCollapsed : false;
  const pct = safeTodos.length > 0 ? Math.round((completedCount / safeTodos.length) * 100) : 0;

  return (
    <div
      className="max-w-[760px] mx-auto mb-2 rounded-xl overflow-hidden transition-all"
      style={{
        background: 'var(--bg-surface)',
        boxShadow: 'inset 0 0 0 1px var(--border)',
      }}
    >
      <button
        type="button"
        onClick={() => (onToggle ? onToggle() : setInternalCollapsed((v) => !v))}
        className="w-full px-3.5 py-2 flex items-center justify-between gap-2 text-left cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
      >
        <span className="text-[12px] font-medium" style={{ color: 'var(--text-secondary)' }}>
          执行清单
        </span>

        <div className="flex items-center gap-2 shrink-0" style={{ color: 'var(--text-muted)' }}>
          <div className="w-20 h-1.5 rounded-full overflow-hidden" style={{ background: 'var(--bg-hover)' }}>
            <div
              className="h-full rounded-full transition-all duration-300"
              style={{
                width: `${pct}%`,
                background: pct === 100 ? 'var(--status-ok-dot)' : 'var(--accent)',
              }}
            />
          </div>
          <span className="text-[11px] font-mono tabular-nums">
            {completedCount}/{safeTodos.length}
          </span>
          {collapsed ? <ChevronUp size={13.5} /> : <ChevronDown size={13.5} />}
        </div>
      </button>

      {!collapsed && (
        <div
          className="px-3.5 pb-2.5 pt-1.5 space-y-1.5 border-t max-h-44 overflow-y-auto"
          style={{ borderColor: 'var(--border)' }}
        >
          {safeTodos.map((item, idx) => {
            const isCompleted = item.status === 'completed';
            const isInProgress = item.status === 'in_progress';
            const label = isInProgress && item.activeForm ? item.activeForm : item.content;

            return (
              <div
                key={item.id || idx}
                className="flex items-start gap-2 text-[12.5px] leading-[1.45]"
              >
                <span className="mt-[2px] shrink-0">
                  {isCompleted ? (
                    <CheckCircle2 size={13.5} style={{ color: 'var(--status-ok-dot)' }} />
                  ) : isInProgress ? (
                    <Loader2 size={13.5} className="animate-spin" style={{ color: 'var(--accent)' }} />
                  ) : (
                    <Circle size={13.5} style={{ color: 'var(--text-faint)' }} />
                  )}
                </span>
                <span
                  className={`flex-1 min-w-0 break-words ${
                    isCompleted ? 'line-through' : isInProgress ? 'font-medium' : ''
                  }`}
                  style={{
                    color: isCompleted
                      ? 'var(--text-muted)'
                      : isInProgress
                        ? 'var(--text-primary)'
                        : 'var(--text-secondary)',
                  }}
                >
                  {label}
                </span>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
};
