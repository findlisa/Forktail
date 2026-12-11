import React, { useEffect, useState } from 'react';

export type AvatarRole = 'lead' | 'user' | 'worker';

export interface AvatarPreset {
  id: string;
  label: string;
  bg: string;
  fg: string;
}

export const DEFAULT_AVATAR_BY_ROLE: Record<AvatarRole, string> = {
  lead: 'preset:commander',
  user: 'preset:developer',
  worker: 'preset:bot',
};

export const AVATAR_PRESETS: AvatarPreset[] = [
  { id: 'commander', label: '领航', bg: 'linear-gradient(135deg, #f59e0b 0%, #d97706 100%)', fg: '#ffffff' },
  { id: 'fox', label: '狐狸', bg: 'linear-gradient(135deg, #fb923c 0%, #ea580c 100%)', fg: '#ffffff' },
  { id: 'owl', label: '猫头鹰', bg: 'linear-gradient(135deg, #6366f1 0%, #4338ca 100%)', fg: '#ffffff' },
  { id: 'cat', label: '黑猫', bg: 'linear-gradient(135deg, #8b5cf6 0%, #6d28d9 100%)', fg: '#ffffff' },
  { id: 'bot', label: '机器人', bg: 'linear-gradient(135deg, #10b981 0%, #059669 100%)', fg: '#ffffff' },
  { id: 'spark', label: '核心', bg: 'linear-gradient(135deg, #06b6d4 0%, #0284c7 100%)', fg: '#ffffff' },
  { id: 'developer', label: '开发者', bg: 'linear-gradient(135deg, #3b82f6 0%, #1d4ed8 100%)', fg: '#ffffff' },
  { id: 'astronaut', label: '宇航员', bg: 'linear-gradient(135deg, #334155 0%, #0f172a 100%)', fg: '#f8fafc' },
  { id: 'bear', label: '暖熊', bg: 'linear-gradient(135deg, #d97706 0%, #92400e 100%)', fg: '#fffbeb' },
  { id: 'octopus', label: '多任务', bg: 'linear-gradient(135deg, #ec4899 0%, #be185d 100%)', fg: '#ffffff' },
];

export function isCustomAvatarURL(val?: string): boolean {
  const v = (val || '').trim();
  return v.startsWith('/api/avatars/') || v.startsWith('http://') || v.startsWith('https://') || v.startsWith('data:');
}

export function resolvePresetId(val?: string, role: AvatarRole = 'lead'): string {
  const v = (val || '').trim();
  const clean = v.startsWith('preset:') ? v.slice('preset:'.length) : v;
  if (AVATAR_PRESETS.some((p) => p.id === clean)) return clean;
  const def = DEFAULT_AVATAR_BY_ROLE[role].slice('preset:'.length);
  return def;
}

function renderPresetSVG(id: string): React.ReactNode {
  switch (id) {
    case 'commander':
      // Sleek stylized crown/helmet visor with north star
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <path d="M9 19c0-5.2 4-9 9-9s9 3.8 9 9v3.5c0 2.5-2 4.5-4.5 4.5h-9C11 27 9 25 9 22.5V19z" fill="currentColor" fillOpacity="0.95" />
          <rect x="12" y="16" width="12" height="5.2" rx="2.6" fill="#78350f" fillOpacity="0.88" />
          <circle cx="15.2" cy="18.6" r="1.15" fill="#fde68a" />
          <circle cx="20.8" cy="18.6" r="1.15" fill="#fde68a" />
          <path d="M18 5.5l1.3 2.7 2.7 1.3-2.7 1.3L18 13.5l-1.3-2.7L14 9.5l2.7-1.3L18 5.5z" fill="#fef3c7" />
        </svg>
      );
    case 'fox':
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <path d="M9 10l5.5 4.2h7L27 10l1.5 11.5L18 28 7.5 21.5 9 10z" fill="currentColor" fillOpacity="0.95" />
          <path d="M10.5 12.2l3 2.5-2 2.2-1-4.7zm15 0l-3 2.5 2 2.2 1-4.7z" fill="#9a3412" fillOpacity="0.45" />
          <path d="M12.5 21.8L18 28l5.5-6.2-5.5 2-5.5-2z" fill="#ffedd5" fillOpacity="0.9" />
          <circle cx="14.2" cy="19" r="1.35" fill="#431407" />
          <circle cx="21.8" cy="19" r="1.35" fill="#431407" />
          <circle cx="18" cy="23.2" r="1.35" fill="#431407" />
        </svg>
      );
    case 'owl':
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <path d="M10 11l4 2.5h8l4-2.5 1.5 7.5c0 5.5-4.2 9.5-9.5 9.5s-9.5-4-9.5-9.5L10 11z" fill="currentColor" fillOpacity="0.95" />
          <circle cx="14" cy="18.2" r="3.4" fill="#312e81" fillOpacity="0.85" />
          <circle cx="22" cy="18.2" r="3.4" fill="#312e81" fillOpacity="0.85" />
          <circle cx="14" cy="18.2" r="1.5" fill="#e0e7ff" />
          <circle cx="22" cy="18.2" r="1.5" fill="#e0e7ff" />
          <path d="M18 20.5l2 2.6h-4l2-2.6z" fill="#fbbf24" />
        </svg>
      );
    case 'cat':
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <path d="M9.5 10.5l4.8 3.6h7.4l4.8-3.6.8 9.2c0 4.8-4.2 8.3-9.3 8.3s-9.3-3.5-9.3-8.3l.8-9.2z" fill="currentColor" fillOpacity="0.95" />
          <circle cx="14.2" cy="19" r="1.6" fill="#4c1d95" />
          <circle cx="21.8" cy="19" r="1.6" fill="#4c1d95" />
          <path d="M16.6 22.4c.5.7 1 .9 1.4.9s.9-.2 1.4-.9" stroke="#4c1d95" strokeWidth="1.4" strokeLinecap="round" fill="none" />
          <path d="M18 21.2l1.2 1.2h-2.4l1.2-1.2z" fill="#f472b6" />
        </svg>
      );
    case 'bot':
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <line x1="18" y1="7.5" x2="18" y2="11.5" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
          <circle cx="18" cy="7" r="1.8" fill="#d1fae5" />
          <rect x="8.5" y="11.5" width="19" height="15" rx="5" fill="currentColor" fillOpacity="0.95" />
          <rect x="11.5" y="15" width="13" height="6.2" rx="3" fill="#064e3b" fillOpacity="0.88" />
          <circle cx="15" cy="18.1" r="1.3" fill="#6ee7b7" />
          <circle cx="21" cy="18.1" r="1.3" fill="#6ee7b7" />
          <rect x="14.5" y="23.2" width="7" height="1.5" rx="0.75" fill="#064e3b" fillOpacity="0.55" />
        </svg>
      );
    case 'spark':
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <circle cx="18" cy="18" r="10.5" fill="currentColor" fillOpacity="0.2" />
          <path d="M19.5 7.5L11.5 19h5.6l-.8 9.5L24.5 17h-5.6l.6-9.5z" fill="currentColor" />
        </svg>
      );
    case 'developer':
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <circle cx="18" cy="13.5" r="5" fill="currentColor" fillOpacity="0.95" />
          <path d="M9.5 27.5c.8-4.8 4.1-7.5 8.5-7.5s7.7 2.7 8.5 7.5H9.5z" fill="currentColor" fillOpacity="0.95" />
          <path d="M14.3 23.5l-1.8 1.5 1.8 1.5M21.7 23.5l1.8 1.5-1.8 1.5" stroke="#1e3a8a" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" fill="none" />
        </svg>
      );
    case 'astronaut':
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <circle cx="18" cy="17.5" r="9.5" fill="currentColor" fillOpacity="0.95" />
          <rect x="11.5" y="13" width="13" height="8.5" rx="4.2" fill="#0f172a" />
          <path d="M14 15.5c1.5-.9 3.6-1 5.2-.3" stroke="#38bdf8" strokeWidth="1.5" strokeLinecap="round" fill="none" />
          <circle cx="21" cy="18.2" r="1" fill="#7dd3fc" />
        </svg>
      );
    case 'bear':
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <circle cx="11.5" cy="12" r="3.4" fill="currentColor" fillOpacity="0.9" />
          <circle cx="24.5" cy="12" r="3.4" fill="currentColor" fillOpacity="0.9" />
          <circle cx="18" cy="19" r="8.8" fill="currentColor" fillOpacity="0.96" />
          <ellipse cx="18" cy="21.8" rx="4.2" ry="3.2" fill="#fef3c7" fillOpacity="0.9" />
          <circle cx="14.5" cy="17.6" r="1.3" fill="#451a03" />
          <circle cx="21.5" cy="17.6" r="1.3" fill="#451a03" />
          <ellipse cx="18" cy="20.6" rx="1.6" ry="1.1" fill="#451a03" />
        </svg>
      );
    case 'octopus':
    default:
      return (
        <svg viewBox="0 0 36 36" className="w-full h-full">
          <path d="M10 17c0-4.8 3.6-8.5 8-8.5s8 3.7 8 8.5c0 2.5-.9 4.5-2.3 5.8.6 1.4.7 3 .2 4.2-1.2-.2-2.2-1-2.7-2.2-.9.4-2 .6-3.2.6s-2.3-.2-3.2-.6c-.5 1.2-1.5 2-2.7 2.2-.5-1.2-.4-2.8.2-4.2C10.9 21.5 10 19.5 10 17z" fill="currentColor" fillOpacity="0.95" />
          <circle cx="15" cy="17.2" r="1.6" fill="#831843" />
          <circle cx="21" cy="17.2" r="1.6" fill="#831843" />
          <path d="M16.2 20.6c.5.7 1.1 1 1.8 1s1.3-.3 1.8-1" stroke="#831843" strokeWidth="1.4" strokeLinecap="round" fill="none" />
        </svg>
      );
  }
}

interface RoleAvatarProps {
  value?: string;
  role: AvatarRole;
  size?: number;
  rounded?: 'md' | 'lg' | 'xl' | '2xl' | 'full';
  className?: string;
  title?: string;
}

export const RoleAvatar: React.FC<RoleAvatarProps> = ({
  value,
  role,
  size = 28,
  rounded = 'lg',
  className = '',
  title,
}) => {
  const [imgErr, setImgErr] = useState(false);

  useEffect(() => {
    setImgErr(false);
  }, [value]);

  const roundedClass =
    rounded === 'full'
      ? 'rounded-full'
      : rounded === '2xl'
        ? 'rounded-2xl'
        : rounded === 'xl'
          ? 'rounded-xl'
          : rounded === 'md'
            ? 'rounded-md'
            : 'rounded-lg';

  const customUrl = isCustomAvatarURL(value) ? (value || '').trim() : '';

  if (customUrl && !imgErr) {
    return (
      <span
        className={`inline-flex items-center justify-center overflow-hidden shrink-0 border ${roundedClass} ${className}`}
        style={{
          width: size,
          height: size,
          borderColor: 'var(--border-strong)',
          background: 'var(--bg-surface)',
        }}
        title={title}
      >
        <img
          src={customUrl}
          alt={title || role}
          onError={() => setImgErr(true)}
          className="w-full h-full object-cover block"
        />
      </span>
    );
  }

  const presetId = resolvePresetId(value, role);
  const preset = AVATAR_PRESETS.find((p) => p.id === presetId) ?? AVATAR_PRESETS[0];

  return (
    <span
      className={`inline-flex items-center justify-center overflow-hidden shrink-0 select-none ${roundedClass} ${className}`}
      style={{
        width: size,
        height: size,
        background: preset.bg,
        color: preset.fg,
        boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.22)',
      }}
      title={title}
    >
      {renderPresetSVG(preset.id)}
    </span>
  );
};
