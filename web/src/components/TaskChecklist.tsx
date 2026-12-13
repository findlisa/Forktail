import React, { useState } from 'react';
import { CheckCircle2, ChevronDown, Circle, Loader2 } from 'lucide-react';
import type { TodoItem } from '../types';

interface TaskChecklistProps {
  todos: TodoItem[];
}

export const TaskChecklist: React.FC<TaskChecklistProps> = ({ todos }) => {
  const [expanded, setExpanded] = useState(false);
  if (todos.length === 0) return null;
  const completedCount = todos.filter((item) => item.status === 'completed').length;

  return (
    <div
      className="marc-chat-column mb-2 rounded-xl overflow-hidden transition-all"
      style={{
        background: 'var(--bg-surface)',
        boxShadow: 'inset 0 0 0 1px var(--border)',
      }}
    >
      <button
        type="button"
        onClick={() => setExpanded((value) => !value)}
        aria-expanded={expanded}
        className="w-full px-3.5 py-2 flex items-center justify-between gap-2 text-left cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
      >
        <span className="text-[12px] font-medium" style={{ color: 'var(--text-secondary)' }}>
          任务进度
        </span>

        <div className="flex items-center gap-2 shrink-0" style={{ color: 'var(--text-muted)' }}>
          <span className="text-[11px] font-mono tabular-nums">
            {completedCount}/{todos.length}
          </span>
          <ChevronDown size={13.5} className={expanded ? 'rotate-180' : undefined} />
        </div>
      </button>

      {expanded && (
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
