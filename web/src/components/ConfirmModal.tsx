import React, { useEffect, useState } from 'react';
import { AlertTriangle, Loader2, Trash2, X } from 'lucide-react';

export interface ConfirmDialogState {
  title: string;
  description: string;
  detail?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: 'danger' | 'warning' | 'primary';
  onConfirm: () => Promise<void> | void;
}

interface ConfirmModalProps {
  dialog: ConfirmDialogState | null;
  onClose: () => void;
}

export const ConfirmModal: React.FC<ConfirmModalProps> = ({ dialog, onClose }) => {
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!dialog) {
      setBusy(false);
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [dialog, busy, onClose]);

  if (!dialog) return null;

  const tone = dialog.tone || 'danger';
  const accentBg =
    tone === 'danger' ? 'var(--status-err)' : tone === 'warning' ? 'var(--status-warn)' : 'var(--ink-bg)';
  const iconBg =
    tone === 'danger'
      ? 'var(--status-err-bg)'
      : tone === 'warning'
        ? 'var(--status-warn-bg)'
        : 'var(--accent-soft)';

  const handleConfirm = async () => {
    if (busy) return;
    setBusy(true);
    try {
      await dialog.onConfirm();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={() => {
        if (!busy) onClose();
      }}
    >
      <div
        className="cove-pop w-full max-w-[430px] rounded-2xl overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div className="px-5 pt-5 pb-4 flex items-start gap-3.5">
          <div
            className="w-9 h-9 rounded-xl flex items-center justify-center shrink-0 mt-0.5"
            style={{ background: iconBg, color: accentBg }}
          >
            {tone === 'danger' ? <Trash2 size={17} /> : <AlertTriangle size={17} />}
          </div>

          <div className="flex-1 min-w-0">
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-[14.5px] font-semibold tracking-tight" style={{ color: 'var(--text-primary)' }}>
                {dialog.title}
              </h3>
              <button
                type="button"
                disabled={busy}
                onClick={onClose}
                className="p-1 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer disabled:opacity-40"
                style={{ color: 'var(--text-muted)' }}
              >
                <X size={15} />
              </button>
            </div>

            <p className="mt-1.5 text-[12.5px] leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
              {dialog.description}
            </p>

            {dialog.detail && (
              <div
                className="mt-2.5 px-3 py-2 rounded-lg border text-[11.5px] font-mono whitespace-pre-wrap break-words max-h-28 overflow-y-auto"
                style={{
                  background: 'var(--bg-surface)',
                  borderColor: 'var(--border)',
                  color: 'var(--text-muted)',
                }}
              >
                {dialog.detail}
              </div>
            )}
          </div>
        </div>

        <div
          className="px-5 py-3 border-t flex items-center justify-end gap-2"
          style={{ borderColor: 'var(--border)', background: 'var(--bg-surface)' }}
        >
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="px-3.5 py-1.5 rounded-lg border text-[12.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50"
            style={{
              background: 'var(--bg-elevated)',
              borderColor: 'var(--border-strong)',
              color: 'var(--text-secondary)',
            }}
          >
            {dialog.cancelLabel || '取消'}
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={handleConfirm}
            className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer disabled:opacity-60 hover:opacity-90"
            style={{ background: accentBg }}
          >
            {busy && <Loader2 size={13} className="animate-spin" />}
            <span>{busy ? '处理中...' : dialog.confirmLabel || '确认删除'}</span>
          </button>
        </div>
      </div>
    </div>
  );
};
