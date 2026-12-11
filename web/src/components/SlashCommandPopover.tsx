import React from 'react';
import { X } from 'lucide-react';
import type { SlashCommandDef } from './slashCommands';

interface SlashCommandPopoverProps {
  commands: SlashCommandDef[];
  activeIdx: number;
  onHover: (idx: number) => void;
  onSelect: (cmd: SlashCommandDef) => void;
}

export const SlashCommandPopover: React.FC<SlashCommandPopoverProps> = ({
  commands,
  activeIdx,
  onHover,
  onSelect,
}) => {
  if (commands.length === 0) return null;

  return (
    <div
      className="cove-pop absolute bottom-[calc(100%+8px)] left-0 right-0 z-40 rounded-xl overflow-hidden"
      style={{
        background: 'var(--bg-elevated)',
        boxShadow: 'var(--shadow-popover)',
      }}
    >
      <div className="p-1.5 space-y-0.5">
        {commands.map((cmd, idx) => {
          const active = idx === activeIdx;
          const Icon = cmd.Icon;
          return (
            <button
              key={cmd.id}
              type="button"
              onMouseDown={(e) => {
                e.preventDefault();
                onSelect(cmd);
              }}
              onMouseEnter={() => onHover(idx)}
              className="w-full px-3 py-2 rounded-lg flex items-center gap-2.5 text-left cursor-pointer transition-colors"
              style={{
                background: active ? 'var(--bg-hover)' : 'transparent',
              }}
            >
              <Icon
                size={15}
                strokeWidth={1.9}
                className="shrink-0"
                style={{ color: active ? 'var(--accent)' : 'var(--text-secondary)' }}
              />
              <span
                className="text-[13px] font-semibold shrink-0 font-mono"
                style={{ color: 'var(--text-primary)' }}
              >
                {cmd.name}
              </span>
              <span
                className="text-[12.5px] truncate flex-1"
                style={{ color: 'var(--text-muted)' }}
              >
                {cmd.description}
              </span>
              {cmd.readOnly && (
                <span
                  className="px-1.5 py-0.5 rounded-md text-[10.5px] font-medium shrink-0"
                  style={{
                    background: 'var(--accent-soft)',
                    color: 'var(--accent)',
                  }}
                >
                  只读
                </span>
              )}
            </button>
          );
        })}
      </div>

      <div
        className="px-3 py-1.5 border-t flex items-center justify-between text-[11px]"
        style={{
          borderColor: 'var(--border)',
          background: 'var(--bg-surface)',
          color: 'var(--text-muted)',
        }}
      >
        <span>输入 / 选择执行模式</span>
        <span className="font-mono">↑↓ · Enter · Esc</span>
      </div>
    </div>
  );
};

interface ActiveSlashPillProps {
  command: SlashCommandDef;
  onClear: () => void;
}

export const ActiveSlashPill: React.FC<ActiveSlashPillProps> = ({ command, onClear }) => {
  const Icon = command.Icon;
  return (
    <div className="px-3.5 pt-2.5 pb-0 flex items-center">
      <div
        className="inline-flex items-center gap-1.5 pl-2.5 pr-1.5 py-1 rounded-lg text-[12px]"
        style={{
          background: 'var(--accent-soft)',
          boxShadow: 'inset 0 0 0 1px var(--accent-border)',
          color: 'var(--accent)',
        }}
      >
        <Icon size={13} strokeWidth={2} className="shrink-0" />
        <span className="font-mono font-semibold">/{command.name}</span>
        <span className="text-[11.5px] opacity-85">{command.activeLabel}</span>
        <button
          type="button"
          onClick={onClear}
          className="ml-0.5 p-0.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
          style={{ color: 'var(--accent)' }}
          title={`取消 /${command.name} 模式`}
        >
          <X size={11.5} />
        </button>
      </div>
    </div>
  );
};
