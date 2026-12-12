import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowUpRight,
  Bell,
  Check,
  CheckCheck,
  CheckCircle2,
  MessageCircleQuestion,
  ShieldAlert,
} from 'lucide-react';
import type { MessageAction, NotificationItem } from '../types';
import { RoleAvatar } from './Avatar';

interface NotificationBellProps {
  notifications: NotificationItem[];
  notifyWorkerDone: boolean;
  leadDisplayName: string;
  leadAvatar?: string;
  workerAvatar?: string;
  onJump: (item: NotificationItem) => void;
  onQuickAction: (item: NotificationItem, action: MessageAction) => Promise<void> | void;
  onMarkRead: (id: string) => void;
  onMarkAllRead: () => void;
}

function formatRelativeTime(ts: number): string {
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (diffSec < 45) return '刚刚';
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m 前`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h 前`;
  return `${Math.floor(diffHr / 24)}d 前`;
}

function isAttentionKind(kind: string): boolean {
  return kind === 'permission' || kind === 'question' || kind === 'error';
}

export const NotificationBell: React.FC<NotificationBellProps> = ({
  notifications,
  notifyWorkerDone,
  leadDisplayName,
  leadAvatar,
  workerAvatar,
  onJump,
  onQuickAction,
  onMarkRead,
  onMarkAllRead,
}) => {
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<'pending' | 'all'>('pending');
  const [busyActionId, setBusyActionId] = useState<string | null>(null);
  const wrapRef = useRef<HTMLDivElement>(null);

  const badgeCount = useMemo(
    () =>
      notifications.filter((n) => !n.read && (isAttentionKind(n.kind) || (notifyWorkerDone && n.kind === 'worker_done')))
        .length,
    [notifications, notifyWorkerDone],
  );

  const pendingItems = useMemo(
    () => notifications.filter((n) => !n.read && (isAttentionKind(n.kind) || notifyWorkerDone)),
    [notifications, notifyWorkerDone],
  );

  const visibleItems = tab === 'pending' ? pendingItems : notifications;

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [open]);

  const renderKindMeta = (item: NotificationItem) => {
    switch (item.kind) {
      case 'permission':
        return {
          label: '需审批',
          color: 'var(--status-warn, #a16207)',
          bg: 'var(--status-warn-bg, rgba(180, 130, 20, 0.14))',
          dot: 'var(--status-warn, #a16207)',
          Icon: ShieldAlert,
        };
      case 'error':
        return {
          label: '出错',
          color: 'var(--status-err, #b91c1c)',
          bg: 'rgba(185, 28, 28, 0.12)',
          dot: 'var(--status-err, #b91c1c)',
          Icon: AlertTriangle,
        };
      case 'worker_done':
        return {
          label: '已完成',
          color: 'var(--status-ok, #3f8f4e)',
          bg: 'rgba(63, 143, 78, 0.13)',
          dot: 'var(--status-ok, #3f8f4e)',
          Icon: CheckCircle2,
        };
      default:
        return {
          label: item.actions && item.actions.length > 0 ? '待选择' : '待确认',
          color: 'var(--accent)',
          bg: 'var(--accent-soft)',
          dot: 'var(--status-warn, #a16207)',
          Icon: MessageCircleQuestion,
        };
    }
  };

  return (
    <div ref={wrapRef} className="relative">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className={`relative h-7 rounded-[7px] inline-flex items-center justify-center gap-1 text-[12px] font-medium transition-colors cursor-pointer hover:bg-[var(--bg-hover)] ${
          badgeCount > 0 ? 'px-2' : 'w-7'
        }`}
        style={{
          background: open
            ? 'var(--accent-soft)'
            : badgeCount > 0
              ? 'var(--status-warn-bg, rgba(180, 130, 20, 0.11))'
              : 'transparent',
          color: open
            ? 'var(--accent)'
            : badgeCount > 0
              ? 'var(--status-warn, #9a6700)'
              : 'var(--text-secondary)',
        }}
        title={badgeCount > 0 ? `${badgeCount} 条 AI 待确认通知` : 'AI 通知中心'}
        aria-label={badgeCount > 0 ? `${badgeCount} 条 AI 待确认通知` : 'AI 通知中心'}
      >
        <Bell size={15} />
        {badgeCount > 0 && (
          <span className="font-mono text-[11px] font-semibold leading-none">
            {badgeCount > 99 ? '99+' : badgeCount}
          </span>
        )}
      </button>

      {open && (
        <div
          className="cove-pop absolute right-0 top-full mt-2 w-[372px] max-w-[calc(100vw-24px)] max-h-[520px] rounded-2xl flex flex-col overflow-hidden z-50"
          style={{
            background: 'var(--bg-elevated)',
            boxShadow: 'var(--shadow-popover)',
          }}
        >
          {/* Popover Header */}
          <div
            className="px-3.5 py-2.5 border-b flex items-center justify-between gap-2 shrink-0"
            style={{ borderColor: 'var(--border)' }}
          >
            <div
              className="inline-flex rounded-lg p-0.5 border"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
            >
              <button
                type="button"
                onClick={() => setTab('pending')}
                className="px-2.5 py-1 rounded-md text-[12px] font-medium cursor-pointer transition-colors"
                style={{
                  background: tab === 'pending' ? 'var(--bg-elevated)' : 'transparent',
                  color: tab === 'pending' ? 'var(--text-primary)' : 'var(--text-muted)',
                  boxShadow: tab === 'pending' ? '0 1px 2px rgba(15,23,42,0.06)' : 'none',
                }}
              >
                待确认{pendingItems.length > 0 ? ` (${pendingItems.length})` : ''}
              </button>
              <button
                type="button"
                onClick={() => setTab('all')}
                className="px-2.5 py-1 rounded-md text-[12px] font-medium cursor-pointer transition-colors"
                style={{
                  background: tab === 'all' ? 'var(--bg-elevated)' : 'transparent',
                  color: tab === 'all' ? 'var(--text-primary)' : 'var(--text-muted)',
                  boxShadow: tab === 'all' ? '0 1px 2px rgba(15,23,42,0.06)' : 'none',
                }}
              >
                全部{notifications.length > 0 ? ` (${notifications.length})` : ''}
              </button>
            </div>

            <button
              type="button"
              disabled={notifications.every((n) => n.read)}
              onClick={onMarkAllRead}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-[11.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-40 disabled:cursor-default transition-colors"
              style={{ color: 'var(--text-secondary)' }}
              title="忽略全部未处理提醒"
            >
              <CheckCheck size={13} />
              <span>全部忽略</span>
            </button>
          </div>

          {/* Notification List */}
          <div className="flex-1 min-h-0 overflow-y-auto divide-y" style={{ borderColor: 'var(--border)' }}>
            {visibleItems.length === 0 ? (
              <div className="px-6 py-12 text-center">
                <div
                  className="w-10 h-10 rounded-full mx-auto mb-2.5 flex items-center justify-center"
                  style={{ background: 'var(--bg-surface)', color: 'var(--text-muted)' }}
                >
                  <CheckCircle2 size={20} />
                </div>
                <div className="text-[13px] font-semibold mb-1">
                  {tab === 'pending' ? '暂无待确认事项' : '暂无通知记录'}
                </div>
                <div className="text-[11.5px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                  当 AI 请求权限审批、提出方案选择或遇到异常时，会实时提醒你确认。
                </div>
              </div>
            ) : (
              visibleItems.map((item) => {
                const meta = renderKindMeta(item);
                const KindIcon = meta.Icon;
                const isLead = item.sessionRole === 'lead';
                const sourceName = isLead ? leadDisplayName : item.sessionTitle || item.branch || '子 Worker';
                const quickActions = !item.read && item.actions ? item.actions.slice(0, 3) : [];

                return (
                  <div
                    key={item.id}
                    onClick={() => {
                      setOpen(false);
                      onJump(item);
                    }}
                    className="group px-3.5 py-3 cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
                    style={{
                      background: item.read ? 'transparent' : 'var(--bg-surface)',
                      borderColor: 'var(--border)',
                    }}
                  >
                    <div className="flex items-start gap-2.5">
                      <div className="relative shrink-0 mt-0.5">
                        <RoleAvatar
                          value={isLead ? leadAvatar : workerAvatar}
                          role={isLead ? 'lead' : 'worker'}
                          size={26}
                          rounded="lg"
                        />
                        {!item.read && (
                          <span
                            className="absolute -top-0.5 -right-0.5 w-2.5 h-2.5 rounded-full border-2"
                            style={{ background: meta.dot, borderColor: 'var(--bg-elevated)' }}
                          />
                        )}
                      </div>

                      <div className="flex-1 min-w-0">
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center gap-1.5 min-w-0">
                            <span
                              className="inline-flex items-center gap-1 px-1.5 py-0.2 rounded-full text-[10.5px] font-semibold shrink-0"
                              style={{ background: meta.bg, color: meta.color }}
                            >
                              <KindIcon size={10.5} />
                              <span>{meta.label}</span>
                            </span>
                            <span className="text-[12px] font-semibold truncate" style={{ color: 'var(--text-primary)' }}>
                              {item.repoName ? `${item.repoName} · ` : ''}
                              {sourceName}
                            </span>
                          </div>
                          <div className="flex items-center gap-1 shrink-0">
                            <span className="text-[10.5px] font-mono" style={{ color: 'var(--text-muted)' }}>
                              {formatRelativeTime(item.createdAt)}
                            </span>
                            {!item.read && (
                              <button
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  onMarkRead(item.id);
                                }}
                                className="p-0.5 rounded opacity-0 group-hover:opacity-100 hover:bg-[var(--bg-active)] cursor-pointer transition-opacity"
                                style={{ color: 'var(--text-muted)' }}
                                title={isAttentionKind(item.kind) ? '忽略此待办提醒' : '标为已读'}
                              >
                                <Check size={12} />
                              </button>
                            )}
                          </div>
                        </div>

                        <div
                          className="mt-1 text-[12px] leading-relaxed line-clamp-2 break-words"
                          style={{ color: item.read ? 'var(--text-muted)' : 'var(--text-secondary)' }}
                        >
                          {item.summary}
                        </div>
                        {item.sessionRole === 'worker' && (
                          <div className="mt-1 text-[10.5px] truncate" style={{ color: 'var(--text-muted)' }} title={item.changedPaths?.join('\n')}>
                            {item.changedPaths?.length
                              ? `Git 确认未提交：${item.changedPaths.slice(0, 3).join('、')}${item.changedPaths.length > 3 ? ` 等 ${item.changedPaths.length} 个文件` : ''}`
                              : item.gitStatusAvailable ? 'Git 状态：没有未提交改动' : 'Git 状态：未取得，无法核实改动'}
                          </div>
                        )}

                        {/* Inline Quick-Action Reply Buttons */}
                        {quickActions.length > 0 ? (
                          <div className="mt-2 flex flex-wrap items-center gap-1.5" onClick={(e) => e.stopPropagation()}>
                            {quickActions.map((act) => {
                              const actionKey = `${item.id}:${act.id}`;
                              const isBusy = busyActionId === actionKey;
                              const isPrimary = act.style === 'primary';
                              return (
                                <button
                                  key={act.id}
                                  type="button"
                                  disabled={isBusy}
                                  onClick={async () => {
                                    setBusyActionId(actionKey);
                                    try {
                                      await onQuickAction(item, act);
                                      setOpen(false);
                                    } finally {
                                      setBusyActionId(null);
                                    }
                                  }}
                                  className="px-2.5 py-1 rounded-md text-[11.5px] font-medium cursor-pointer transition-opacity hover:opacity-90 disabled:opacity-50 max-w-full truncate"
                                  style={{
                                    background: isPrimary ? 'var(--ink-bg)' : 'var(--bg-elevated)',
                                    boxShadow: isPrimary ? 'none' : 'inset 0 0 0 1px var(--border-strong)',
                                    color: isPrimary ? 'var(--ink-fg)' : 'var(--text-secondary)',
                                  }}
                                  title={act.description || act.label}
                                >
                                  {isBusy ? '处理中...' : act.label}
                                </button>
                              );
                            })}
                          </div>
                        ) : (
                          <div className="mt-1.5 flex items-center justify-end">
                            <span
                              className="inline-flex items-center gap-0.5 text-[11px] font-medium opacity-75 group-hover:opacity-100"
                              style={{ color: 'var(--accent)' }}
                            >
                              <span>{!item.read && isAttentionKind(item.kind) ? '前往处理' : '定位会话'}</span>
                              <ArrowUpRight size={11.5} />
                            </span>
                          </div>
                        )}
                      </div>
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </div>
      )}
    </div>
  );
};
