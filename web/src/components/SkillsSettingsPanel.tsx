import React, { useEffect, useMemo, useState } from 'react';
import { BookOpen, Check, Copy, Loader2, Plus, RotateCcw, Save, Sparkles, Trash2 } from 'lucide-react';
import { api } from '../api';
import type { PromptTemplateItem, SkillItem } from '../types';

interface SkillsSettingsPanelProps {
  onFlashNotice: (msg: string) => void;
  onConfigUpdated?: () => void;
}

const SOURCE_META: Record<string, { label: string; bg: string; color: string }> = {
  'claude-code': { label: 'Claude Code', bg: 'rgba(217, 119, 6, 0.14)', color: '#b45309' },
  'zhipu-glm': { label: '智谱 GLM', bg: 'rgba(37, 99, 235, 0.14)', color: '#2563eb' },
  antigravity: { label: 'Antigravity', bg: 'rgba(124, 58, 237, 0.14)', color: '#7c3aed' },
  cove: { label: 'Cove 内置', bg: 'rgba(5, 150, 105, 0.14)', color: '#059669' },
  custom: { label: '自定义', bg: 'rgba(100, 116, 139, 0.16)', color: 'var(--text-secondary)' },
  agentskills: { label: 'AgentSkills 标准', bg: 'rgba(14, 165, 233, 0.14)', color: '#0284c7' },
};

type SkillGroupKey = 'all' | 'orchestration' | 'arch_docs' | 'engineering' | 'review_sec' | 'custom';

const SKILL_GROUPS: {
  key: Exclude<SkillGroupKey, 'all'>;
  label: string;
  shortLabel: string;
  desc: string;
  match: (sk: SkillItem) => boolean;
}[] = [
  {
    key: 'orchestration',
    label: '编排与上下文记忆',
    shortLabel: '编排与记忆',
    desc: '主控任务拆解、并行派发与长会话 MEMORY.md 交接',
    match: (sk) => sk.builtin && sk.category === 'orchestration',
  },
  {
    key: 'arch_docs',
    label: '架构方案与技术文档',
    shortLabel: '架构与文档',
    desc: 'PRD 转架构 RFC 方案、立项报告与评审文档沉淀',
    match: (sk) => sk.builtin && (sk.category === 'architecture' || sk.category === 'docs'),
  },
  {
    key: 'engineering',
    label: '编码实现与系统排错',
    shortLabel: '编码与排错',
    desc: '根因调试、测试验证闭环、前端 UI 工艺与 Git Worktree 规范',
    match: (sk) => sk.builtin && sk.category === 'engineering',
  },
  {
    key: 'review_sec',
    label: '代码审查与安全审计',
    shortLabel: '审查与安全',
    desc: 'P0/P1/P2 代码审查门禁、注入与越权安全审计',
    match: (sk) => sk.builtin && (sk.category === 'review' || sk.category === 'security'),
  },
  {
    key: 'custom',
    label: '自定义扩展 Skills',
    shortLabel: '自定义',
    desc: '项目专属或个人新增的 SKILL.md 规范',
    match: (sk) => !sk.builtin,
  },
];

type TemplateFilterKey = 'all' | 'claude-code' | 'antigravity' | 'zhipu-glm' | 'agentskills';

const TEMPLATE_GROUPS: {
  key: Exclude<TemplateFilterKey, 'all'>;
  title: string;
  subtitle: string;
}[] = [
  {
    key: 'agentskills',
    title: '通用开放标准 · Open AgentSkills',
    subtitle: '三大主流 Agent 工具共同采用的渐进式披露（Progressive Disclosure）底层设计',
  },
  {
    key: 'claude-code',
    title: 'Claude Code 提示词与工程护栏',
    subtitle: '强调先读后改、实证命令验证闭环与工具上下文信噪比控制',
  },
  {
    key: 'antigravity',
    title: 'Google Antigravity 多 Agent 协作规范',
    subtitle: '强调协调者/执行者职责隔离、异步事件唤醒与结构化文档锚点交付',
  },
  {
    key: 'zhipu-glm',
    title: '智谱 GLM (GLM-skills) 工程与前端范式',
    subtitle: '强调 PRD→RFC→Milestone 分阶段推进与高一致性前端视觉状态覆盖',
  },
];

function buildNewSkillTemplate(category: string): string {
  return `---
name: 我的自定义 Skill
description: 当任务涉及 XXX 场景时，按本规范执行检查与交付
source: custom
category: ${category}
roles: [worker, lead]
---

# 我的自定义 Skill

## 适用场景
- 描述何时触发此 Skill

## 执行步骤
1. 先阅读相关上下文与现有实现
2. 按项目约束完成改动并补充测试
3. 输出结构化中文结论与关键文件路径
`;
}

export const SkillsSettingsPanel: React.FC<SkillsSettingsPanelProps> = ({
  onFlashNotice,
  onConfigUpdated,
}) => {
  const [subTab, setSubTab] = useState<'skills' | 'templates'>('skills');
  const [loading, setLoading] = useState(true);
  const [skills, setSkills] = useState<SkillItem[]>([]);
  const [templates, setTemplates] = useState<PromptTemplateItem[]>([]);
  const [skillsDir, setSkillsDir] = useState('');

  const [groupFilter, setGroupFilter] = useState<SkillGroupKey>('all');
  const [sourceFilter, setSourceFilter] = useState<string>('all');
  const [tplFilter, setTplFilter] = useState<TemplateFilterKey>('all');

  const [selectedId, setSelectedId] = useState<string>('');
  const [creating, setCreating] = useState(false);
  const [newId, setNewId] = useState('');
  const [newCategory, setNewCategory] = useState('engineering');
  const [draftContent, setDraftContent] = useState('');
  const [saving, setSaving] = useState(false);
  const [expandedTpl, setExpandedTpl] = useState<string>('');
  const [copiedTplId, setCopiedTplId] = useState<string | null>(null);

  const loadSkills = async (keepSelected?: string) => {
    setLoading(true);
    try {
      const res = await api.listSkills();
      setSkills(res.skills || []);
      setTemplates(res.templates || []);
      setSkillsDir(res.skillsDir || '');
      if (res.templates?.length && !expandedTpl) {
        setExpandedTpl(res.templates[0].id);
      }
      const nextId = keepSelected || selectedId || res.skills?.[0]?.id || '';
      const found = (res.skills || []).find((s) => s.id === nextId) || res.skills?.[0];
      if (found && !creating) {
        setSelectedId(found.id);
        setDraftContent(found.content);
      }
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

  const selectedSkill = useMemo(
    () => skills.find((s) => s.id === selectedId),
    [skills, selectedId],
  );

  const enabledCount = useMemo(() => skills.filter((s) => s.enabled).length, [skills]);

  const filteredSkills = useMemo(() => {
    return skills.filter((sk) => {
      if (sourceFilter !== 'all' && sk.source !== sourceFilter) return false;
      if (groupFilter === 'all') return true;
      const grp = SKILL_GROUPS.find((g) => g.key === groupFilter);
      return grp ? grp.match(sk) : true;
    });
  }, [skills, groupFilter, sourceFilter]);

  const groupedSkills = useMemo(() => {
    const out: { key: string; label: string; items: SkillItem[] }[] = [];
    for (const g of SKILL_GROUPS) {
      const matched = filteredSkills.filter((sk) => g.match(sk));
      if (matched.length > 0) {
        out.push({ key: g.key, label: g.label, items: matched });
      }
    }
    return out;
  }, [filteredSkills]);

  const handleSelectSkill = (sk: SkillItem) => {
    setCreating(false);
    setSelectedId(sk.id);
    setDraftContent(sk.content);
  };

  const handleToggleEnabled = async (sk: SkillItem) => {
    const next = !sk.enabled;
    setSkills((prev) => prev.map((item) => (item.id === sk.id ? { ...item, enabled: next } : item)));
    try {
      await api.updateSkill(sk.id, { enabled: next });
      onFlashNotice(next ? `已启用 Skill：${sk.name}` : `已停用 Skill：${sk.name}`);
      onConfigUpdated?.();
    } catch (err: any) {
      setSkills((prev) => prev.map((item) => (item.id === sk.id ? { ...item, enabled: !next } : item)));
      onFlashNotice(`更新失败: ${err.message}`);
    }
  };

  const handleSaveContent = async () => {
    setSaving(true);
    try {
      if (creating) {
        const cleanId = newId.trim().toLowerCase().replace(/[^a-z0-9-_]+/g, '-');
        if (!cleanId) {
          onFlashNotice('请输入英文/数字形式的 Skill ID（如 my-api-review）');
          return;
        }
        const res = await api.createSkill(cleanId, draftContent);
        setCreating(false);
        setNewId('');
        setGroupFilter('all');
        setSourceFilter('all');
        await loadSkills(res.skill.id);
        onFlashNotice(`已创建自定义 Skill：${res.skill.name}`);
      } else if (selectedSkill) {
        await api.updateSkill(selectedSkill.id, { content: draftContent });
        await loadSkills(selectedSkill.id);
        onFlashNotice(`已保存 ${selectedSkill.name}`);
      }
    } catch (err: any) {
      onFlashNotice(`保存失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleResetOrDelete = async () => {
    if (!selectedSkill) return;
    setSaving(true);
    try {
      const res = await api.deleteSkill(selectedSkill.id);
      if (res.reset) {
        await loadSkills(selectedSkill.id);
        onFlashNotice(`已恢复默认模板：${selectedSkill.name}`);
      } else {
        setSelectedId('');
        await loadSkills('');
        onFlashNotice(`已删除自定义 Skill：${selectedSkill.name}`);
      }
      onConfigUpdated?.();
    } catch (err: any) {
      onFlashNotice(`操作失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleCopyTemplate = async (tpl: PromptTemplateItem) => {
    try {
      await navigator.clipboard.writeText(tpl.content);
      setCopiedTplId(tpl.id);
      window.setTimeout(() => setCopiedTplId((cur) => (cur === tpl.id ? null : cur)), 1600);
      onFlashNotice(`已复制「${tpl.name}」`);
    } catch {
      onFlashNotice('复制失败');
    }
  };

  if (loading && skills.length === 0) {
    return (
      <div className="py-12 flex items-center justify-center gap-2 text-[13px]" style={{ color: 'var(--text-muted)' }}>
        <Loader2 size={15} className="animate-spin" />
        <span>正在加载内置与自定义 Skills...</span>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      {/* Top Sub-tabs + New Custom Skill */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div
          className="inline-flex items-center p-0.5 rounded-lg border text-[12px]"
          style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
        >
          <button
            type="button"
            onClick={() => setSubTab('skills')}
            className="px-3 py-1.5 rounded-md font-medium cursor-pointer transition-colors"
            style={{
              background: subTab === 'skills' ? 'var(--bg-elevated)' : 'transparent',
              color: subTab === 'skills' ? 'var(--accent)' : 'var(--text-secondary)',
            }}
          >
            内置与自定义 Skills ({enabledCount}/{skills.length} 已启用)
          </button>
          <button
            type="button"
            onClick={() => setSubTab('templates')}
            className="px-3 py-1.5 rounded-md font-medium cursor-pointer transition-colors"
            style={{
              background: subTab === 'templates' ? 'var(--bg-elevated)' : 'transparent',
              color: subTab === 'templates' ? 'var(--accent)' : 'var(--text-secondary)',
            }}
          >
            主流 Agent 提示词分类库 ({templates.length})
          </button>
        </div>

        {subTab === 'skills' && (
          <button
            type="button"
            onClick={() => {
              setCreating(true);
              setNewId(`custom-skill-${Math.random().toString(36).slice(2, 5)}`);
              setNewCategory('engineering');
              setDraftContent(buildNewSkillTemplate('engineering'));
            }}
            className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border text-[12px] font-medium cursor-pointer hover:border-[var(--accent)] hover:text-[var(--accent)] transition-colors"
            style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
          >
            <Plus size={13} />
            <span>新建自定义 Skill</span>
          </button>
        )}
      </div>

      {subTab === 'skills' ? (
        <>
          {/* Category & Source Filter Bar */}
          <div
            className="p-2.5 rounded-xl border flex flex-wrap items-center justify-between gap-2"
            style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
          >
            {/* Functional Category Pills */}
            <div className="flex items-center gap-1 flex-wrap">
              {(
                [
                  { key: 'all' as SkillGroupKey, label: '全部分类', count: skills.length },
                  ...SKILL_GROUPS.map((g) => ({
                    key: g.key as SkillGroupKey,
                    label: g.shortLabel,
                    count: skills.filter((s) => g.match(s)).length,
                  })).filter((g) => g.key !== 'custom' || g.count > 0),
                ]
              ).map((cat) => {
                const active = groupFilter === cat.key;
                return (
                  <button
                    key={cat.key}
                    type="button"
                    onClick={() => setGroupFilter(cat.key)}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-[11.5px] font-medium cursor-pointer transition-colors"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'transparent',
                      color: active ? 'var(--accent)' : 'var(--text-secondary)',
                    }}
                  >
                    <span>{cat.label}</span>
                    <span className="text-[10.5px] font-mono opacity-75">{cat.count}</span>
                  </button>
                );
              })}
            </div>

            {/* Source Filter Dropdown */}
            <select
              value={sourceFilter}
              onChange={(e) => setSourceFilter(e.target.value)}
              className="px-2 py-1 rounded-lg border text-[11.5px] outline-none cursor-pointer"
              style={{
                background: 'var(--bg-elevated)',
                borderColor: 'var(--border-strong)',
                color: 'var(--text-secondary)',
              }}
              title="按主流工具来源筛选"
            >
              <option value="all">全部工具流派</option>
              <option value="claude-code">Claude Code 规范</option>
              <option value="antigravity">Antigravity 规范</option>
              <option value="zhipu-glm">智谱 GLM 规范</option>
              <option value="custom">自定义扩展</option>
            </select>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-[264px_1fr] gap-3.5 min-h-[430px]">
            {/* Left: Categorized Skills List */}
            <div
              className="rounded-xl border p-2 space-y-3 max-h-[490px] overflow-y-auto"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
            >
              {groupedSkills.length === 0 ? (
                <div className="py-10 text-center text-[12px]" style={{ color: 'var(--text-muted)' }}>
                  当前筛选条件下暂无匹配的 Skill
                </div>
              ) : (
                groupedSkills.map((grp) => (
                  <div key={grp.key} className="space-y-1">
                    <div
                      className="px-2 pt-1 pb-0.5 flex items-center justify-between text-[11px] font-semibold"
                      style={{ color: 'var(--text-muted)' }}
                    >
                      <span>{grp.label}</span>
                      <span className="font-mono">{grp.items.length}</span>
                    </div>
                    {grp.items.map((sk) => {
                      const active = !creating && sk.id === selectedId;
                      const src = SOURCE_META[sk.source] || SOURCE_META.custom;
                      return (
                        <div
                          key={sk.id}
                          onClick={() => handleSelectSkill(sk)}
                          className="p-2.5 rounded-lg border cursor-pointer transition-all space-y-1.5"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                            borderColor: active ? 'var(--accent)' : 'transparent',
                            opacity: sk.enabled ? 1 : 0.62,
                          }}
                        >
                          <div className="flex items-start justify-between gap-2">
                            <div className="min-w-0">
                              <div className="text-[12.5px] font-semibold truncate" style={{ color: 'var(--text-primary)' }}>
                                {sk.name}
                              </div>
                              <div className="text-[10.5px] font-mono truncate" style={{ color: 'var(--text-muted)' }}>
                                {sk.id}
                              </div>
                            </div>
                            <button
                              type="button"
                              role="switch"
                              aria-checked={sk.enabled}
                              onClick={(e) => {
                                e.stopPropagation();
                                handleToggleEnabled(sk);
                              }}
                              className="relative inline-flex h-[18px] w-[32px] shrink-0 items-center rounded-full transition-colors cursor-pointer mt-0.5"
                              style={{ background: sk.enabled ? 'var(--accent)' : 'var(--border-strong)' }}
                              title={sk.enabled ? '点击停用' : '点击启用'}
                            >
                              <span
                                className="inline-block h-[13px] w-[13px] rounded-full bg-white shadow-sm transition-transform"
                                style={{ transform: sk.enabled ? 'translateX(16px)' : 'translateX(2.5px)' }}
                              />
                            </button>
                          </div>
                          <div className="flex items-center gap-1 flex-wrap">
                            <span
                              className="text-[10px] px-1.5 py-[1px] rounded-full font-medium"
                              style={{ background: src.bg, color: src.color }}
                            >
                              {src.label}
                            </span>
                            {sk.roles?.map((r) => (
                              <span
                                key={r}
                                className="text-[10px] px-1.5 py-[1px] rounded-full border"
                                style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                              >
                                {r === 'lead' ? '主控' : 'Worker'}
                              </span>
                            ))}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                ))
              )}
            </div>

            {/* Right: SKILL.md Viewer / Editor */}
            <div
              className="rounded-xl border p-3.5 flex flex-col gap-3 min-w-0"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
            >
              {creating ? (
                <>
                  <div className="flex items-center justify-between gap-2">
                    <div className="text-[13px] font-semibold flex items-center gap-1.5">
                      <Sparkles size={14} style={{ color: 'var(--accent)' }} />
                      <span>新建自定义 SKILL.md</span>
                    </div>
                    <button
                      type="button"
                      onClick={() => {
                        setCreating(false);
                        if (selectedSkill) setDraftContent(selectedSkill.content);
                      }}
                      className="text-[11.5px] px-2 py-0.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
                      style={{ color: 'var(--text-muted)' }}
                    >
                      取消
                    </button>
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                    <div>
                      <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                        Skill ID（目录名，小写字母/数字/连字符）
                      </label>
                      <input
                        type="text"
                        value={newId}
                        onChange={(e) => setNewId(e.target.value)}
                        placeholder="例如 java-flyway-audit"
                        className="w-full px-2.5 py-1.5 rounded-lg border text-[12px] font-mono outline-none"
                        style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                      />
                    </div>
                    <div>
                      <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                        所属分类
                      </label>
                      <select
                        value={newCategory}
                        onChange={(e) => {
                          const nextCat = e.target.value;
                          setNewCategory(nextCat);
                          setDraftContent((prev) =>
                            prev.replace(/^category:\s*.*$/m, `category: ${nextCat}`),
                          );
                        }}
                        className="w-full px-2.5 py-1.5 rounded-lg border text-[12px] outline-none cursor-pointer"
                        style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                      >
                        <option value="orchestration">编排与上下文记忆</option>
                        <option value="architecture">架构方案设计</option>
                        <option value="docs">技术文档沉淀</option>
                        <option value="engineering">编码实现与排错</option>
                        <option value="review">代码审查门禁</option>
                        <option value="security">安全与合规审计</option>
                      </select>
                    </div>
                  </div>
                </>
              ) : selectedSkill ? (
                <div className="space-y-1">
                  <div className="flex items-center justify-between gap-2">
                    <div className="text-[13.5px] font-semibold truncate">{selectedSkill.name}</div>
                    <div className="flex items-center gap-1.5 shrink-0">
                      {selectedSkill.builtin && selectedSkill.customized && (
                        <button
                          type="button"
                          disabled={saving}
                          onClick={handleResetOrDelete}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
                          style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                          title="恢复为 Cove 内置默认版本"
                        >
                          <RotateCcw size={11.5} />
                          <span>恢复默认</span>
                        </button>
                      )}
                      {!selectedSkill.builtin && (
                        <button
                          type="button"
                          disabled={saving}
                          onClick={handleResetOrDelete}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-[11.5px] text-red-500 cursor-pointer hover:bg-red-500/10"
                          style={{ borderColor: 'rgba(239,68,68,0.3)' }}
                        >
                          <Trash2 size={11.5} />
                          <span>删除</span>
                        </button>
                      )}
                    </div>
                  </div>
                  <div className="text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
                    {selectedSkill.description}
                  </div>
                  <div className="text-[10.5px] font-mono truncate" style={{ color: 'var(--text-muted)' }}>
                    文件：{selectedSkill.filePath}
                  </div>
                </div>
              ) : null}

              <textarea
                value={draftContent}
                onChange={(e) => setDraftContent(e.target.value)}
                rows={15}
                spellCheck={false}
                className="flex-1 w-full p-3 rounded-lg border text-[12px] font-mono leading-relaxed outline-none resize-y min-h-[260px]"
                style={{
                  background: 'var(--bg-canvas)',
                  borderColor: 'var(--border-strong)',
                  color: 'var(--text-primary)',
                }}
              />

              <div className="flex items-center justify-between gap-2">
                <span className="text-[11px] truncate" style={{ color: 'var(--text-muted)' }}>
                  渐进式加载：Agent 仅在任务命中场景时按需读取 SKILL.md，不浪费主控上下文
                </span>
                <button
                  type="button"
                  disabled={saving || !draftContent.trim()}
                  onClick={handleSaveContent}
                  className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-[12px] font-medium text-white cursor-pointer disabled:opacity-50 shrink-0"
                  style={{ background: 'var(--accent)' }}
                >
                  {saving ? <Loader2 size={13} className="animate-spin" /> : <Save size={13} />}
                  <span>{creating ? '创建 Skill' : '保存修改'}</span>
                </button>
              </div>
            </div>
          </div>
        </>
      ) : (
        <div className="space-y-4">
          {/* Tool Family Filter Pills */}
          <div
            className="p-2.5 rounded-xl border flex items-center justify-between gap-2 flex-wrap"
            style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
          >
            <div className="flex items-center gap-1 flex-wrap">
              {(
                [
                  { key: 'all' as TemplateFilterKey, label: '全部主流流派' },
                  { key: 'claude-code' as TemplateFilterKey, label: 'Claude Code' },
                  { key: 'antigravity' as TemplateFilterKey, label: 'Google Antigravity' },
                  { key: 'zhipu-glm' as TemplateFilterKey, label: '智谱 GLM' },
                  { key: 'agentskills' as TemplateFilterKey, label: '通用 AgentSkills 标准' },
                ]
              ).map((tab) => {
                const active = tplFilter === tab.key;
                return (
                  <button
                    key={tab.key}
                    type="button"
                    onClick={() => setTplFilter(tab.key)}
                    className="px-2.5 py-1 rounded-lg text-[11.5px] font-medium cursor-pointer transition-colors"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'transparent',
                      color: active ? 'var(--accent)' : 'var(--text-secondary)',
                    }}
                  >
                    {tab.label}
                  </button>
                );
              })}
            </div>
            <span className="text-[11px] font-mono truncate" style={{ color: 'var(--text-muted)' }}>
              目录：{skillsDir}
            </span>
          </div>

          {/* Categorized Sections by Mainstream Agent Tool */}
          {TEMPLATE_GROUPS.filter((g) => tplFilter === 'all' || tplFilter === g.key).map((grp) => {
            const items = templates.filter((t) => t.source === grp.key);
            if (items.length === 0) return null;
            const src = SOURCE_META[grp.key] || SOURCE_META.agentskills;
            return (
              <div key={grp.key} className="space-y-2">
                <div className="px-1 flex items-center justify-between gap-2">
                  <div>
                    <div className="text-[13px] font-semibold flex items-center gap-2">
                      <span>{grp.title}</span>
                      <span
                        className="text-[10.5px] px-2 py-0 rounded-full font-medium"
                        style={{ background: src.bg, color: src.color }}
                      >
                        {items.length} 项模式
                      </span>
                    </div>
                    <div className="text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
                      {grp.subtitle}
                    </div>
                  </div>
                </div>

                <div className="space-y-2">
                  {items.map((tpl) => {
                    const open = expandedTpl === tpl.id;
                    return (
                      <div
                        key={tpl.id}
                        className="rounded-xl border overflow-hidden"
                        style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                      >
                        <div className="p-3.5 flex items-start justify-between gap-3">
                          <button
                            type="button"
                            onClick={() => setExpandedTpl(open ? '' : tpl.id)}
                            className="flex-1 text-left space-y-1 min-w-0 cursor-pointer"
                          >
                            <div className="flex items-center gap-2 flex-wrap">
                              <BookOpen size={14} style={{ color: 'var(--accent)' }} />
                              <span className="text-[13px] font-semibold">{tpl.name}</span>
                            </div>
                            <div className="text-[12px]" style={{ color: 'var(--text-muted)' }}>
                              {tpl.description}
                            </div>
                          </button>
                          <div className="flex items-center gap-2 shrink-0">
                            <button
                              type="button"
                              onClick={() => handleCopyTemplate(tpl)}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-[11px] cursor-pointer hover:bg-[var(--bg-hover)]"
                              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                              title="复制该提示词片段"
                            >
                              {copiedTplId === tpl.id ? <Check size={11.5} /> : <Copy size={11.5} />}
                              <span>{copiedTplId === tpl.id ? '已复制' : '复制'}</span>
                            </button>
                            <button
                              type="button"
                              onClick={() => setExpandedTpl(open ? '' : tpl.id)}
                              className="text-[11.5px] font-medium px-1.5 py-1 cursor-pointer"
                              style={{ color: 'var(--accent)' }}
                            >
                              {open ? '收起' : '展开'}
                            </button>
                          </div>
                        </div>
                        {open && (
                          <div
                            className="px-4 py-3 border-t text-[12.5px] whitespace-pre-wrap leading-relaxed font-mono"
                            style={{
                              background: 'var(--bg-canvas)',
                              borderColor: 'var(--border)',
                              color: 'var(--text-secondary)',
                            }}
                          >
                            {tpl.content}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
};
