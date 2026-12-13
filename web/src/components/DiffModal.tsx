import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Columns2,
  Copy,
  Check,
  FileCode2,
  FileDiff,
  GitMerge,
  Folder,
  FolderOpen,
  PanelLeftClose,
  PanelLeftOpen,
  Play,
  RefreshCw,
  RotateCcw,
  Rows3,
  Search,
  WrapText,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { DiffResult, FileChange, MergeReadiness } from '../types';

interface DiffModalProps {
  worktreeId: string | null;
  branch?: string;
  baseBranch?: string;
  isLead?: boolean;
  repoName?: string;
  files: FileChange[];
  initialFile?: string | null;
  initialScope?: DiffScope;
  loading: boolean;
  onRefresh: () => void;
  onOpenRawFile?: (relPath: string) => void;
  onRestoreFile?: (relPath: string) => void;
  onMergeBranch?: (targetBranch: string, sourceBranch: string) => void;
  onRunChecks?: () => void;
  onClose: () => void;
}

type DiffViewMode = 'unified' | 'split';
export type DiffScope = 'working' | 'branch';
type StatusFilter = 'all' | 'M' | 'A' | 'D';

interface ParsedDiffLine {
  kind: 'meta' | 'hunk' | 'context' | 'add' | 'del';
  oldNum?: number;
  newNum?: number;
  text: string;
}

interface SplitRow {
  kind: 'meta' | 'hunk' | 'pair';
  metaText?: string;
  left?: ParsedDiffLine;
  right?: ParsedDiffLine;
}

interface TreeNode {
  name: string;
  fullPath: string;
  isDir: boolean;
  file?: FileChange;
  children: TreeNode[];
  fileCount: number;
}

function parseUnifiedDiff(raw: string): ParsedDiffLine[] {
  if (!raw) return [];
  const lines = raw.split('\n');
  const out: ParsedDiffLine[] = [];
  let oldLine = 0;
  let newLine = 0;
  let inHunk = false;

  for (const line of lines) {
    if (line.startsWith('@@')) {
      const m = line.match(/@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/);
      if (m) {
        oldLine = Number.parseInt(m[1], 10);
        newLine = Number.parseInt(m[2], 10);
      }
      inHunk = true;
      out.push({ kind: 'hunk', text: line });
      continue;
    }
    if (
      !inHunk &&
      (line.startsWith('diff --git') ||
        line.startsWith('index ') ||
        line.startsWith('--- ') ||
        line.startsWith('+++ ') ||
        line.startsWith('new file mode') ||
        line.startsWith('deleted file mode') ||
        line.startsWith('old mode') ||
        line.startsWith('new mode') ||
        line.startsWith('Binary files'))
    ) {
      out.push({ kind: 'meta', text: line });
      continue;
    }
    if (line.startsWith('+') && !line.startsWith('+++')) {
      out.push({ kind: 'add', newNum: newLine++, text: line.slice(1) });
    } else if (line.startsWith('-') && !line.startsWith('---')) {
      out.push({ kind: 'del', oldNum: oldLine++, text: line.slice(1) });
    } else if (line.startsWith('\\ No newline')) {
      out.push({ kind: 'meta', text: line });
    } else {
      const content = line.startsWith(' ') ? line.slice(1) : line;
      out.push({ kind: 'context', oldNum: oldLine++, newNum: newLine++, text: content });
    }
  }
  return out;
}

function buildSplitRows(parsed: ParsedDiffLine[]): SplitRow[] {
  const rows: SplitRow[] = [];
  let i = 0;
  while (i < parsed.length) {
    const cur = parsed[i];
    if (cur.kind === 'meta' || cur.kind === 'hunk') {
      rows.push({ kind: cur.kind, metaText: cur.text });
      i++;
      continue;
    }
    if (cur.kind === 'context') {
      rows.push({ kind: 'pair', left: cur, right: cur });
      i++;
      continue;
    }
    // Pair consecutive deletions with consecutive additions
    const dels: ParsedDiffLine[] = [];
    const adds: ParsedDiffLine[] = [];
    while (i < parsed.length && parsed[i].kind === 'del') {
      dels.push(parsed[i++]);
    }
    while (i < parsed.length && parsed[i].kind === 'add') {
      adds.push(parsed[i++]);
    }
    const maxLen = Math.max(dels.length, adds.length);
    for (let k = 0; k < maxLen; k++) {
      rows.push({ kind: 'pair', left: dels[k], right: adds[k] });
    }
  }
  return rows;
}

function buildFileTree(files: FileChange[]): TreeNode[] {
  const root: TreeNode = { name: '', fullPath: '', isDir: true, children: [], fileCount: 0 };

  for (const f of files) {
    const parts = f.path.replace(/\\/g, '/').split('/').filter(Boolean);
    let cur = root;
    cur.fileCount++;
    for (let idx = 0; idx < parts.length; idx++) {
      const part = parts[idx];
      const isLast = idx === parts.length - 1;
      const fullPath = parts.slice(0, idx + 1).join('/');
      let child = cur.children.find((c) => c.name === part && c.isDir === !isLast);
      if (!child) {
        child = {
          name: part,
          fullPath,
          isDir: !isLast,
          file: isLast ? f : undefined,
          children: [],
          fileCount: 0,
        };
        cur.children.push(child);
      }
      child.fileCount++;
      cur = child;
    }
  }

  // Sort directories first, then files alphabetically, and compact single-child folder chains
  const compactAndSort = (nodes: TreeNode[]): TreeNode[] => {
    nodes.sort((a, b) => {
      if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
    return nodes.map((node) => {
      if (!node.isDir) return node;
      let merged = { ...node, children: compactAndSort(node.children) };
      while (merged.isDir && merged.children.length === 1 && merged.children[0].isDir) {
        const only = merged.children[0];
        merged = {
          ...only,
          name: `${merged.name}/${only.name}`,
        };
      }
      return merged;
    });
  };

  return compactAndSort(root.children);
}

function statusBadgeColor(st: string): { fg: string; bg: string; label: string } {
  switch (st) {
    case 'A':
    case '?':
      return { fg: 'var(--status-ok)', bg: 'var(--status-ok-bg)', label: st === '?' ? 'U' : 'A' };
    case 'D':
      return { fg: 'var(--status-err)', bg: 'var(--status-err-bg)', label: 'D' };
    default:
      return { fg: 'var(--status-warn)', bg: 'var(--status-warn-bg)', label: st || 'M' };
  }
}

export const DiffModal: React.FC<DiffModalProps> = ({
  worktreeId,
  branch,
  baseBranch,
  isLead,
  repoName,
  files,
  initialFile,
  initialScope = 'working',
  loading,
  onRefresh,
  onOpenRawFile,
  onRestoreFile,
  onMergeBranch,
  onRunChecks,
  onClose,
}) => {
  const [scope, setScope] = useState<DiffScope>(initialScope);
  const [branchFiles, setBranchFiles] = useState<FileChange[]>([]);
  const [branchLoading, setBranchLoading] = useState(false);
  const [mergeStatus, setMergeStatus] = useState<MergeReadiness | null>(null);
  const [mergeStatusLoading, setMergeStatusLoading] = useState(false);
  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
  const [treeOpen, setTreeOpen] = useState(true);
  const [collapsedDirs, setCollapsedDirs] = useState<Record<string, boolean>>({});
  const [viewMode, setViewMode] = useState<DiffViewMode>(() => {
    try {
      return localStorage.getItem('cove.diffViewMode') === 'split' ? 'split' : 'unified';
    } catch {
      return 'unified';
    }
  });
  const [wrapLines, setWrapLines] = useState<boolean>(() => {
    try {
      return localStorage.getItem('cove.diffWrap') !== '0';
    } catch {
      return true;
    }
  });

  const [selectedFile, setSelectedFile] = useState<string | null>(initialFile || null);
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [diffLoading, setDiffLoading] = useState(false);
  const [copiedPath, setCopiedPath] = useState(false);
  const [activeHunkIdx, setActiveHunkIdx] = useState(0);
  const hunkRefs = useRef<(HTMLDivElement | null)[]>([]);

  const activeFiles = scope === 'branch' ? branchFiles : files;
  const activeLoading = scope === 'branch' ? branchLoading : loading;

  const loadBranchFiles = () => {
    if (!worktreeId) return;
    setBranchLoading(true);
    api
      .listChanges(worktreeId, 'branch')
      .then((res) => setBranchFiles(res))
      .catch(() => setBranchFiles([]))
      .finally(() => setBranchLoading(false));
  };

  const loadMergeStatus = () => {
    if (!worktreeId) return;
    setMergeStatusLoading(true);
    api
      .getMergeStatus(worktreeId)
      .then(setMergeStatus)
      .catch((err: any) => setMergeStatus({ canMerge: false, sourceBranch: '', targetBranch: '', reason: err?.message || '无法检查合并条件' }))
      .finally(() => setMergeStatusLoading(false));
  };

  useEffect(() => {
    if (scope !== 'branch' || !worktreeId) return;
    loadBranchFiles();
    if (!isLead) loadMergeStatus();
  }, [scope, worktreeId]);

  const totals = useMemo(() => {
    let add = 0;
    let del = 0;
    let hunks = 0;
    for (const f of activeFiles) {
      add += f.additions || 0;
      del += f.deletions || 0;
      hunks += f.hunks || 0;
    }
    return { add, del, hunks };
  }, [activeFiles]);

  const filteredFiles = useMemo(() => {
    const q = query.trim().toLowerCase();
    return activeFiles.filter((f) => {
      if (statusFilter !== 'all') {
        const st = f.status === '?' ? 'A' : f.status;
        if (statusFilter === 'M' && (st === 'A' || st === 'D')) return false;
        if (statusFilter === 'A' && st !== 'A') return false;
        if (statusFilter === 'D' && st !== 'D') return false;
      }
      if (q && !f.path.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [activeFiles, query, statusFilter]);

  const treeNodes = useMemo(() => buildFileTree(filteredFiles), [filteredFiles]);

  // Auto-select initialFile or first file when modal opens / file list updates
  useEffect(() => {
    if (initialFile && activeFiles.some((f) => f.path === initialFile)) {
      setSelectedFile(initialFile);
      return;
    }
    setSelectedFile((prev) => {
      if (prev && filteredFiles.some((f) => f.path === prev)) return prev;
      return filteredFiles[0]?.path ?? null;
    });
  }, [initialFile, activeFiles, filteredFiles]);

  // Fetch diff content for selected file
  useEffect(() => {
    if (!worktreeId || !selectedFile) {
      setDiff(null);
      return;
    }
    let cancelled = false;
    setDiffLoading(true);
    api
      .getFileDiff(worktreeId, selectedFile, scope)
      .then((res) => {
        if (!cancelled) setDiff(res);
      })
      .catch(() => {
        if (!cancelled) setDiff(null);
      })
      .finally(() => {
        if (!cancelled) setDiffLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [worktreeId, selectedFile, scope]);

  const selectedIndex = useMemo(
    () => (selectedFile ? filteredFiles.findIndex((f) => f.path === selectedFile) : -1),
    [filteredFiles, selectedFile],
  );
  const selectedMeta = selectedIndex >= 0 ? filteredFiles[selectedIndex] : null;

  const goRelative = (delta: number) => {
    if (filteredFiles.length === 0) return;
    const nextIdx =
      selectedIndex < 0
        ? 0
        : (selectedIndex + delta + filteredFiles.length) % filteredFiles.length;
    setSelectedFile(filteredFiles[nextIdx].path);
  };

  // Keyboard shortcuts inside Diff modal: Esc to close, Alt+Up/Down to switch files
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      } else if (e.altKey && e.key === 'ArrowUp') {
        e.preventDefault();
        goRelative(-1);
      } else if (e.altKey && e.key === 'ArrowDown') {
        e.preventDefault();
        goRelative(1);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  });

  const parsedLines = useMemo(() => parseUnifiedDiff(diff?.diff || ''), [diff?.diff]);
  const splitRows = useMemo(
    () => (viewMode === 'split' ? buildSplitRows(parsedLines) : []),
    [viewMode, parsedLines],
  );
  const fileHunkCount = useMemo(() => {
    const parsedHunks = parsedLines.filter((l) => l.kind === 'hunk').length;
    return parsedHunks > 0 ? parsedHunks : selectedMeta?.hunks || 0;
  }, [parsedLines, selectedMeta?.hunks]);

  useEffect(() => {
    setActiveHunkIdx(0);
    hunkRefs.current = [];
  }, [selectedFile, viewMode]);

  const jumpToHunk = (delta: number) => {
    const refs = hunkRefs.current.filter(Boolean) as HTMLDivElement[];
    if (refs.length === 0) return;
    const next = (activeHunkIdx + delta + refs.length) % refs.length;
    setActiveHunkIdx(next);
    refs[next]?.scrollIntoView({ behavior: 'smooth', block: 'center' });
  };

  const toggleViewMode = (m: DiffViewMode) => {
    setViewMode(m);
    try {
      localStorage.setItem('cove.diffViewMode', m);
    } catch {
      // ignore
    }
  };

  const toggleWrap = () => {
    setWrapLines((prev) => {
      const next = !prev;
      try {
        localStorage.setItem('cove.diffWrap', next ? '1' : '0');
      } catch {
        // ignore
      }
      return next;
    });
  };

  const handleCopyPath = async () => {
    if (!selectedFile) return;
    try {
      await navigator.clipboard.writeText(selectedFile);
      setCopiedPath(true);
      setTimeout(() => setCopiedPath(false), 1400);
    } catch {
      // ignore
    }
  };

  const renderTreeNodes = (nodes: TreeNode[], depth = 0): React.ReactNode =>
    nodes.map((node) => {
      if (node.isDir) {
        const collapsed = !!collapsedDirs[node.fullPath] && !query.trim();
        return (
          <div key={`dir:${node.fullPath}`}>
            <button
              type="button"
              onClick={() =>
                setCollapsedDirs((prev) => ({ ...prev, [node.fullPath]: !prev[node.fullPath] }))
              }
              className="w-full flex items-center gap-1.5 py-1 pr-2 rounded-md text-left text-[12px] hover:bg-[var(--bg-hover)] cursor-pointer select-none"
              style={{ paddingLeft: 8 + depth * 12, color: 'var(--text-secondary)' }}
              title={node.fullPath}
            >
              {collapsed ? (
                <ChevronRight size={12} className="shrink-0 opacity-65" />
              ) : (
                <ChevronDown size={12} className="shrink-0 opacity-65" />
              )}
              {collapsed ? (
                <Folder size={13} className="shrink-0 opacity-75" />
              ) : (
                <FolderOpen size={13} className="shrink-0 opacity-75" />
              )}
              <span className="font-mono truncate flex-1">{node.name}</span>
              <span className="text-[10.5px] font-mono opacity-65 shrink-0">{node.fileCount}</span>
            </button>
            {!collapsed && renderTreeNodes(node.children, depth + 1)}
          </div>
        );
      }

      const f = node.file!;
      const active = selectedFile === f.path;
      const badge = statusBadgeColor(f.status);
      return (
        <button
          key={`file:${f.path}`}
          type="button"
          onClick={() => setSelectedFile(f.path)}
          className={`cove-row w-full flex items-center gap-1.5 py-1.5 pr-2 rounded-[7px] text-left text-[12px] cursor-pointer ${
            active ? 'is-active' : ''
          }`}
          style={{
            paddingLeft: 10 + depth * 12,
            color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
          }}
          title={f.path}
        >
          <span
            className="font-mono text-[10px] font-bold w-4 h-4 rounded flex items-center justify-center shrink-0"
            style={{ background: badge.bg, color: badge.fg }}
          >
            {badge.label}
          </span>
          <span className={`font-mono truncate flex-1 ${active ? 'font-medium' : ''}`}>{node.name}</span>
          <span className="font-mono text-[10.5px] shrink-0 flex items-center gap-1">
            {f.hunks && f.hunks > 0 ? (
              <span
                className="font-sans text-[10px] px-1 rounded"
                style={{ background: 'var(--bg-hover)', color: 'var(--text-muted)' }}
                title={`修改了 ${f.hunks} 处`}
              >
                {f.hunks}处
              </span>
            ) : null}
            {f.additions > 0 && <span style={{ color: 'var(--status-ok)' }}>+{f.additions}</span>}
            {f.deletions > 0 && <span style={{ color: 'var(--status-err)' }}>-{f.deletions}</span>}
          </span>
        </button>
      );
    });

  const codeWrapClass = wrapLines ? 'whitespace-pre-wrap break-all' : 'whitespace-pre';

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-3 sm:p-5 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={onClose}
    >
      <div
        className="cove-pop w-[95vw] max-w-[1340px] h-[88vh] rounded-2xl flex flex-col overflow-hidden"
        style={{
          background: 'var(--bg-canvas)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {/* Top Header */}
        <div
          className="h-12 px-4 flex items-center justify-between gap-3 border-b shrink-0 select-none"
          style={{ background: 'var(--bg-sidebar)', borderColor: 'var(--border)' }}
        >
          <div className="flex items-center gap-2.5 min-w-0">
            <button
              type="button"
              onClick={() => setTreeOpen((v) => !v)}
              className="cove-btn-ghost w-7 h-7 rounded-md inline-flex items-center justify-center cursor-pointer shrink-0"
              style={{ color: 'var(--text-secondary)' }}
              title={treeOpen ? '收起文件树' : '展开文件树'}
            >
              {treeOpen ? <PanelLeftClose size={15} /> : <PanelLeftOpen size={15} />}
            </button>
            <FileDiff size={15} style={{ color: 'var(--text-secondary)' }} className="shrink-0" />
            <span className="text-[13.5px] font-semibold truncate">
              Git Diff{repoName ? ` · ${repoName}` : ''}
            </span>
            {branch && (
              <span
                className="hidden sm:inline px-2 py-[2px] rounded-md font-mono text-[11.5px] truncate max-w-[200px]"
                style={{
                  background: 'var(--bg-elevated)',
                  color: 'var(--text-secondary)',
                  boxShadow: 'inset 0 0 0 1px var(--border)',
                }}
              >
                {branch}
              </span>
            )}
            <span className="text-[12px] font-mono shrink-0 flex items-center gap-1.5 ml-0.5" style={{ color: 'var(--text-muted)' }}>
              <span>{activeFiles.length} 文件</span>
              {totals.hunks > 0 && <span className="font-sans">· {totals.hunks} 处</span>}
              {totals.add > 0 && <span style={{ color: 'var(--status-ok)' }}>+{totals.add}</span>}
              {totals.del > 0 && <span style={{ color: 'var(--status-err)' }}>-{totals.del}</span>}
            </span>
          </div>

          <div className="flex items-center gap-2 shrink-0">
            {/* Working Tree vs Branch Committed Diff Scope Toggle */}
            {!isLead && (
              <div
                className="inline-flex rounded-[7px] p-[2px]"
                style={{ background: 'var(--bg-surface-2)' }}
                title={baseBranch ? `切换未提交改动或相对 ${baseBranch} 的已提交改动` : '切换未提交改动或分支已提交改动'}
              >
                <button
                  type="button"
                  onClick={() => setScope('working')}
                  className="px-2.5 py-1 rounded-[5px] text-[11.5px] font-medium cursor-pointer transition-all"
                  style={{
                    background: scope === 'working' ? 'var(--bg-elevated)' : 'transparent',
                    color: scope === 'working' ? 'var(--text-primary)' : 'var(--text-muted)',
                    boxShadow: scope === 'working' ? 'var(--shadow-row)' : 'none',
                  }}
                >
                  未提交
                </button>
                <button
                  type="button"
                  onClick={() => setScope('branch')}
                  className="px-2.5 py-1 rounded-[5px] text-[11.5px] font-medium cursor-pointer transition-all"
                  style={{
                    background: scope === 'branch' ? 'var(--bg-elevated)' : 'transparent',
                    color: scope === 'branch' ? 'var(--text-primary)' : 'var(--text-muted)',
                    boxShadow: scope === 'branch' ? 'var(--shadow-row)' : 'none',
                  }}
                >
                  已提交{baseBranch ? ` vs ${baseBranch}` : ''}
                </button>
              </div>
            )}

            {/* Unified / Split Toggle */}
            <div
              className="inline-flex rounded-[7px] p-[2px]"
              style={{ background: 'var(--bg-surface-2)' }}
            >
              <button
                type="button"
                onClick={() => toggleViewMode('unified')}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-[5px] text-[11.5px] font-medium cursor-pointer transition-all"
                style={{
                  background: viewMode === 'unified' ? 'var(--bg-elevated)' : 'transparent',
                  color: viewMode === 'unified' ? 'var(--text-primary)' : 'var(--text-muted)',
                  boxShadow: viewMode === 'unified' ? 'var(--shadow-row)' : 'none',
                }}
              >
                <Rows3 size={12} />
                <span>统一</span>
              </button>
              <button
                type="button"
                onClick={() => toggleViewMode('split')}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-[5px] text-[11.5px] font-medium cursor-pointer transition-all"
                style={{
                  background: viewMode === 'split' ? 'var(--bg-elevated)' : 'transparent',
                  color: viewMode === 'split' ? 'var(--text-primary)' : 'var(--text-muted)',
                  boxShadow: viewMode === 'split' ? 'var(--shadow-row)' : 'none',
                }}
              >
                <Columns2 size={12} />
                <span>分栏</span>
              </button>
            </div>

            {/* Line Wrap Toggle */}
            <button
              type="button"
              onClick={toggleWrap}
              className="inline-flex items-center gap-1 h-7 px-2 rounded-[7px] text-[11.5px] font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
              style={{
                background: wrapLines ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                boxShadow: wrapLines ? 'inset 0 0 0 1px var(--accent-border)' : 'inset 0 0 0 1px var(--border)',
                color: wrapLines ? 'var(--accent)' : 'var(--text-secondary)',
              }}
              title="切换长行自动换行（无需横向拉滚动条）"
            >
              <WrapText size={12.5} />
              <span className="hidden md:inline">换行</span>
            </button>

            {/* Prev / Next File */}
            {filteredFiles.length > 1 && (
              <div
                className="inline-flex items-center rounded-lg border overflow-hidden"
                style={{ borderColor: 'var(--border)', background: 'var(--bg-elevated)' }}
              >
                <button
                  type="button"
                  onClick={() => goRelative(-1)}
                  className="p-1.5 hover:bg-[var(--bg-hover)] cursor-pointer"
                  style={{ color: 'var(--text-secondary)' }}
                  title="上一个文件 (Alt+↑)"
                >
                  <ChevronLeft size={13.5} />
                </button>
                <span
                  className="px-1.5 text-[11px] font-mono border-x"
                  style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                >
                  {selectedIndex >= 0 ? selectedIndex + 1 : 0}/{filteredFiles.length}
                </span>
                <button
                  type="button"
                  onClick={() => goRelative(1)}
                  className="p-1.5 hover:bg-[var(--bg-hover)] cursor-pointer"
                  style={{ color: 'var(--text-secondary)' }}
                  title="下一个文件 (Alt+↓)"
                >
                  <ChevronRight size={13.5} />
                </button>
              </div>
            )}

            <button
              type="button"
              onClick={() => {
                if (scope === 'branch') loadBranchFiles();
                else onRefresh();
              }}
              className="p-1.5 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer"
              style={{ color: 'var(--text-secondary)' }}
              title="刷新变更列表"
            >
              <RefreshCw size={14} className={activeLoading ? 'animate-spin' : ''} />
            </button>
            {scope === 'branch' && !isLead && (
              <button
                type="button"
                disabled={mergeStatusLoading || !mergeStatus?.canMerge}
                onClick={() => {
                  if (mergeStatus?.canMerge) {
                    onMergeBranch?.(mergeStatus.targetBranch, mergeStatus.sourceBranch);
                  }
                }}
                className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-[11.5px] font-medium cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed"
                style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
                title={mergeStatus?.canMerge ? `将 ${mergeStatus.sourceBranch} 快进合并到 ${mergeStatus.targetBranch}` : mergeStatus?.reason || '正在检查合并条件'}
              >
                <GitMerge size={13} />
                <span>{mergeStatusLoading ? '检查中…' : `合并到 ${mergeStatus?.targetBranch || '项目分支'}`}</span>
              </button>
            )}
            {onRunChecks && (
              <button
                type="button"
                onClick={onRunChecks}
                className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border text-[11.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)]"
                style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                title="请当前 Agent 按项目配置运行检查，并在对话里展示命令和结果"
              >
                <Play size={12.5} />
                <span>运行检查</span>
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer"
              style={{ color: 'var(--text-secondary)' }}
              title="关闭 (Esc)"
            >
              <X size={16} />
            </button>
          </div>
        </div>

        {scope === 'branch' && !isLead && !mergeStatusLoading && !mergeStatus?.canMerge && mergeStatus?.reason && (
          <div
            className="px-4 py-1.5 text-[11px] border-b shrink-0"
            style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)', color: 'var(--text-muted)' }}
          >
            当前不能合并：{mergeStatus.reason}
          </div>
        )}

        {/* Main Split: Collapsible Left File Tree + Wide Right Diff Canvas */}
        <div className="flex-1 min-h-0 flex overflow-hidden">
          {treeOpen && (
            <aside
              className="w-[280px] shrink-0 h-full flex flex-col border-r"
              style={{ background: 'var(--bg-sidebar)', borderColor: 'var(--border)' }}
            >
              {/* Search + Status Filter */}
              <div className="p-2.5 space-y-2 border-b shrink-0" style={{ borderColor: 'var(--border)' }}>
                <div
                  className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border"
                  style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                >
                  <Search size={13} style={{ color: 'var(--text-muted)' }} className="shrink-0" />
                  <input
                    type="text"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    placeholder="过滤文件（支持路径关键字）…"
                    className="flex-1 min-w-0 bg-transparent text-[12px] outline-none"
                    style={{ color: 'var(--text-primary)' }}
                  />
                  {query && (
                    <button
                      type="button"
                      onClick={() => setQuery('')}
                      className="cursor-pointer opacity-60 hover:opacity-100"
                    >
                      <X size={12} />
                    </button>
                  )}
                </div>

                <div className="flex items-center gap-1 text-[11px]">
                  {(
                    [
                      { id: 'all', label: '全部' },
                      { id: 'M', label: '修改' },
                      { id: 'A', label: '新增' },
                      { id: 'D', label: '删除' },
                    ] as { id: StatusFilter; label: string }[]
                  ).map((opt) => (
                    <button
                      key={opt.id}
                      type="button"
                      onClick={() => setStatusFilter(opt.id)}
                      className="flex-1 py-0.5 rounded-md border text-center cursor-pointer transition-colors"
                      style={{
                        background: statusFilter === opt.id ? 'var(--accent-soft)' : 'transparent',
                        borderColor: statusFilter === opt.id ? 'var(--accent)' : 'var(--border)',
                        color: statusFilter === opt.id ? 'var(--accent)' : 'var(--text-secondary)',
                      }}
                    >
                      {opt.label}
                    </button>
                  ))}
                </div>
              </div>

              {/* Scrollable Folder Tree */}
              <div className="flex-1 min-h-0 overflow-y-auto p-1.5 space-y-0.5">
                {activeFiles.length === 0 ? (
                  <div className="py-10 px-3 text-center text-[12px] space-y-2.5" style={{ color: 'var(--text-muted)' }}>
                    <div>
                      {scope === 'branch'
                        ? `当前分支相对 ${baseBranch || '基线分支'} 暂无已提交改动`
                        : '当前工作区干净，无未提交变更'}
                    </div>
                    {scope === 'working' && !isLead && (
                      <button
                        type="button"
                        onClick={() => setScope('branch')}
                        className="px-2.5 py-1 rounded-lg border text-[11.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)]"
                        style={{ borderColor: 'var(--border-strong)', color: 'var(--accent)' }}
                      >
                        查看分支已提交改动
                      </button>
                    )}
                  </div>
                ) : filteredFiles.length === 0 ? (
                  <div className="py-10 px-3 text-center text-[12px]" style={{ color: 'var(--text-muted)' }}>
                    无匹配的文件
                  </div>
                ) : (
                  renderTreeNodes(treeNodes)
                )}
              </div>
            </aside>
          )}

          {/* Right Wide Diff Viewer */}
          <div className="flex-1 min-w-0 h-full flex flex-col" style={{ background: 'var(--bg-canvas)' }}>
            {selectedFile && (
              <div
                className="px-4 py-2 border-b flex items-center justify-between gap-3 shrink-0"
                style={{ background: 'var(--bg-elevated)', borderColor: 'var(--border)' }}
              >
                <div className="flex items-center gap-2 min-w-0">
                  {selectedMeta && (
                    <span
                      className="font-mono text-[10.5px] font-bold px-1.5 py-0.5 rounded shrink-0"
                      style={{
                        background: statusBadgeColor(selectedMeta.status).bg,
                        color: statusBadgeColor(selectedMeta.status).fg,
                      }}
                    >
                      {statusBadgeColor(selectedMeta.status).label}
                    </span>
                  )}
                  <span className="font-mono text-[12.5px] font-medium truncate" title={selectedFile}>
                    {selectedFile}
                  </span>
                  {selectedMeta && (
                    <span className="font-mono text-[11.5px] shrink-0 flex items-center gap-1.5">
                      {fileHunkCount > 0 && (
                        <span
                          className="font-sans text-[11px] px-1.5 py-0.5 rounded-md"
                          style={{ background: 'var(--bg-surface)', color: 'var(--text-secondary)', border: '1px solid var(--border)' }}
                        >
                          {fileHunkCount} 处修改
                        </span>
                      )}
                      {selectedMeta.additions > 0 && <span style={{ color: 'var(--status-ok)' }}>+{selectedMeta.additions}</span>}
                      {selectedMeta.deletions > 0 && <span style={{ color: 'var(--status-err)' }}>-{selectedMeta.deletions}</span>}
                    </span>
                  )}
                </div>

                <div className="flex items-center gap-1.5 shrink-0">
                  {scope === 'working' && selectedMeta && onRestoreFile && (
                    <button
                      type="button"
                      onClick={() => onRestoreFile(selectedFile)}
                      className="inline-flex items-center gap-1 px-2 py-1 rounded-md border text-[11.5px] cursor-pointer hover:bg-[var(--status-err-bg)]"
                      style={{ borderColor: 'var(--border)', color: 'var(--status-err)' }}
                      title="还原此文件的全部暂存与未暂存改动"
                    >
                      <RotateCcw size={12} />
                      <span>还原文件</span>
                    </button>
                  )}
                  {fileHunkCount > 1 && (
                    <div
                      className="inline-flex items-center rounded-md border overflow-hidden"
                      style={{ borderColor: 'var(--border)', background: 'var(--bg-canvas)' }}
                    >
                      <button
                        type="button"
                        onClick={() => jumpToHunk(-1)}
                        className="p-1 hover:bg-[var(--bg-hover)] cursor-pointer"
                        style={{ color: 'var(--text-secondary)' }}
                        title="上一处修改"
                      >
                        <ChevronUp size={13} />
                      </button>
                      <span
                        className="px-1.5 text-[10.5px] font-mono border-x"
                        style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                      >
                        {Math.min(activeHunkIdx + 1, fileHunkCount)}/{fileHunkCount} 处
                      </span>
                      <button
                        type="button"
                        onClick={() => jumpToHunk(1)}
                        className="p-1 hover:bg-[var(--bg-hover)] cursor-pointer"
                        style={{ color: 'var(--text-secondary)' }}
                        title="下一处修改"
                      >
                        <ChevronDown size={13} />
                      </button>
                    </div>
                  )}
                  <button
                    type="button"
                    onClick={handleCopyPath}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md border text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
                    style={{ borderColor: 'var(--border)', color: copiedPath ? 'var(--status-ok)' : 'var(--text-secondary)' }}
                  >
                    {copiedPath ? <Check size={12} /> : <Copy size={12} />}
                    <span>{copiedPath ? '已复制' : '复制路径'}</span>
                  </button>
                  {onOpenRawFile && (
                    <button
                      type="button"
                      onClick={() => {
                        onOpenRawFile(selectedFile);
                        onClose();
                      }}
                      className="inline-flex items-center gap-1 px-2 py-1 rounded-md border text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
                      style={{ borderColor: 'var(--border)', color: 'var(--text-secondary)' }}
                    >
                      <FileCode2 size={12} />
                      <span>查看源文件</span>
                    </button>
                  )}
                </div>
              </div>
            )}

            <div className="flex-1 min-h-0 overflow-auto font-mono text-[12px]">
              {!selectedFile ? (
                <div className="h-full flex items-center justify-center text-[13px]" style={{ color: 'var(--text-muted)' }}>
                  {activeFiles.length === 0 ? '当前范围暂无变更' : '请从左侧文件树选择一个文件查看 Diff'}
                </div>
              ) : diffLoading ? (
                <div className="p-6 text-[12.5px]" style={{ color: 'var(--text-muted)' }}>
                  正在加载 Diff…
                </div>
              ) : !diff || !diff.diff ? (
                <div className="p-6 text-[12.5px]" style={{ color: 'var(--text-muted)' }}>
                  无可显示的文本差异（可能是二进制文件或空文件）
                </div>
              ) : (
                <div className="min-w-full">
                  {diff.truncated && (
                    <div
                      className="m-3 px-3 py-1.5 rounded-lg text-[11.5px] font-sans"
                      style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                    >
                      该文件差异超过 256 KB，已截断显示
                    </div>
                  )}

                  {viewMode === 'unified' ? (
                    <div className="py-1">
                      {(() => {
                        let hunkCounter = 0;
                        return parsedLines.map((ln, idx) => {
                        if (ln.kind === 'meta') {
                          return (
                            <div
                              key={idx}
                              className="px-4 py-0.5 text-[11px]"
                              style={{ color: 'var(--text-muted)', background: 'var(--bg-surface)' }}
                            >
                              {ln.text}
                            </div>
                          );
                        }
                        if (ln.kind === 'hunk') {
                          const hIdx = hunkCounter++;
                          return (
                            <div
                              key={idx}
                              ref={(el) => {
                                hunkRefs.current[hIdx] = el;
                              }}
                              className="px-4 py-1 text-[11.5px] border-y my-0.5 flex items-center justify-between gap-2"
                              style={{
                                background: 'var(--diff-hunk-bg)',
                                color: 'var(--diff-hunk-text)',
                                borderColor: 'var(--border)',
                              }}
                            >
                              <span>{ln.text}</span>
                              <span className="font-sans text-[10.5px] opacity-75 shrink-0">第 {hIdx + 1} 处</span>
                            </div>
                          );
                        }
                        const bg =
                          ln.kind === 'add'
                            ? 'var(--diff-add-bg)'
                            : ln.kind === 'del'
                              ? 'var(--diff-del-bg)'
                              : 'transparent';
                        const color =
                          ln.kind === 'add'
                            ? 'var(--diff-add-text)'
                            : ln.kind === 'del'
                              ? 'var(--diff-del-text)'
                              : 'var(--text-primary)';
                        const prefix = ln.kind === 'add' ? '+' : ln.kind === 'del' ? '-' : ' ';
                        return (
                          <div key={idx} className="flex leading-[1.55]" style={{ background: bg }}>
                            <span
                              className="w-11 px-2 text-right select-none shrink-0 text-[11px] opacity-55 border-r"
                              style={{ borderColor: 'var(--border)' }}
                            >
                              {ln.oldNum ?? ''}
                            </span>
                            <span
                              className="w-11 px-2 text-right select-none shrink-0 text-[11px] opacity-55 border-r"
                              style={{ borderColor: 'var(--border)' }}
                            >
                              {ln.newNum ?? ''}
                            </span>
                            <span className="w-5 text-center select-none shrink-0 font-bold" style={{ color }}>
                              {prefix}
                            </span>
                            <span className={`flex-1 min-w-0 pr-4 ${codeWrapClass}`} style={{ color }}>
                              {ln.text || ' '}
                            </span>
                          </div>
                        );
                      });
                      })()}
                    </div>
                  ) : (
                    /* Side-by-Side Split Diff */
                    <div className="py-1">
                      {(() => {
                        let hunkCounter = 0;
                        return splitRows.map((row, idx) => {
                        if (row.kind === 'meta' || row.kind === 'hunk') {
                          const hIdx = row.kind === 'hunk' ? hunkCounter++ : -1;
                          return (
                            <div
                              key={idx}
                              ref={
                                hIdx >= 0
                                  ? (el) => {
                                      hunkRefs.current[hIdx] = el;
                                    }
                                  : undefined
                              }
                              className="px-4 py-1 text-[11.5px] border-y my-0.5 flex items-center justify-between gap-2"
                              style={{
                                background: row.kind === 'hunk' ? 'var(--diff-hunk-bg)' : 'var(--bg-surface)',
                                color: row.kind === 'hunk' ? 'var(--diff-hunk-text)' : 'var(--text-muted)',
                                borderColor: 'var(--border)',
                              }}
                            >
                              <span>{row.metaText}</span>
                              {hIdx >= 0 && (
                                <span className="font-sans text-[10.5px] opacity-75 shrink-0">第 {hIdx + 1} 处</span>
                              )}
                            </div>
                          );
                        }
                        const l = row.left;
                        const r = row.right;
                        const lBg = l?.kind === 'del' ? 'var(--diff-del-bg)' : !l ? 'var(--bg-surface)' : 'transparent';
                        const rBg = r?.kind === 'add' ? 'var(--diff-add-bg)' : !r ? 'var(--bg-surface)' : 'transparent';
                        const lCol = l?.kind === 'del' ? 'var(--diff-del-text)' : 'var(--text-primary)';
                        const rCol = r?.kind === 'add' ? 'var(--diff-add-text)' : 'var(--text-primary)';
                        return (
                          <div key={idx} className="grid grid-cols-2 leading-[1.55]">
                            <div
                              className="flex min-w-0 border-r"
                              style={{ background: lBg, borderColor: 'var(--border)' }}
                            >
                              <span
                                className="w-10 px-1.5 text-right select-none shrink-0 text-[11px] opacity-55 border-r"
                                style={{ borderColor: 'var(--border)' }}
                              >
                                {l?.oldNum ?? ''}
                              </span>
                              <span className="w-4 text-center select-none shrink-0" style={{ color: lCol }}>
                                {l?.kind === 'del' ? '-' : ' '}
                              </span>
                              <span className={`flex-1 min-w-0 pr-2 ${codeWrapClass}`} style={{ color: lCol }}>
                                {l ? l.text || ' ' : ' '}
                              </span>
                            </div>
                            <div className="flex min-w-0" style={{ background: rBg }}>
                              <span
                                className="w-10 px-1.5 text-right select-none shrink-0 text-[11px] opacity-55 border-r"
                                style={{ borderColor: 'var(--border)' }}
                              >
                                {r?.newNum ?? ''}
                              </span>
                              <span className="w-4 text-center select-none shrink-0" style={{ color: rCol }}>
                                {r?.kind === 'add' ? '+' : ' '}
                              </span>
                              <span className={`flex-1 min-w-0 pr-2 ${codeWrapClass}`} style={{ color: rCol }}>
                                {r ? r.text || ' ' : ' '}
                              </span>
                            </div>
                          </div>
                        );
                      });
                      })()}
                    </div>
                  )}
                </div>
              )}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};
