import React, { Suspense, lazy, useEffect, useState } from 'react';
import { NavLink, Navigate, Route, Routes } from 'react-router-dom';
import { TOKEN_NEEDED, getToken, setToken } from './api/client';
import Header from './components/common/Header';
import Sidebar, { navItems } from './components/common/Sidebar';
import RunDetail from './pages/runs/RunDetail';
import RunList from './pages/runs/RunList';
import WorkflowDetail from './pages/workflows/WorkflowDetail';
import WorkflowList from './pages/workflows/WorkflowList';

const Dashboard = lazy(() => import('./pages/monitor/Dashboard'));
const WorkflowEditor = lazy(() => import('./pages/workflows/WorkflowEditor'));

/** Asks for the token of the server and starts the page again with it. */
const TokenForm: React.FC = () => {
  const [value, setValue] = useState('');
  return (
    <main className="flex min-h-screen items-center justify-center p-4">
      <form
        className="card card-body w-full max-w-sm space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          setToken(value.trim());
          window.location.reload();
        }}
      >
        <h1>FlowForge</h1>
        {getToken() && <p className="text-sm text-red-700">The server does not accept the saved token.</p>}
        <label className="block text-sm font-medium text-slate-700">
          Access token
          <input
            type="password"
            className="input mt-1"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            autoComplete="current-password"
            autoFocus
            required
          />
        </label>
        <p className="text-xs text-slate-500">The value of FLOWFORGE_TOKEN on the server.</p>
        <button className="btn-primary w-full">Sign in</button>
      </form>
    </main>
  );
};

const App: React.FC = () => {
  const [collapsed, setCollapsed] = useState(false);
  const [tokenNeeded, setTokenNeeded] = useState(false);

  useEffect(() => {
    const ask = () => setTokenNeeded(true);
    window.addEventListener(TOKEN_NEEDED, ask);
    return () => window.removeEventListener(TOKEN_NEEDED, ask);
  }, []);

  if (tokenNeeded) return <TokenForm />;

  return (
    <div className="flex h-dvh overflow-hidden bg-surface-secondary">
      <Sidebar collapsed={collapsed} onToggle={() => setCollapsed(!collapsed)} />
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        <Header />
        <main className="min-h-0 flex-1 overflow-y-auto p-4 md:p-6">
          <Suspense fallback={<p className="text-sm text-slate-500">Loading</p>}>
            <Routes>
              <Route path="/dashboard" element={<Dashboard />} />
              <Route path="/workflows" element={<WorkflowList />} />
              <Route path="/workflows/new" element={<WorkflowEditor />} />
              <Route path="/workflows/:id" element={<WorkflowDetail />} />
              <Route path="/workflows/:id/edit" element={<WorkflowEditor />} />
              <Route path="/runs" element={<RunList />} />
              <Route path="/runs/:id" element={<RunDetail />} />
              <Route path="*" element={<Navigate to="/dashboard" replace />} />
            </Routes>
          </Suspense>
        </main>
        <nav className="flex border-t border-slate-200 bg-white md:hidden">
          {navItems.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              className={({ isActive }) =>
                `flex flex-1 flex-col items-center gap-0.5 py-2 text-xs ${isActive ? 'text-forge-700' : 'text-slate-500'}`
              }
            >
              {item.icon}
              {item.label}
            </NavLink>
          ))}
        </nav>
      </div>
    </div>
  );
};

export default App;
