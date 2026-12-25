import React, { useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { getToken, setToken } from '../../api/client';

const breadcrumbMap: Record<string, string> = {
  dashboard: 'Dashboard',
  workflows: 'Workflows',
  runs: 'Runs',
  new: 'New',
  edit: 'Edit',
};

const Header: React.FC = () => {
  const location = useLocation();
  const navigate = useNavigate();
  const [searchQuery, setSearchQuery] = useState('');

  const pathSegments = location.pathname.split('/').filter(Boolean);

  const breadcrumbs = pathSegments.map((segment, index) => {
    const path = '/' + pathSegments.slice(0, index + 1).join('/');
    const label = breadcrumbMap[segment] || segment;
    const isLast = index === pathSegments.length - 1;
    return { label, path, isLast };
  });

  const handleSearch = (e: React.FormEvent) => {
    e.preventDefault();
    if (searchQuery.trim()) {
      navigate(`/workflows?search=${encodeURIComponent(searchQuery.trim())}`);
      setSearchQuery('');
    }
  };

  return (
    <header className="flex h-16 items-center justify-between gap-3 border-b border-slate-200 bg-white px-4 md:px-6">
      {/* Breadcrumbs */}
      <nav className="flex min-w-0 items-center gap-1 text-sm" aria-label="Breadcrumbs">
        <button
          onClick={() => navigate('/')}
          className="text-slate-400 hover:text-slate-600"
          aria-label="Start page"
        >
          <svg className="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
            <path strokeLinecap="round" strokeLinejoin="round" d="M2.25 12l8.954-8.955c.44-.439 1.152-.439 1.591 0L21.75 12M4.5 9.75v10.125c0 .621.504 1.125 1.125 1.125H9.75v-4.875c0-.621.504-1.125 1.125-1.125h2.25c.621 0 1.125.504 1.125 1.125V21h4.125c.621 0 1.125-.504 1.125-1.125V9.75M8.25 21h8.25" />
          </svg>
        </button>
        {breadcrumbs.map((crumb, i) => (
          <React.Fragment key={crumb.path}>
            <svg className="h-4 w-4 text-slate-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
              <path strokeLinecap="round" strokeLinejoin="round" d="M8.25 4.5l7.5 7.5-7.5 7.5" />
            </svg>
            {crumb.isLast ? (
              <span className="truncate font-medium text-slate-900">{crumb.label}</span>
            ) : (
              <button
                onClick={() => navigate(crumb.path)}
                className="truncate whitespace-nowrap text-slate-500 hover:text-slate-700"
              >
                {crumb.label}
              </button>
            )}
          </React.Fragment>
        ))}
      </nav>

      <div className="flex items-center gap-4">
        {/* Search */}
        <form onSubmit={handleSearch} className="relative hidden sm:block">
          <svg
            className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
            strokeWidth={1.5}
          >
            <path strokeLinecap="round" strokeLinejoin="round" d="M21 21l-5.197-5.197m0 0A7.5 7.5 0 105.196 5.196a7.5 7.5 0 0010.607 10.607z" />
          </svg>
          <input
            type="text"
            placeholder="Search workflows..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            className="input w-64 pl-10"
          />
        </form>

        {getToken() && (
          <button
            onClick={() => {
              setToken('');
              window.location.reload();
            }}
            className="btn-ghost btn-sm shrink-0"
          >
            Sign out
          </button>
        )}
      </div>
    </header>
  );
};

export default Header;
