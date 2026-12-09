import React, { useMemo, useState } from 'react';
import { CheckCircle2, ChevronDown, ChevronUp, Circle, ListChecks, Loader2 } from 'lucide-react';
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
  const allDone = completedCount === safeTodos.length;

  return (
    <div
      className="max-w-[820px] mx-auto mb-2 rounded-2xl border overflow-hidden transition-all"
      style={{
        background: 'var(--bg-elevated)',
        borderColor: 'var(--border)',
        boxShadow: '0 1px 3px rgba(15, 23, 42, 0.04)',
      }}
    >
      <button
        type="button"
        onClick={() => (onToggle ? onToggle() : setInternalCollapsed((v) => !v))}
        className="w-full px-3.5 py-2 flex items-center justify-between gap-2 text-left cursor-pointer hover:bg-[var(--bg-surface)] transition-colors"
      >
        <div className="flex items-center gap-2 min-w-0">
          <ListChecks
            size={15}
            className="shrink-0"
            style={{ color: allDone ? '#059669' : 'var(--text-secondary)' }}
          />
          <span className="text-[12.5px] font-medium" style={{ color: 'var(--text-primary)' }}>
            任务
          </span>
        </div>

        <div className="flex items-center gap-1.5 shrink-0" style={{ color: 'var(--text-muted)' }}>
          <span className="text-[12px] font-mono tabular-nums">
            {completedCount}/{todos.length}
          </span>
          {collapsed ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
        </div>
      </button>

      {!collapsed && (
        <div
          className="px-3.5 pb-2.5 pt-1.5 space-y-1.5 border-t max-h-44 overflow-y-auto"
          style={{ borderColor: 'var(--border)' }}
        >
          {todos.map((item, idx) => {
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
                    <CheckCircle2 size={14} style={{ color: '#10b981' }} />
                  ) : isInProgress ? (
                    <Loader2 size={14} className="animate-spin" style={{ color: 'var(--accent)' }} />
                  ) : (
                    <Circle size={14} style={{ color: 'var(--border-strong)' }} />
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
