import React from 'react';

interface ErrorBoundaryProps {
  children: React.ReactNode;
}

interface ErrorBoundaryState {
  error: Error | null;
  componentStack: string;
}

export class ErrorBoundary extends React.Component<ErrorBoundaryProps, ErrorBoundaryState> {
  constructor(props: ErrorBoundaryProps) {
    super(props);
    this.state = { error: null, componentStack: '' };
  }

  static getDerivedStateFromError(error: Error): Partial<ErrorBoundaryState> {
    return { error };
  }

  componentDidCatch(error: Error, info: React.ErrorInfo): void {
    console.error('[Forktail] Uncaught UI render error:', error, info);
    this.setState({ error, componentStack: info.componentStack || '' });
  }

  render() {
    const { error, componentStack } = this.state;
    if (!error) {
      return this.props.children;
    }

    const details = [error.stack || `${error.name}: ${error.message}`, componentStack]
      .filter(Boolean)
      .join('\n\n');

    return (
      <div
        className="h-full w-full flex items-center justify-center p-6 overflow-auto"
        style={{
          background: 'var(--bg-sidebar, #f1f3f7)',
          color: 'var(--text-primary, #141925)',
        }}
      >
        <div
          className="w-full max-w-xl rounded-2xl border p-6 space-y-4"
          style={{
            background: 'var(--bg-elevated, #ffffff)',
            borderColor: 'var(--border-strong, #cdd4e3)',
            boxShadow: 'var(--shadow-modal, 0 20px 50px rgba(15, 23, 42, 0.14))',
          }}
        >
          <div className="flex items-center gap-3">
            <span
              className="w-8 h-8 rounded-lg flex items-center justify-center text-white text-[14px] font-bold shrink-0"
              style={{ background: '#dc2626' }}
            >
              !
            </span>
            <div>
              <h1 className="text-[16px] font-bold leading-tight">Forktail 界面渲染异常</h1>
              <p className="text-[12.5px] mt-0.5" style={{ color: 'var(--text-secondary, #4c566a)' }}>
                前端组件遇到未捕获的运行时错误，已阻止白屏。请刷新页面或将下方详情反馈排查。
              </p>
            </div>
          </div>

          <div
            className="rounded-xl border px-3.5 py-2.5 text-[12.5px] font-mono break-words"
            style={{
              background: 'rgba(220, 38, 38, 0.06)',
              borderColor: 'rgba(220, 38, 38, 0.25)',
              color: '#b91c1c',
            }}
          >
            {error.message || String(error)}
          </div>

          {details && (
            <details
              className="rounded-xl border text-[11.5px]"
              style={{
                background: 'var(--bg-surface, #f7f8fb)',
                borderColor: 'var(--border, #e5e8f0)',
              }}
            >
              <summary
                className="px-3 py-2 cursor-pointer select-none font-medium"
                style={{ color: 'var(--text-secondary, #4c566a)' }}
              >
                查看错误堆栈详情
              </summary>
              <pre
                className="px-3 pb-3 pt-1 m-0 overflow-auto max-h-60 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-all"
                style={{ color: 'var(--text-muted, #64748b)' }}
              >
                {details}
              </pre>
            </details>
          )}

          <div className="flex items-center justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={() => this.setState({ error: null, componentStack: '' })}
              className="px-3.5 py-2 rounded-lg border text-[12.5px] font-medium cursor-pointer"
              style={{
                background: 'var(--bg-canvas, #ffffff)',
                borderColor: 'var(--border-strong, #cdd4e3)',
                color: 'var(--text-primary, #141925)',
              }}
            >
              尝试恢复
            </button>
            <button
              type="button"
              onClick={() => window.location.reload()}
              className="px-4 py-2 rounded-lg text-[12.5px] font-medium text-white cursor-pointer"
              style={{ background: 'var(--accent, #2563eb)' }}
            >
              重新加载页面
            </button>
          </div>
        </div>
      </div>
    );
  }
}
