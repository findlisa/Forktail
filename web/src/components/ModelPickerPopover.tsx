import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Check, ChevronDown, Plus, RefreshCw } from 'lucide-react';
import { getAdapterDisplayDefault, getAdapterModelInfos } from '../api';
import type { AdapterStatus, EffortLevel, ModelInfo } from '../types';
import { ModelIcon } from './ModelIcon';

export const DEFAULT_CONTEXT_WINDOW = 128_000;
export const MAX_CONTEXT_WINDOW = 1_000_000;

export const CONTEXT_WINDOW_OPTIONS: { value: number; short: string; label: string }[] = [
  { value: 64_000, short: '64K', label: '小 · 64K' },
  { value: 128_000, short: '128K', label: '中 · 128K' },
  { value: 200_000, short: '200K', label: '大 · 200K' },
  { value: 1_000_000, short: '1M', label: '超大 · 1M' },
  { value: 0, short: '自动', label: '自动' },
];

const EFFORT_OPTIONS: { value: EffortLevel; label: string }[] = [
  { value: 'low', label: 'Low' },
  { value: 'medium', label: 'Medium' },
  { value: 'high', label: 'High' },
];

function modelSourceLabel(source?: string): string {
  switch (source) {
    case 'api':
      return 'API';
    case 'cli':
      return 'CLI';
    case 'cache':
      return '缓存';
    case 'config':
      return '配置';
    case 'alias':
      return '别名';
    case 'custom':
      return '自定义';
    default:
      return '';
  }
}

export function formatContextShort(cw: number): string {
  if (cw <= 0) return '自动';
  if (cw >= 1_000_000) return `${Math.round(cw / 1_000_000)}M`;
  return `${Math.round(cw / 1000)}K`;
}

interface ModelPickerPopoverProps {
  adapters: AdapterStatus[];
  activeAdapter?: AdapterStatus;
  selectedAdapterId: string;
  selectedModel: string;
  effort: EffortLevel;
  contextWindow: number;
  compact?: boolean;
  open: boolean;
  onToggleOpen: () => void;
  onClose: () => void;
  onAdapterChange: (adapterId: string) => void;
  onModelChange: (model: string) => void;
  onEffortChange: (effort: EffortLevel) => void;
  onContextWindowChange: (cw: number) => void;
  onRefreshModels?: (adapterId: string) => Promise<unknown>;
  onNotify?: (msg: string) => void;
}

export const ModelPickerPopover: React.FC<ModelPickerPopoverProps> = ({
  adapters,
  activeAdapter,
  selectedAdapterId,
  selectedModel,
  effort,
  contextWindow,
  compact = false,
  open,
  onToggleOpen,
  onClose,
  onAdapterChange,
  onModelChange,
  onEffortChange,
  onContextWindowChange,
  onRefreshModels,
  onNotify,
}) => {
  const wrapRef = useRef<HTMLDivElement>(null);
  const customInputRef = useRef<HTMLInputElement>(null);
  const [addingCustom, setAddingCustom] = useState(false);
  const [customModel, setCustomModel] = useState('');
  const [refreshing, setRefreshing] = useState(false);

  useEffect(() => {
    if (!open) {
      setAddingCustom(false);
      return;
    }
    const onDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        onClose();
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [open, onClose]);

  useEffect(() => {
    if (addingCustom) {
      window.setTimeout(() => customInputRef.current?.focus(), 20);
    }
  }, [addingCustom]);

  const selectableAdapters = useMemo(() => {
    const nonShell = adapters.filter((a) => a.kind !== 'shell' || a.id === selectedAdapterId);
    // By default, hide inactive / uninstalled CLIs from selectors unless currently selected (or if none are available).
    const activeOnly = nonShell.filter((a) => a.available || a.id === selectedAdapterId);
    const base = activeOnly.length > 0 ? activeOnly : nonShell;
    return [...base].sort((a, b) => {
      if (a.available !== b.available) return a.available ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
  }, [adapters, selectedAdapterId]);

  const modelInfos = useMemo<ModelInfo[]>(() => {
    const list = getAdapterModelInfos(activeAdapter);
    if (selectedModel && !list.some((m) => m.id === selectedModel)) {
      list.push({ id: selectedModel, source: 'custom' });
    }
    return list;
  }, [activeAdapter, selectedModel]);

  const detectedDefault = getAdapterDisplayDefault(activeAdapter);
  const displayAdapter = activeAdapter?.name || selectedAdapterId;
  const displayModel = selectedModel || detectedDefault || activeAdapter?.name || 'CLI 默认';
  const effortLabel = effort === 'low' ? 'Low' : effort === 'high' ? 'High' : 'Medium';

  const commitCustomModel = () => {
    const trimmed = customModel.trim();
    if (trimmed) {
      onModelChange(trimmed);
    }
    setCustomModel('');
    setAddingCustom(false);
    onClose();
  };

  const handleRefresh = async () => {
    if (!onRefreshModels || !activeAdapter || refreshing) return;
    setRefreshing(true);
    try {
      await onRefreshModels(activeAdapter.id);
      onNotify?.(`已刷新 ${activeAdapter.name} 模型列表`);
    } catch (err: any) {
      onNotify?.(`刷新模型失败: ${err.message}`);
    } finally {
      setRefreshing(false);
    }
  };

  return (
    <div ref={wrapRef} className="relative min-w-0">
      <button
        type="button"
        onClick={onToggleOpen}
        className="cove-btn-ghost h-8 max-w-full px-2 rounded-lg inline-flex items-center gap-1.5 text-[12px] cursor-pointer"
        style={{ color: 'var(--text-secondary)' }}
        title={compact ? `${displayModel} · ${formatContextShort(contextWindow)} · ${effortLabel}` : '切换 CLI 引擎、模型、推理强度与上下文窗口'}
        aria-label={`模型设置：${displayModel}`}
        aria-expanded={open}
      >
        <ModelIcon modelId={displayModel} size={13} variant={compact ? 'mono' : 'color'} />
        <span className="font-medium max-w-[160px] truncate" style={{ color: 'var(--text-primary)' }}>
          {displayModel}
        </span>
        {!compact && (
          <span className="hidden sm:inline text-[11px] font-mono" style={{ color: 'var(--text-muted)' }}>
            {formatContextShort(contextWindow)} · {effortLabel}
          </span>
        )}
        <ChevronDown size={12} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
      </button>

      {open && (
        <div
          className={`cove-pop absolute bottom-[calc(100%+8px)] right-0 z-40 rounded-xl p-3 space-y-2.5 ${compact ? 'w-[min(312px,calc(100cqw-3rem))] max-h-[45dvh] overflow-y-auto' : 'w-[312px]'}`}
          style={{
            background: 'var(--bg-elevated)',
            boxShadow: 'var(--shadow-popover)',
          }}
        >
          {/* 1. CLI Engine Pills */}
          <div>
            <div className="text-[11px] font-semibold mb-1.5" style={{ color: 'var(--text-muted)' }}>
              CLI 引擎
            </div>
            <div className="flex flex-wrap gap-1.5">
              {selectableAdapters.map((ad) => {
                const active = ad.id === selectedAdapterId;
                return (
                  <button
                    key={ad.id}
                    type="button"
                    onClick={() => {
                      if (!active) onAdapterChange(ad.id);
                    }}
                    className="inline-flex items-center gap-1.5 px-2 py-1 rounded-md text-[11.5px] font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'transparent',
                      color: active ? 'var(--accent)' : 'var(--text-secondary)',
                    }}
                  >
                    <span
                      className="w-1.5 h-1.5 rounded-full shrink-0"
                      style={{ background: ad.available ? 'var(--status-ok-dot)' : 'var(--text-faint)' }}
                    />
                    <span>{ad.name}</span>
                  </button>
                );
              })}
            </div>
          </div>

          {/* 2. Model List + Refresh + Custom */}
          <div className="pt-2 border-t" style={{ borderColor: 'var(--border)' }}>
            <div className="flex items-center justify-between gap-2 mb-1.5">
              <span className="text-[11px] font-semibold" style={{ color: 'var(--text-muted)' }}>
                模型 ({activeAdapter?.name || selectedAdapterId})
              </span>
              {onRefreshModels && activeAdapter && activeAdapter.kind !== 'shell' && (
                <button
                  type="button"
                  onClick={handleRefresh}
                  disabled={refreshing}
                  className="inline-flex items-center gap-1 text-[11px] px-1.5 py-0.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer disabled:opacity-50"
                  style={{ color: 'var(--text-secondary)' }}
                  title="重新探测该 CLI 当前可用模型"
                >
                  <RefreshCw size={10.5} className={refreshing ? 'animate-spin' : ''} />
                  <span>刷新</span>
                </button>
              )}
            </div>

            <div className="max-h-[155px] overflow-y-auto space-y-0.5">
              {activeAdapter?.kind !== 'shell' && (
                <button
                  type="button"
                  onClick={() => {
                    onModelChange('');
                    onClose();
                  }}
                  className="w-full px-2 py-1.5 rounded-md text-left text-[12px] flex items-center justify-between gap-2 hover:bg-[var(--bg-hover)] cursor-pointer"
                  style={{
                    background: !selectedModel ? 'var(--accent-soft)' : 'transparent',
                    color: !selectedModel ? 'var(--accent)' : 'var(--text-primary)',
                  }}
                >
                  <span className="truncate">
                    跟随 CLI 默认
                    {detectedDefault && (
                      <span className="ml-1 font-mono text-[10.5px] opacity-75">({detectedDefault})</span>
                    )}
                  </span>
                  {!selectedModel && <Check size={13} className="shrink-0" />}
                </button>
              )}

              {modelInfos.map((m) => {
                const active = m.id === selectedModel;
                const src = modelSourceLabel(m.source);
                return (
                  <button
                    key={m.id}
                    type="button"
                    onClick={() => {
                      onModelChange(m.id);
                      onClose();
                    }}
                    className="w-full px-2 py-1.5 rounded-md text-left text-[12px] font-mono flex items-center justify-between gap-2 hover:bg-[var(--bg-hover)] cursor-pointer"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'transparent',
                      color: active ? 'var(--accent)' : 'var(--text-primary)',
                    }}
                    title={m.name && m.name !== m.id ? `${m.name} (${m.id})` : m.id}
                  >
                    <span className="truncate">{m.id}</span>
                    <span className="inline-flex items-center gap-1 shrink-0">
                      {src && (
                        <span
                          className="text-[10px] font-sans px-1 rounded"
                          style={{ background: 'var(--bg-surface)', color: 'var(--text-muted)' }}
                        >
                          {src}
                        </span>
                      )}
                      {active && <Check size={13} className="shrink-0" />}
                    </span>
                  </button>
                );
              })}
            </div>

            <div className="mt-1">
              {!addingCustom ? (
                <button
                  type="button"
                  onClick={() => setAddingCustom(true)}
                  className="w-full flex items-center gap-1.5 px-2 py-1 rounded-md text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
                  style={{ color: 'var(--accent)' }}
                >
                  <Plus size={12} />
                  <span>输入自定义模型 ID...</span>
                </button>
              ) : (
                <div className="flex items-center gap-1 pt-1">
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
                    placeholder="输入模型 ID"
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
                    className="px-2.5 py-1 rounded-md text-[11px] font-medium cursor-pointer"
                    style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
                  >
                    确定
                  </button>
                </div>
              )}
            </div>
          </div>

          {/* 3. Context Window Size Selector (Default 128K 中等大小) */}
          <div className="pt-2 border-t space-y-1.5" style={{ borderColor: 'var(--border-subtle)' }}>
            <div className="flex items-center justify-between text-[11px]">
              <span className="font-semibold" style={{ color: 'var(--text-muted)' }}>
                上下文窗口大小
              </span>
              <span className="font-mono" style={{ color: 'var(--text-muted)' }}>
                默认中 (128K)
              </span>
            </div>
            <div className="grid grid-cols-3 gap-1.5">
              {CONTEXT_WINDOW_OPTIONS.map((opt) => {
                const active = contextWindow === opt.value;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    onClick={() => onContextWindowChange(opt.value)}
                    className="py-1 px-1.5 rounded-md text-[11.5px] font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                      boxShadow: active ? 'inset 0 0 0 1px var(--accent-border)' : 'none',
                      color: active ? 'var(--accent)' : 'var(--text-secondary)',
                    }}
                  >
                    {opt.label}
                  </button>
                );
              })}
            </div>
          </div>

          {/* 4. Reasoning Effort */}
          <div className="pt-2 border-t flex items-center justify-between gap-2" style={{ borderColor: 'var(--border-subtle)' }}>
            <span className="text-[11px] font-semibold" style={{ color: 'var(--text-muted)' }}>
              推理强度
            </span>
            <div
              className="inline-grid grid-cols-3 gap-0.5 p-0.5 rounded-lg"
              style={{ background: 'var(--bg-surface)' }}
            >
              {EFFORT_OPTIONS.map((opt) => {
                const active = opt.value === effort;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    onClick={() => onEffortChange(opt.value)}
                    className="px-2.5 py-0.5 rounded-md text-[11px] font-medium cursor-pointer transition-all"
                    style={{
                      background: active ? 'var(--bg-elevated)' : 'transparent',
                      color: active ? 'var(--text-primary)' : 'var(--text-muted)',
                      boxShadow: active ? 'var(--shadow-row)' : 'none',
                    }}
                  >
                    {opt.label}
                  </button>
                );
              })}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
