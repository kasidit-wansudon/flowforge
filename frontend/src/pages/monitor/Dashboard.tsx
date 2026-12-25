import React from 'react';
import { useNavigate } from 'react-router-dom';
import { formatDistanceToNow } from 'date-fns';
import { api } from '../../api/client';
import StatusBadge from '../../components/common/StatusBadge';
import { RunsPerHourChart } from '../../components/metrics/Charts';
import StatCard from '../../components/metrics/StatCard';
import { useApi } from '../../hooks/useApi';

const Dashboard: React.FC = () => {
  const navigate = useNavigate();
  const { data: stats, error } = useApi('stats', api.stats, () => 5000);
  const avg = stats?.avg_duration_ms;

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-slate-900">Dashboard</h1>
        <p className="mt-1 text-sm text-slate-500">Success rate and duration count the runs of the last 24 hours</p>
      </div>

      {error && <div className="rounded-lg border border-red-200 bg-red-50 p-4 text-sm text-red-700">{error}</div>}

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <StatCard
          label="Workflows"
          value={stats?.workflows ?? '--'}
          color="blue"
          icon={
            <svg className="h-6 w-6" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
              <path strokeLinecap="round" strokeLinejoin="round" d="M7.5 21L3 16.5m0 0L7.5 12M3 16.5h13.5m0-13.5L21 7.5m0 0L16.5 12M21 7.5H7.5" />
            </svg>
          }
        />
        <StatCard
          label="Active runs"
          value={stats?.active_runs ?? '--'}
          color="green"
          icon={
            <svg className="h-6 w-6" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
              <path strokeLinecap="round" strokeLinejoin="round" d="M5.25 5.653c0-.856.917-1.398 1.667-.986l11.54 6.348a1.125 1.125 0 010 1.971l-11.54 6.347a1.125 1.125 0 01-1.667-.985V5.653z" />
            </svg>
          }
        />
        <StatCard
          label="Success rate"
          value={stats?.success_rate == null ? '--' : `${stats.success_rate.toFixed(0)}%`}
          color="amber"
          icon={
            <svg className="h-6 w-6" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
              <path strokeLinecap="round" strokeLinejoin="round" d="M9 12.75L11.25 15 15 9.75M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
            </svg>
          }
        />
        <StatCard
          label="Average duration"
          value={avg == null ? '--' : avg < 1000 ? `${avg.toFixed(0)}ms` : `${(avg / 1000).toFixed(1)}s`}
          color="purple"
          icon={
            <svg className="h-6 w-6" fill="none" viewBox="0 0 24 24" stroke="currentColor" strokeWidth={1.5}>
              <path strokeLinecap="round" strokeLinejoin="round" d="M12 6v6h4.5m4.5 0a9 9 0 11-18 0 9 9 0 0118 0z" />
            </svg>
          }
        />
      </div>

      {stats && <RunsPerHourChart hours={stats.hours} />}

      <div className="card">
        <div className="flex items-center justify-between border-b border-slate-200 px-4 py-4 md:px-6">
          <h2 className="!text-sm text-slate-900">Latest runs</h2>
          <button onClick={() => navigate('/runs')} className="text-xs text-forge-600 hover:text-forge-700">
            View all
          </button>
        </div>
        <div className="divide-y divide-slate-100">
          {stats?.recent_runs.map((run) => (
            <button
              key={run.id}
              onClick={() => navigate(`/runs/${run.id}`)}
              className="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-slate-50 md:px-6"
            >
              <StatusBadge status={run.status} size="sm" />
              <span className="min-w-0 flex-1 truncate text-sm font-medium text-slate-900">{run.workflow_name}</span>
              <span className="hidden text-xs text-slate-500 sm:block">{run.trigger}</span>
              <span className="shrink-0 text-xs text-slate-500">
                {formatDistanceToNow(new Date(run.started_at), { addSuffix: true })}
              </span>
            </button>
          ))}
          {stats?.recent_runs.length === 0 && (
            <p className="py-8 text-center text-sm text-slate-500">No runs yet. Create a workflow and start it.</p>
          )}
        </div>
      </div>
    </div>
  );
};

export default Dashboard;
