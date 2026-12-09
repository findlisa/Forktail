import React, { useEffect, useRef, useState } from 'react';
import { Check, ChevronDown, Plus } from 'lucide-react';

interface ModelSelectorProps {
  value: string;
  models: string[];
  placeholder?: string;
  compact?: boolean;
  onChange: (model: string) => void;
}

export const ModelSelector: React.FC<ModelSelectorProps> = ({
  value,
  models,
  placeholder = '默认模型',
  compact = false,
  onChange,
}) => {
  const [open, setOpen] = useState(false);
  const [addingCustom, setAddingCustom] = useState(false);
  const [customVal, setCustomVal] = useState('');
  const rootRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDocClick = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
        setAddingCustom(false);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    return () => document.removeEventListener('mousedown', onDocClick);
  }, [open]);

  useEffect(() => {
    if (addingCustom) {
      setTimeout(() => inputRef.current?.focus(), 20);
    }
  }, [addingCustom]);

  const allModels = Array.from(new Set([...(models || []), ...(value ? [value] : [])]));

  const commitCustom = () => {
    const trimmed = customVal.trim();
    if (trimmed) {
      onChange(trimmed);
    }
    setCustomVal('');
    setAddingCustom(false);
    setOpen(false);
  };

  return (
    <div ref={rootRef} className="relative inline-block">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className={`inline-flex items-center gap-1.5 rounded-md border transition-colors cursor-pointer ${
          compact ? 'px-2 py-0.5 text-[11.5px]' : 'px-2.5 py-1 text-[12px]'
        }`}
        style={{
          background: 'var(--bg-surface)',
          borderColor: 'var(--border)',
          color: 'var(--text-primary)',
        }}
        title="切换模型或输入自定义模型 ID"
      >
        <span className="font-mono max-w-[175px] truncate">{value || placeholder}</span>
        <ChevronDown size={12} style={{ color: 'var(--text-muted)' }} />
      </button>

      {open && (
        <div
          className="absolute z-40 mt-1 min-w-[230px] rounded-lg border py-1"
          style={{
            background: 'var(--bg-elevated)',
            borderColor: 'var(--border-strong)',
            boxShadow: 'var(--shadow-modal)',
            bottom: compact ? undefined : 'calc(100% + 4px)',
            top: compact ? '100%' : undefined,
            left: 0,
          }}
        >
          <div className="max-h-[210px] overflow-y-auto">
            {allModels.length === 0 && (
              <div className="px-3 py-1.5 text-[12px]" style={{ color: 'var(--text-muted)' }}>
                无预设模型
              </div>
            )}
            {allModels.map((m) => (
              <button
                key={m}
                type="button"
                onClick={() => {
                  onChange(m);
                  setOpen(false);
                  setAddingCustom(false);
                }}
                className="w-full flex items-center justify-between gap-2 px-3 py-1.5 text-left text-[12px] font-mono transition-colors cursor-pointer hover:opacity-90"
                style={{
                  background: m === value ? 'var(--accent-soft)' : 'transparent',
                  color: m === value ? 'var(--accent)' : 'var(--text-primary)',
                }}
              >
                <span className="truncate">{m}</span>
                {m === value && <Check size={13} />}
              </button>
            ))}
          </div>

          <div style={{ borderTop: '1px solid var(--border)' }} className="mt-1 pt-1 px-2">
            {!addingCustom ? (
              <button
                type="button"
                onClick={() => setAddingCustom(true)}
                className="w-full flex items-center gap-1.5 px-1.5 py-1.5 rounded text-[12px] cursor-pointer"
                style={{ color: 'var(--accent)' }}
              >
                <Plus size={13} />
                <span>自定义模型名...</span>
              </button>
            ) : (
              <div className="flex items-center gap-1 py-1">
                <input
                  ref={inputRef}
                  type="text"
                  value={customVal}
                  onChange={(e) => setCustomVal(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      commitCustom();
                    } else if (e.key === 'Escape') {
                      setAddingCustom(false);
                    }
                  }}
                  placeholder="输入内网/自定义模型 ID"
                  className="flex-1 min-w-0 px-2 py-1 rounded text-[12px] font-mono border outline-none"
                  style={{
                    background: 'var(--bg-canvas)',
                    borderColor: 'var(--border-strong)',
                    color: 'var(--text-primary)',
                  }}
                />
                <button
                  type="button"
                  onClick={commitCustom}
                  className="px-2 py-1 rounded text-[11.5px] font-medium text-white cursor-pointer"
                  style={{ background: 'var(--accent)' }}
                >
                  确定
                </button>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
};
