import React from 'react';
import { Bar, BarChart, CartesianGrid, Legend, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import type { Stats } from '../../types';

/** Runs of the last 24 hours, one column per hour. */
export const RunsPerHourChart: React.FC<{ hours: Stats['hours'] }> = ({ hours }) => {
  const data = hours.map((h) => ({
    ...h,
    label: new Date(h.time).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
  }));
  return (
    <div className="card card-body">
      <h2 className="mb-4 !text-sm text-slate-900">Runs in the last 24 hours</h2>
      <ResponsiveContainer width="100%" height={240}>
        <BarChart data={data} margin={{ top: 5, right: 0, left: -24, bottom: 0 }}>
          <CartesianGrid vertical={false} stroke="#e2e8f0" />
          <XAxis dataKey="label" tick={{ fill: '#64748b', fontSize: 12 }} axisLine={{ stroke: '#e2e8f0' }} tickLine={false} minTickGap={24} />
          <YAxis allowDecimals={false} tick={{ fill: '#64748b', fontSize: 12 }} axisLine={false} tickLine={false} />
          <Tooltip cursor={{ fill: '#f1f5f9' }} contentStyle={{ border: '1px solid #e2e8f0', borderRadius: 8, fontSize: 12 }} />
          <Legend iconType="circle" iconSize={8} wrapperStyle={{ fontSize: 12 }} />
          <Bar isAnimationActive={false} stackId="runs" dataKey="success" name="Success" fill="#16a34a" />
          <Bar isAnimationActive={false} stackId="runs" dataKey="failed" name="Failed" fill="#dc2626" />
          <Bar isAnimationActive={false} stackId="runs" dataKey="other" name="Running or cancelled" fill="#94a3b8" />
        </BarChart>
      </ResponsiveContainer>
    </div>
  );
};
