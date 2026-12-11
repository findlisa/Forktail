import React, { useId } from 'react';

interface CoveLogoProps {
  size?: number;
  variant?: 'app' | 'mono';
  className?: string;
}

/**
 * Cove v0.5 Brand Mark — Proposal A: Sculpted Harbor (Obsidian).
 * Architectural crescent bay embracing a central star beacon (Lead coordinator).
 */
export const CoveLogo: React.FC<CoveLogoProps> = ({
  size = 24,
  variant = 'app',
  className = '',
}) => {
  const uid = useId().replace(/:/g, '');

  if (variant === 'mono') {
    return (
      <svg
        width={size}
        height={size}
        viewBox="16 16 76 76"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
        className={`shrink-0 block ${className}`}
        aria-hidden="true"
      >
        <path
          d="M 76.2 31.8 A 30.5 30.5 0 1 0 76.2 76.2 L 66.8 66.8 A 17.5 17.5 0 1 1 66.8 41.2 Z"
          fill="currentColor"
        />
        <path
          d="M 62.5 44.5 L 65.1 51.4 L 72 54 L 65.1 56.6 L 62.5 63.5 L 59.9 56.6 L 53 54 L 59.9 51.4 Z"
          fill="currentColor"
          opacity="0.65"
        />
      </svg>
    );
  }

  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 108 108"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      className={`shrink-0 block ${className}`}
      aria-hidden="true"
    >
      <defs>
        <linearGradient id={`cove-bg-${uid}`} x1="54" y1="2" x2="54" y2="106" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#262933" />
          <stop offset="52%" stopColor="#16181E" />
          <stop offset="100%" stopColor="#0B0C10" />
        </linearGradient>
        <radialGradient id={`cove-glow-${uid}`} cx="50%" cy="14%" r="72%">
          <stop offset="0%" stopColor="rgba(110, 149, 255, 0.28)" />
          <stop offset="100%" stopColor="rgba(0, 0, 0, 0)" />
        </radialGradient>
        <linearGradient id={`cove-rim-${uid}`} x1="54" y1="3" x2="54" y2="105" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="rgba(255, 255, 255, 0.24)" />
          <stop offset="45%" stopColor="rgba(255, 255, 255, 0.04)" />
          <stop offset="100%" stopColor="rgba(255, 255, 255, 0.04)" />
        </linearGradient>
        <linearGradient id={`cove-arc-${uid}`} x1="22" y1="18" x2="88" y2="96" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#FFFFFF" />
          <stop offset="55%" stopColor="#D4D9E6" />
          <stop offset="100%" stopColor="#8B95AC" />
        </linearGradient>
        <linearGradient id={`cove-star-${uid}`} x1="56" y1="42" x2="72" y2="70" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#A5C0FF" />
          <stop offset="100%" stopColor="#6E95FF" />
        </linearGradient>
      </defs>
      <rect x="3" y="3" width="102" height="102" rx="24" fill={`url(#cove-bg-${uid})`} />
      <rect x="3" y="3" width="102" height="102" rx="24" fill={`url(#cove-glow-${uid})`} />
      <rect
        x="3.75"
        y="3.75"
        width="100.5"
        height="100.5"
        rx="23.25"
        stroke={`url(#cove-rim-${uid})`}
        strokeWidth="1.5"
      />
      <path
        d="M 76.2 31.8 A 30.5 30.5 0 1 0 76.2 76.2 L 66.8 66.8 A 17.5 17.5 0 1 1 66.8 41.2 Z"
        fill={`url(#cove-arc-${uid})`}
      />
      <path
        d="M 41.5 54 A 12.5 12.5 0 0 1 54 41.5"
        fill="none"
        stroke="rgba(255, 255, 255, 0.22)"
        strokeWidth="1.6"
        strokeLinecap="round"
      />
      <path
        d="M 62.5 44.5 L 65.1 51.4 L 72 54 L 65.1 56.6 L 62.5 63.5 L 59.9 56.6 L 53 54 L 59.9 51.4 Z"
        fill={`url(#cove-star-${uid})`}
      />
    </svg>
  );
};
