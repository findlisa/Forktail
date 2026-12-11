import React, { useEffect, useState } from 'react';
import { BookOpen, Loader2, Save, X } from 'lucide-react';
import { api } from '../api';

interface LeadMemoryModalProps {
  repoId: string;
  repoName: string;
  onNotify: (msg: string) => void;
  onClose: () => void;
}

export const LeadMemoryModal: React.FC<LeadMemoryModalProps> = ({
  repoId,
  repoName,
  onNotify,
  onClose,
}) => {
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [memory, setMemory] = useState('');
  const [filePath, setFilePath] = useState('');

  useEffect(() => {
    let active = true;
    (async () => {
      try {
        const res = await api.getLeadMemory(repoId);
        if (!active) return;
        setMemory(res.memory || '');
        setFilePath(res.path || '');
      } catch (err: any) {
        onNotify(`加载项目记忆失败: ${err.message}`);
      } finally {
        if (active) setLoading(false);
      }
    })();
    return () => {
      active = false;
    };
  }, [repoId, onNotify]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  const handleSave = async () => {
    setSaving(true);
    try {
      await api.putLeadMemory(repoId, memory);
      onNotify('主控项目交接记忆 (MEMORY.md) 已保存');
      onClose();
    } catch (err: any) {
      onNotify(`保存失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={onClose}
    >
      <div
        className="cove-pop w-full max-w-[680px] rounded-2xl overflow-hidden flex flex-col max-h-[82vh]"
        style={{
          background: 'var(--bg-elevated)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div
          className="px-5 py-3.5 border-b flex items-center justify-between gap-3"
          style={{ borderColor: 'var(--border)' }}
        >
          <div className="min-w-0 flex items-center gap-2">
            <BookOpen size={16} style={{ color: 'var(--accent)' }} />
            <div className="min-w-0">
              <div className="text-[14px] font-semibold truncate">项目交接记忆 · {repoName}</div>
              {filePath && (
                <div className="text-[11px] font-mono truncate" style={{ color: 'var(--text-muted)' }}>
                  {filePath}
                </div>
              )}
            </div>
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

        <div className="p-5 flex-1 min-h-0 flex flex-col gap-3">
          <div className="text-[12px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
            每次主控压缩上下文后，系统会自动提炼并写入此文件；之后每一轮新对话都会自动注入该精简记忆，确保主控既轻量又不忘关键决策。您也可以随时手动编辑。
          </div>

          {loading ? (
            <div className="py-12 flex items-center justify-center gap-2 text-[12.5px]" style={{ color: 'var(--text-muted)' }}>
              <Loader2 size={14} className="animate-spin" />
              <span>加载中...</span>
            </div>
          ) : (
            <textarea
              value={memory}
              onChange={(e) => setMemory(e.target.value)}
              rows={14}
              placeholder="暂未生成交接记忆。可点击上下文环内的「一键压缩上下文」，或在此直接记录项目目标、关键约束与待办..."
              className="flex-1 w-full p-3.5 rounded-xl border text-[12.5px] font-mono leading-relaxed outline-none resize-y min-h-[240px]"
              style={{
                background: 'var(--bg-canvas)',
                borderColor: 'var(--border-strong)',
                color: 'var(--text-primary)',
              }}
            />
          )}

          <div className="flex items-center justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              className="px-3.5 py-1.5 rounded-lg border text-[12.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
            >
              取消
            </button>
            <button
              type="button"
              disabled={saving || loading}
              onClick={handleSave}
              className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer disabled:opacity-50"
              style={{ background: 'var(--accent)' }}
            >
              {saving ? <Loader2 size={13} className="animate-spin" /> : <Save size={13} />}
              <span>保存记忆</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
