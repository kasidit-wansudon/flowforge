import { describe, expect, it } from 'vitest';
import type { TaskDefinition } from './types';
import { connect, createsCycle, disconnect, fromYaml, layout, newTask, removeTask, renameTask, toYaml, usedParams } from './workflow';

const tasks: TaskDefinition[] = [
  { id: 'fetch', type: 'http', config: { url: 'http://x' } },
  { id: 'check', type: 'condition', depends_on: ['fetch'], config: { expression: 'tasks.fetch.json.n > 1', on_true: 'big' } },
  { id: 'big', type: 'script', depends_on: ['check'], condition: 'tasks.fetch-2.x == 1', config: { script: 'echo $N', env: { N: '${tasks.fetch.json.n}' } } },
];

describe('workflow', () => {
  it('survives the way through YAML with everything the editor does not show', () => {
    const def = {
      id: 'x',
      version: 7,
      name: 'Report',
      triggers: [{ type: 'cron' as const, config: { schedule: '0 7 * * *' } }],
      on_failure: { webhook: 'http://y' },
      timeout: '5m',
      tasks,
    };
    const { id: _id, version: _version, ...content } = def;
    expect(toYaml(def)).not.toContain('version');
    expect(fromYaml(toYaml(def))).toEqual(content);
  });

  it('explains YAML that is not a workflow', () => {
    expect(() => fromYaml('name: x')).toThrow(/list of tasks/);
    expect(() => fromYaml('tasks: [{name: a}]')).toThrow(/id and a type/);
    expect(() => fromYaml('tasks: [')).toThrow();
  });

  it('renames a task everywhere and only there', () => {
    const renamed = renameTask(tasks, 'fetch', 'load');
    expect(renamed.map((t) => t.id)).toEqual(['load', 'check', 'big']);
    expect(renamed[1]).toMatchObject({ depends_on: ['load'], config: { expression: 'tasks.load.json.n > 1' } });
    expect(renamed[2]).toMatchObject({ condition: 'tasks.fetch-2.x == 1', config: { env: { N: '${tasks.load.json.n}' } } });
    expect(renameTask(tasks, 'big', 'large')[1].config).toMatchObject({ on_true: 'large' });
  });

  it('removes a task with everything that points to it', () => {
    expect(removeTask(tasks, 'big')[1].config).toEqual({ expression: 'tasks.fetch.json.n > 1' });
    expect(removeTask(tasks, 'check')[1]).not.toHaveProperty('depends_on');
  });

  it('connects tasks but not in a circle', () => {
    expect(createsCycle(tasks, 'big', 'fetch')).toBe(true);
    expect(createsCycle(tasks, 'fetch', 'fetch')).toBe(true);
    expect(createsCycle(tasks, 'fetch', 'big')).toBe(false);
    expect(connect(tasks, 'fetch', 'big')[2].depends_on).toEqual(['check', 'fetch']);
    expect(disconnect(tasks, 'check', 'big')[2]).not.toHaveProperty('depends_on');
  });

  it('gives new tasks free IDs', () => {
    expect(newTask('http', [{ id: 'http-1', type: 'http' }]).id).toBe('http-2');
  });

  it('finds the parameters', () => {
    const def = { name: 'x', tasks: [{ id: 'a', type: 'script' as const, condition: 'params.go', config: { env: { A: '${params.user.name} ${params.go}' } } }] };
    expect(usedParams(def).sort()).toEqual(['go', 'user']);
  });

  it('puts every task below its dependencies, also when they form a circle', () => {
    const places = layout(tasks);
    expect(places.get('big')!.y).toBeGreaterThan(places.get('check')!.y);
    expect(layout([{ id: 'a', type: 'delay', depends_on: ['b'] }, { id: 'b', type: 'delay', depends_on: ['a'] }]).size).toBe(2);
  });
});
