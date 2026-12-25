// Functions on workflow definitions, used by the editor and the graph.
import { Document, parse, visit } from 'yaml';
import type { TaskDefinition, TaskType, WorkflowDefinition } from './types';

export const emptyWorkflow: WorkflowDefinition = { name: '', tasks: [] };

/** Texts that a YAML reader could take for a number, like 1_000 or 0o755. */
const NUMBER_LIKE = /^[-+]?(0[box]|[\d_.]+(e|$))/i;

/**
 * Writes a definition as YAML, without the version, which the server counts. Texts that
 * look like something else get quotes, also under the older rules (YAML 1.1) that the
 * server and many other programs follow: 2027-01-01 is a date there.
 */
export function toYaml(def: WorkflowDefinition): string {
  const { id, version: _version, name, description, ...rest } = def;
  const doc = new Document({ name, id, description: description || undefined, ...rest }, { version: '1.1' });
  visit(doc, {
    Scalar(_, node) {
      if (typeof node.value === 'string' && NUMBER_LIKE.test(node.value)) node.type = 'QUOTE_DOUBLE';
    },
  });
  return doc.toString({ lineWidth: 0 });
}

/** Reads YAML. The server checks the content; this only makes sure that it can be drawn. */
export function fromYaml(text: string): WorkflowDefinition {
  const def = parse(text, { merge: true }) as WorkflowDefinition | null;
  if (!def || typeof def !== 'object' || !Array.isArray(def.tasks)) {
    throw new Error('A workflow needs a list of tasks');
  }
  if (def.tasks.some((t) => !t || typeof t.id !== 'string' || typeof t.type !== 'string')) {
    throw new Error('Every task needs an id and a type');
  }
  return { ...def, name: def.name ?? '' };
}

const defaults: Record<TaskType, Record<string, unknown>> = {
  http: { method: 'GET', url: '' },
  script: { language: 'bash', script: '' },
  condition: { expression: '' },
  delay: { duration: '10s' },
};

/** A new task with an ID that is still free, like http-2. */
export function newTask(type: TaskType, tasks: TaskDefinition[]): TaskDefinition {
  let n = 1;
  while (tasks.some((t) => t.id === `${type}-${n}`)) n++;
  return { id: `${type}-${n}`, type, config: { ...defaults[type] } };
}

/** Whether `to` would have to wait for itself if it depended on `from`. */
export function createsCycle(tasks: TaskDefinition[], from: string, to: string): boolean {
  const seen = new Set<string>();
  const reaches = (id: string): boolean => {
    if (id === to) return true;
    if (seen.has(id)) return false;
    seen.add(id);
    return (tasks.find((t) => t.id === id)?.depends_on ?? []).some(reaches);
  };
  return reaches(from);
}

const withDeps = (task: TaskDefinition, deps: string[]): TaskDefinition => {
  const { depends_on: _old, ...rest } = task;
  return deps.length ? { ...rest, depends_on: deps } : rest;
};

export function connect(tasks: TaskDefinition[], from: string, to: string): TaskDefinition[] {
  return tasks.map((t) => (t.id === to && !t.depends_on?.includes(from) ? withDeps(t, [...(t.depends_on ?? []), from]) : t));
}

export function disconnect(tasks: TaskDefinition[], from: string, to: string): TaskDefinition[] {
  return tasks.map((t) => (t.id === to ? withDeps(t, (t.depends_on ?? []).filter((d) => d !== from)) : t));
}

const BRANCHES = ['on_true', 'on_false'];

/** Removes a task and everything that points to it. */
export function removeTask(tasks: TaskDefinition[], id: string): TaskDefinition[] {
  return tasks
    .filter((t) => t.id !== id)
    .map((t) => (t.depends_on?.includes(id) ? withDeps(t, t.depends_on.filter((d) => d !== id)) : t))
    .map((t) => {
      const config = Object.entries(t.config ?? {}).filter(([k, v]) => !(t.type === 'condition' && BRANCHES.includes(k) && v === id));
      return t.config ? { ...t, config: Object.fromEntries(config) } : t;
    });
}

/** Changes the ID of a task, also in dependencies, branches and ${tasks.id...} references. */
export function renameTask(tasks: TaskDefinition[], from: string, to: string): TaskDefinition[] {
  const text = (s: string) => s.replaceAll(`\${tasks.${from}.`, `\${tasks.${to}.`);
  const expression = (s: string) =>
    text(s).replace(/(^|[^\w.-])tasks\.([\w-]+)/g, (all, before: string, id: string) => (id === from ? `${before}tasks.${to}` : all));
  const deep = (v: unknown): unknown => {
    if (typeof v === 'string') return text(v);
    if (Array.isArray(v)) return v.map(deep);
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, deep(x)]));
    return v;
  };
  return tasks.map((t) => {
    const task: TaskDefinition = { ...t, id: t.id === from ? to : t.id };
    if (t.depends_on) task.depends_on = t.depends_on.map((d) => (d === from ? to : d));
    if (t.condition) task.condition = expression(t.condition);
    if (t.config) {
      task.config = deep(t.config) as Record<string, unknown>;
      if (t.type === 'condition') {
        for (const b of BRANCHES) if (task.config[b] === from) task.config[b] = to;
        if (typeof task.config.expression === 'string') task.config.expression = expression(task.config.expression);
      }
    }
    return task;
  });
}

/** Reads lines of "name: value". unread holds the lines that are something else. */
export function textToMap(text: string): { map: Record<string, string>; unread: string[] } {
  const entries: [string, string][] = [];
  const unread: string[] = [];
  for (const line of text.split('\n')) {
    const m = /^\s*([^:\s][^:]*):\s*(.*)$/.exec(line);
    if (m) entries.push([m[1].trim(), m[2]]);
    else if (line.trim()) unread.push(line.trim());
  }
  return { map: Object.fromEntries(entries), unread };
}

/** Writes a map as lines of "name: value", or gives null if reading them would change it. */
export function mapToText(value: unknown): string | null {
  const entries = Object.entries((value as Record<string, unknown>) ?? {});
  const text = entries.map(([k, v]) => `${k}: ${v}`).join('\n');
  const { map, unread } = textToMap(text);
  const same = Object.keys(map).length === entries.length && entries.every(([k, v]) => typeof v !== 'object' && map[k] === String(v));
  return same && !unread.length ? text : null;
}

/** Names of the parameters a workflow uses, to prefill the form that starts it. */
export function usedParams(def: WorkflowDefinition): string[] {
  const names = new Set<string>();
  for (const [, name] of JSON.stringify(def).matchAll(/(?:\$\{|\b)params\.([\w-]+)/g)) names.add(name);
  return [...names];
}

/** Places tasks in rows: each one below all tasks it depends on. */
export function layout(tasks: TaskDefinition[], gapX = 240, gapY = 140): Map<string, { x: number; y: number }> {
  const byId = new Map(tasks.map((t) => [t.id, t]));
  const rows = new Map<string, number>();
  const row = (id: string, path: string[]): number => {
    if (path.includes(id)) return 0; // a cycle in a text that is being edited
    const known = rows.get(id);
    if (known !== undefined) return known;
    const deps = (byId.get(id)?.depends_on ?? []).filter((d) => byId.has(d));
    const value = deps.length ? Math.max(...deps.map((d) => row(d, [...path, id]))) + 1 : 0;
    rows.set(id, value);
    return value;
  };
  const inRow: string[][] = [];
  for (const t of tasks) (inRow[row(t.id, [])] ??= []).push(t.id);
  const places = new Map<string, { x: number; y: number }>();
  inRow.forEach((ids, y) => ids.forEach((id, i) => places.set(id, { x: (i - (ids.length - 1) / 2) * gapX, y: y * gapY })));
  return places;
}
