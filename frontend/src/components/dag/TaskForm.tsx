import React, { useEffect, useState } from 'react';
import type { TaskDefinition } from '../../types';
import { mapToText, textToMap } from '../../workflow';

interface TaskFormProps {
  task: TaskDefinition;
  tasks: TaskDefinition[];
  onChange: (task: TaskDefinition) => void;
  onRename: (id: string) => void;
  onDelete: () => void;
}

const Field: React.FC<{ label: string; hint?: string; children: React.ReactNode }> = ({ label, hint, children }) => (
  <label className="block text-xs font-medium text-slate-600">
    {label}
    {children}
    {hint && <span className="mt-1 block font-normal text-slate-500">{hint}</span>}
  </label>
);

/** Edits a map as lines of "name: value", if all of it fits into such lines. */
const MapField: React.FC<{ value: unknown; onChange: (v?: Record<string, string>) => void; placeholder: string }> = ({
  value,
  onChange,
  placeholder,
}) => {
  const [text, setText] = useState(() => mapToText(value));
  if (text === null) {
    return <span className="mt-1 block font-normal text-slate-500">Some values do not fit into one line. Change them in the YAML view.</span>;
  }
  const { unread } = textToMap(text);
  return (
    <>
      <textarea
        className="input mt-1 h-20 font-mono text-xs"
        spellCheck={false}
        placeholder={placeholder}
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          const { map } = textToMap(e.target.value);
          onChange(Object.keys(map).length ? map : undefined);
        }}
      />
      {unread.length > 0 && (
        <span className="mt-1 block font-normal text-red-700">Not saved, write it as name: value: {unread.join(', ')}</span>
      )}
    </>
  );
};

/** The fields of one task. Rendered with the task ID as key. */
const TaskForm: React.FC<TaskFormProps> = ({ task, tasks, onChange, onRename, onDelete }) => {
  const [id, setId] = useState(task.id);
  useEffect(() => setId(task.id), [task.id]);

  /** Sets a field, or removes it when it is empty. */
  const set = (field: keyof TaskDefinition, value: unknown) => {
    const next = { ...task, [field]: value } as TaskDefinition;
    if (value === undefined || value === '') delete next[field];
    onChange(next);
  };
  const config = task.config ?? {};
  const setConfig = (field: string, value: unknown) => {
    const next = { ...config, [field]: value };
    if (value === undefined || value === '') delete next[field];
    set('config', next);
  };
  const str = (field: string) => (config[field] === undefined ? '' : String(config[field]));

  const text = (field: string, label: string, placeholder?: string, hint?: string) => (
    <Field label={label} hint={hint}>
      <input className="input mt-1" placeholder={placeholder} value={str(field)} onChange={(e) => setConfig(field, e.target.value)} />
    </Field>
  );
  const select = (field: string, label: string, options: string[], empty?: string) => (
    <Field label={label}>
      <select className="input mt-1" value={str(field)} onChange={(e) => setConfig(field, e.target.value)}>
        {empty !== undefined && <option value="">{empty}</option>}
        {options.map((o) => (
          <option key={o}>{o}</option>
        ))}
      </select>
    </Field>
  );
  const branches = tasks.filter((t) => t.depends_on?.includes(task.id)).map((t) => t.id);

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between">
        <h3 className="!text-sm text-slate-900">{task.type} task</h3>
        <button onClick={onDelete} className="rounded-lg px-2 py-1 text-xs text-red-700 hover:bg-red-50">
          Delete task
        </button>
      </div>
      <Field label="ID" hint="Other tasks use its result as ${tasks.ID...}">
        <input
          className="input mt-1 font-mono"
          value={id}
          onChange={(e) => setId(e.target.value)}
          onBlur={() => (id === task.id ? undefined : onRename(id))}
          onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()}
        />
      </Field>
      <Field label="Name">
        <input className="input mt-1" placeholder={task.id} value={task.name ?? ''} onChange={(e) => set('name', e.target.value)} />
      </Field>

      <div className="space-y-3 border-t border-slate-200 pt-4">
        {task.type === 'http' && (
          <>
            {select('method', 'Method', ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD'])}
            {text('url', 'URL', 'https://api.example.com/data')}
            <Field label="Headers">
              <MapField value={config.headers} onChange={(v) => setConfig('headers', v)} placeholder="Accept: application/json" />
            </Field>
            {typeof config.body === 'object' ? (
              <p className="text-xs text-slate-500">The body is written as an object. Change it in the YAML view.</p>
            ) : (
              <Field label="Body">
                <textarea
                  className="input mt-1 h-20 font-mono text-xs"
                  spellCheck={false}
                  value={str('body')}
                  onChange={(e) => setConfig('body', e.target.value)}
                />
              </Field>
            )}
          </>
        )}
        {task.type === 'script' && (
          <>
            {select('language', 'Language', ['bash', 'python3', 'node'], 'bash (default)')}
            <Field label="Script">
              <textarea
                className="input mt-1 h-40 font-mono text-xs"
                spellCheck={false}
                placeholder={'echo "Hello $NAME"'}
                value={str('script')}
                onChange={(e) => setConfig('script', e.target.value)}
              />
            </Field>
            <Field label="Environment variables" hint="Results and parameters reach a script only through variables">
              <MapField value={config.env} onChange={(v) => setConfig('env', v)} placeholder="NAME: ${params.name}" />
            </Field>
          </>
        )}
        {task.type === 'condition' && (
          <>
            {text('expression', 'Expression', 'tasks.fetch.status_code == 200')}
            {select('on_true', 'If true, only', branches, '(no choice)')}
            {select('on_false', 'If false, only', branches, '(no choice)')}
            <p className="text-xs text-slate-500">Connect the following tasks first, then choose them here.</p>
          </>
        )}
        {task.type === 'delay' && text('duration', 'Duration', '30s', 'Like 30s, 5m or 1h30m')}
      </div>

      <div className="space-y-3 border-t border-slate-200 pt-4">
        <Field label="Timeout of one attempt">
          <input className="input mt-1" placeholder="5m" value={task.timeout ?? ''} onChange={(e) => set('timeout', e.target.value)} />
        </Field>
        <Field label="Retries after a failure">
          <input
            type="number"
            min={0}
            className="input mt-1"
            value={task.retry?.max_retries ?? 0}
            onChange={(e) => {
              const max = Math.max(0, parseInt(e.target.value) || 0);
              set('retry', max ? { ...task.retry, max_retries: max } : undefined);
            }}
          />
        </Field>
        <Field label="Run only if">
          <input
            className="input mt-1"
            placeholder="params.env == prod"
            value={task.condition ?? ''}
            onChange={(e) => set('condition', e.target.value)}
          />
        </Field>
      </div>
    </div>
  );
};

export default TaskForm;
