// @vitest-environment happy-dom
import React, { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import Header from '../components/common/Header';
import WorkflowDetail from './workflows/WorkflowDetail';
import WorkflowEditor from './workflows/WorkflowEditor';
import WorkflowList from './workflows/WorkflowList';

const definition = {
  id: 'daily',
  version: 3,
  name: 'Daily',
  tasks: [{ id: 'a', type: 'script', config: { script: 'true', env: { DAY: '2027-01-01', N: '${params.n}' } } }],
};
const workflow = { ...definition, description: '', status: 'active', task_count: 1, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z', definition };

let root: Root;
const requests: { method: string; url: string; headers: Record<string, string>; body?: string }[] = [];
let answer: (url: string, method: string) => { status: number; body: unknown };

beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  vi.stubGlobal('fetch', async (url: string, init: { method: string; headers: Record<string, string>; body?: string }) => {
    requests.push({ url, ...init });
    const { status, body } = answer(url, init.method);
    return new Response(JSON.stringify(body), { status });
  });
  requests.length = 0;
  answer = (url) => ({ status: 200, body: url.includes('?') ? { data: [], total: 0, page: 1, page_size: 20 } : workflow });
  document.body.innerHTML = '<div id="root"></div>';
  root = createRoot(document.getElementById('root')!);
});
afterEach(async () => {
  await act(async () => root.unmount());
  vi.unstubAllGlobals();
});

const wait = (ms = 0) => act(() => new Promise((done) => setTimeout(done, ms)));
const open = async (path: string) => {
  await act(async () =>
    root.render(
      <MemoryRouter initialEntries={[path]}>
        <Header />
        <Routes>
          <Route path="/workflows" element={<WorkflowList />} />
          <Route path="/workflows/new" element={<WorkflowEditor />} />
          <Route path="/workflows/:id" element={<WorkflowDetail />} />
          <Route path="/workflows/:id/edit" element={<WorkflowEditor />} />
        </Routes>
      </MemoryRouter>,
    ),
  );
  await wait();
};
const type = (field: Element, value: string) =>
  act(async () => {
    const proto = field instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(field, value);
    field.dispatchEvent(new Event('input', { bubbles: true }));
  });
const click = async (name: string) => {
  const buttons = [...document.querySelectorAll('button')].filter((b) => b.textContent!.trim() === name);
  await act(async () => buttons.at(-1)!.click());
  await wait();
};
const find = (selector: string) => document.querySelector(selector)!;

it('searches from the header while the list is open, and from the list', async () => {
  await open('/workflows');
  await type(find('header input'), 'daily');
  await act(async () => find('header form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })));
  await wait(400);
  expect(requests.at(-1)!.url).toContain('search=daily');
  const field = [...document.querySelectorAll('input')].at(-1)!;
  expect(field.value).toBe('daily');

  await type(field, 'weekly');
  await wait(400);
  expect(requests.at(-1)!.url).toContain('search=weekly');
  await type(field, '');
  await wait(400);
  expect(requests.at(-1)!.url).not.toContain('search');
});

it('saves the diagram without changing texts, and only over the version it was made from', async () => {
  await open('/workflows/daily/edit');
  await type(find('[aria-label=Description]'), 'new');
  answer = () => ({ status: 412, body: { error: 'somebody else has changed this workflow' } });
  await click('Save');
  const put = requests.at(-1)!;
  expect(put.method).toBe('PUT');
  expect(put.headers).toMatchObject({ 'If-Match': '3', 'Content-Type': 'application/json' });
  expect(JSON.parse(put.body!)).toMatchObject({ description: 'new', tasks: [{ config: { env: { DAY: '2027-01-01' } } }] });
  expect(find('[role=alert]').textContent).toMatch(/somebody else.*Download/);
});

it('keeps the ID that was written for a new workflow', async () => {
  await open('/workflows/new');
  await click('YAML');
  await type(find('[aria-label="Workflow as YAML"]'), 'name: รายงาน\nid: thai-report\ntasks: [{id: a, type: delay, config: {duration: 1s}}]');
  await click('Diagram');
  await click('Create');
  expect(JSON.parse(requests.find((r) => r.method === 'POST')!.body!)).toMatchObject({ id: 'thai-report', name: 'รายงาน' });
});

it('sends long numbers in parameters as they were written', async () => {
  await open('/workflows/daily');
  await click('Start');
  await type(find('textarea'), '{"n": 1234567890123456789}');
  answer = (_, method) => (method === 'POST' ? { status: 202, body: { run_id: 'r' } } : { status: 200, body: workflow });
  await click('Start');
  expect(requests.find((r) => r.method === 'POST')!.body).toBe('{"params":{"n": 1234567890123456789}}');
});
