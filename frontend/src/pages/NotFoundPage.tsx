import { Link, useLocation } from 'react-router-dom';
import { ArrowLeft, FolderKanban } from 'lucide-react';
import { useAuth } from '../context/AuthContext';

export function NotFoundPage() {
  const { pathname } = useLocation();
  const { user } = useAuth();

  return (
    <div
      className="grid min-h-dvh place-items-center bg-canvas p-4 text-ink"
      style={{ backgroundImage: 'var(--wood-light)' }}
    >
      <main className="work-card w-full max-w-lg p-7 sm:p-9">
        <p className="work-label text-ink-muted">404 · Page not found</p>
        <h1 className="work-title mt-3">This page does not exist</h1>
        <p className="mt-3 text-sm leading-relaxed text-ink-muted">
          We could not find a page at{' '}
          <code className="rounded border border-border bg-surface-muted px-1.5 py-0.5 text-xs font-semibold text-ink break-all">
            {pathname}
          </code>
          . The link may be outdated or mistyped.
        </p>

        <div className="mt-6 flex flex-wrap items-center gap-3">
          <Link to={user ? '/cases' : '/login'} className="work-primary text-sm">
            <FolderKanban className="h-4 w-4" aria-hidden="true" />
            <span>{user ? 'Go to case queue' : 'Sign in to Care Portal'}</span>
          </Link>
          <Link
            to="/"
            className="inline-flex min-h-[46px] items-center gap-1.5 rounded-[.7rem] border border-border-strong bg-surface-muted px-4 text-sm font-semibold text-ink hover:bg-[#f3e2c6]"
          >
            <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            <span>Back to Solvio</span>
          </Link>
        </div>
      </main>
    </div>
  );
}
