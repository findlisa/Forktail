import React, { useEffect, useMemo, useState } from 'react';
import { ArrowLeft, Loader2, Plus, RotateCcw, Search, Trash2 } from 'lucide-react';
import { api } from '../api';
import type { SkillItem } from '../types';

interface SkillsSettingsPanelProps {
  onFlashNotice: (msg: string) => void;
  onConfigUpdated?: () => void;
  onCountChange?: (enabled: number, total: number) => void;
}

type SkillCatKey = 'all' | 'orchestration' | 'engineering' | 'review' | 'custom';

const CAT_LABELS: Record<string, string> = {
  orchestration: '编排',
  engineering: '工程',
  review: '审查',
  security: '审查',
  architecture: '编排',
  docs: '编排',
};

function normalizeCategory(sk: SkillItem): Exclude<SkillCatKey, 'all'> {
  if (!sk.builtin) return 'custom';
  if (sk.category === 'orchestration' || sk.category === 'architecture' || sk.category === 'docs') {
    return 'orchestration';
  }
  if (sk.category === 'review' || sk.category === 'security') {
    return 'review';
  }
  return 'engineering';
}

function getCategoryLabel(sk: SkillItem): string {
  if (!sk.builtin) return '自定义';
  return CAT_LABELS[sk.category] || '工程';
}

function buildNewSkillTemplate(): string {
  return `---
name: 我的自定义 Skill
description: 当任务命中指定场景时，按此规范执行检查与交付
source: custom
category: engineering
roles: [lead, worker]
---

# 我的自定义 Skill

## 适用场景
- 描述何时触发此 Skill

## 执行步骤
1. 先阅读相关上下文与现有实现，不凭猜测修改代码
2. 保持改动最小化并补充对应测试验证
3. 输出结构化中文结论与关键改动文件
`;
}

const MiniSwitch: React.FC<{ checked: boolean; onChange: () => void }> = ({ checked, onChange }) => (
  <button
    type="button"
    role="switch"
    aria-checked={checked}
    onClick={onChange}
    className="relative inline-flex h-[20px] w-[34px] shrink-0 items-center rounded-full transition-colors cursor-pointer"
    style={{ background: checked ? 'var(--accent)' : 'var(--border-strong)' }}
  >
    <span
      className="inline-block h-[15px] w-[15px] rounded-full bg-white shadow-sm transition-transform"
      style={{ transform: checked ? 'translateX(16.5px)' : 'translateX(2.5px)' }}
    />
  </button>
);

export const SkillsSettingsPanel: React.FC<SkillsSettingsPanelProps> = ({
  onFlashNotice,
  onConfigUpdated,
  onCountChange,
}) => {
  const [loading, setLoading] = useState(true);
  const [skills, setSkills] = useState<SkillItem[]>([]);
  const [skillsDir, setSkillsDir] = useState('');

  const [query, setQuery] = useState('');
  const [catFilter, setCatFilter] = useState<SkillCatKey>('all');

  // Push editor state (null = list view; 'new' = create custom; string = editing skill id)
  const [editingId, setEditingId] = useState<string | null>(null);
  const [newId, setNewId] = useState('');
  const [draftContent, setDraftContent] = useState('');
  const [saving, setSaving] = useState(false);

  const loadSkills = async () => {
    setLoading(true);
    try {
      const res = await api.listSkills();
      const list = res.skills || [];
      setSkills(list);
      setSkillsDir(res.skillsDir || '');
      onCountChange?.(list.filter((s) => s.enabled).length, list.length);
    } catch (err: any) {
      onFlashNotice(`加载 Skills 失败: ${err.message}`);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadSkills();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const hasCustomSkills = useMemo(() => skills.some((s) => !s.builtin), [skills]);

  const filteredSkills = useMemo(() => {
    const q = query.trim().toLowerCase();
    return skills.filter((sk) => {
      if (catFilter !== 'all' && normalizeCategory(sk) !== catFilter) return false;
      if (
        q &&
        !sk.name.toLowerCase().includes(q) &&
        !sk.description.toLowerCase().includes(q) &&
        !sk.id.toLowerCase().includes(q)
      ) {
        return false;
      }
      return true;
    });
  }, [skills, catFilter, query]);

  const editingSkill = useMemo(
    () => (editingId && editingId !== 'new' ? skills.find((s) => s.id === editingId) || null : null),
    [skills, editingId],
  );

  const handleToggleEnabled = async (sk: SkillItem) => {
    const next = !sk.enabled;
    const optimistic = skills.map((item) => (item.id === sk.id ? { ...item, enabled: next } : item));
    setSkills(optimistic);
    onCountChange?.(optimistic.filter((s) => s.enabled).length, optimistic.length);
    try {
      await api.updateSkill(sk.id, { enabled: next });
      onFlashNotice(`${next ? '已启用' : '已停用'} ${sk.name}`);
      onConfigUpdated?.();
    } catch (err: any) {
      setSkills(skills);
      onCountChange?.(skills.filter((s) => s.enabled).length, skills.length);
      onFlashNotice(`更新失败: ${err.message}`);
    }
  };

  const handleOpenEdit = (sk: SkillItem) => {
    setEditingId(sk.id);
    setNewId(sk.id);
    setDraftContent(sk.content);
  };

  const handleOpenNew = () => {
    setEditingId('new');
    setNewId(`custom-skill-${Math.random().toString(36).slice(2, 5)}`);
    setDraftContent(buildNewSkillTemplate());
  };

  const handleSave = async () => {
    setSaving(true);
    try {
      if (editingId === 'new') {
        const cleanId = newId.trim().toLowerCase().replace(/[^a-z0-9-_]+/g, '-');
        if (!cleanId) {
          onFlashNotice('请输入英文或数字形式的 Skill ID');
          return;
        }
        const res = await api.createSkill(cleanId, draftContent);
        await loadSkills();
        setEditingId(null);
        onFlashNotice(`已创建 ${res.skill.name}`);
      } else if (editingSkill) {
        await api.updateSkill(editingSkill.id, { content: draftContent });
        await loadSkills();
        setEditingId(null);
        onFlashNotice(`已保存 ${editingSkill.name}`);
      }
    } catch (err: any) {
      onFlashNotice(`保存失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleResetOrDelete = async () => {
    if (!editingSkill) return;
    setSaving(true);
    try {
      const res = await api.deleteSkill(editingSkill.id);
      await loadSkills();
      onConfigUpdated?.();
      if (res.reset) {
        const latest = (await api.listSkills()).skills.find((s) => s.id === editingSkill.id);
        if (latest) setDraftContent(latest.content);
        onFlashNotice(`已恢复默认模板：${editingSkill.name}`);
      } else {
        setEditingId(null);
        onFlashNotice(`已删除 ${editingSkill.name}`);
      }
    } catch (err: any) {
      onFlashNotice(`操作失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  if (loading && skills.length === 0) {
    return (
      <div className="py-12 flex items-center justify-center gap-2 text-[12.5px]" style={{ color: 'var(--text-muted)' }}>
        <Loader2 size={14} className="animate-spin" />
        <span>正在加载 Skills...</span>
      </div>
    );
  }

  // Focused Full-Width Editor View
  if (editingId !== null) {
    const isNew = editingId === 'new';
    const filePreview = skillsDir
      ? `${skillsDir}\\${(isNew ? newId.trim() || 'skill-id' : editingSkill?.id || '')}\\SKILL.md`
      : `${isNew ? newId.trim() || 'skill-id' : editingSkill?.id || ''}/SKILL.md`;

    return (
      <div className="space-y-3 max-w-[620px]">
        <div className="flex items-center justify-between gap-2">
          <button
            type="button"
            onClick={() => setEditingId(null)}
            className="h-7 px-2.5 rounded-[7px] inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
            style={{
              background: 'var(--bg-elevated)',
              boxShadow: 'var(--shadow-card)',
              color: 'var(--text-secondary)',
            }}
          >
            <ArrowLeft size={13} />
            <span>返回列表</span>
          </button>

          <div className="flex items-center gap-2">
            {!isNew && editingSkill && (
              <button
                type="button"
                disabled={saving}
                onClick={handleResetOrDelete}
                className="h-7 px-2.5 rounded-[7px] inline-flex items-center gap-1 text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50"
                style={{
                  background: 'var(--bg-elevated)',
                  boxShadow: 'var(--shadow-card)',
                  color: editingSkill.builtin ? 'var(--text-secondary)' : 'var(--status-err)',
                }}
              >
                {editingSkill.builtin ? <RotateCcw size={12} /> : <Trash2 size={12} />}
                <span>{editingSkill.builtin ? '恢复默认' : '删除'}</span>
              </button>
            )}
            <button
              type="button"
              disabled={saving}
              onClick={handleSave}
              className="h-[30px] px-3 rounded-[8px] inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer hover:opacity-90 disabled:opacity-55 transition-opacity"
              style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
            >
              <span>{saving ? '保存中...' : '保存 Skill'}</span>
            </button>
          </div>
        </div>

        <div className="flex items-center gap-2.5">
          <input
            type="text"
            disabled={!isNew}
            value={isNew ? newId : editingSkill?.id || ''}
            onChange={(e) => setNewId(e.target.value)}
            placeholder="skill-id（英文小写与连字符）"
            className="h-[30px] w-[210px] px-2.5 rounded-[8px] border text-[12px] font-mono outline-none disabled:opacity-60"
            style={{
              background: 'var(--bg-canvas)',
              borderColor: 'var(--border-strong)',
              color: 'var(--text-primary)',
            }}
          />
          <span className="text-[11px] font-mono truncate flex-1" style={{ color: 'var(--text-muted)' }} title={filePreview}>
            {filePreview}
          </span>
        </div>

        <textarea
          value={draftContent}
          onChange={(e) => setDraftContent(e.target.value)}
          spellCheck={false}
          className="w-full h-[380px] p-3.5 rounded-[10px] border text-[12px] font-mono leading-[1.65] resize-none outline-none"
          style={{
            background: 'var(--bg-surface)',
            borderColor: 'var(--border-strong)',
            color: 'var(--text-primary)',
          }}
        />
      </div>
    );
  }

  // Clean Single-Layer List View
  const catOptions: { key: SkillCatKey; label: string }[] = [
    { key: 'all', label: '全部' },
    { key: 'orchestration', label: '编排' },
    { key: 'engineering', label: '工程' },
    { key: 'review', label: '审查' },
    ...(hasCustomSkills ? [{ key: 'custom' as SkillCatKey, label: '自定义' }] : []),
  ];

  return (
    <div className="space-y-3.5 max-w-[620px]">
      {/* Single-row Search + Category Segmented + New Skill CTA */}
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex items-center gap-2 flex-1 min-w-0">
          <div className="relative flex-1 max-w-[220px] min-w-[140px]">
            <Search
              size={13}
              className="absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none"
              style={{ color: 'var(--text-muted)' }}
            />
            <input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索 Skill..."
              className="w-full h-[30px] pl-7 pr-2.5 rounded-[8px] border text-[12px] outline-none"
              style={{
                background: 'var(--bg-canvas)',
                borderColor: 'var(--border-strong)',
                color: 'var(--text-primary)',
              }}
            />
          </div>

          <div
            className="inline-flex items-center p-[2.5px] rounded-[8px] gap-0.5 shrink-0"
            style={{ background: 'var(--bg-hover)' }}
          >
            {catOptions.map((c) => {
              const active = catFilter === c.key;
              return (
                <button
                  key={c.key}
                  type="button"
                  onClick={() => setCatFilter(c.key)}
                  className="h-[24px] px-2 rounded-[6px] text-[11.5px] cursor-pointer transition-all whitespace-nowrap"
                  style={{
                    background: active ? 'var(--bg-elevated)' : 'transparent',
                    color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                    fontWeight: active ? 550 : 450,
                    boxShadow: active ? 'var(--shadow-row)' : 'none',
                  }}
                >
                  {c.label}
                </button>
              );
            })}
          </div>
        </div>

        <button
          type="button"
          onClick={handleOpenNew}
          className="h-[30px] px-3 rounded-[8px] inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer hover:opacity-90 transition-opacity shrink-0"
          style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
        >
          <Plus size={13} strokeWidth={2.2} />
          <span>新建 Skill</span>
        </button>
      </div>

      {/* Hairline-Divided Skill Rows */}
      <div
        className="rounded-[12px]"
        style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
      >
        {filteredSkills.length === 0 ? (
          <div className="py-10 text-center text-[12px]" style={{ color: 'var(--text-muted)' }}>
            未找到匹配的 Skill
          </div>
        ) : (
          filteredSkills.map((sk, idx) => {
            const isFirst = idx === 0;
            const isLast = idx === filteredSkills.length - 1;
            const radiusClass =
              isFirst && isLast
                ? 'rounded-[12px]'
                : isFirst
                  ? 'rounded-t-[12px]'
                  : isLast
                    ? 'rounded-b-[12px]'
                    : '';
            return (
              <div
                key={sk.id}
                className={`flex items-center justify-between gap-3.5 px-3.5 py-2.5 transition-colors hover:bg-[var(--bg-hover)] ${radiusClass}`}
                style={idx > 0 ? { borderTop: '1px solid var(--border-subtle)' } : undefined}
              >
                <div className="min-w-0 flex-1 cursor-pointer" onClick={() => handleOpenEdit(sk)}>
                  <div className="flex items-center gap-1.5">
                    <span className="text-[13px] font-medium truncate" style={{ color: 'var(--text-primary)' }}>
                      {sk.name}
                    </span>
                    <span
                      className="text-[10.5px] px-1.5 py-[1px] rounded-[5px] shrink-0"
                      style={{ background: 'var(--bg-hover)', color: 'var(--text-muted)' }}
                    >
                      {getCategoryLabel(sk)}
                    </span>
                    {sk.customized && (
                      <span
                        className="text-[10px] px-1.5 py-[1px] rounded-[5px] shrink-0"
                        style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                      >
                        已定制
                      </span>
                    )}
                  </div>
                  <div className="text-[11.5px] mt-0.5 truncate" style={{ color: 'var(--text-muted)' }}>
                    {sk.description || sk.id}
                  </div>
                </div>

                <div className="flex items-center gap-2.5 shrink-0">
                  <button
                    type="button"
                    onClick={() => handleOpenEdit(sk)}
                    className="h-6 px-2 rounded-[6px] text-[11px] font-medium cursor-pointer transition-colors hover:text-[var(--text-primary)]"
                    style={{ background: 'var(--bg-hover)', color: 'var(--text-secondary)' }}
                  >
                    编辑
                  </button>
                  <MiniSwitch checked={sk.enabled} onChange={() => handleToggleEnabled(sk)} />
                </div>
              </div>
            );
          })
        )}
      </div>
    </div>
  );
};
