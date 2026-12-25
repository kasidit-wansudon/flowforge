import React, { useEffect, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { api, ApiError, errorText } from '../../api/client';
import DAGEditor from '../../components/dag/DAGEditor';
import { useWorkflow } from '../../hooks/useWorkflows';
import type { WorkflowDefinition } from '../../types';
import { emptyWorkflow, fromYaml, toYaml } from '../../workflow';

/**
 * Edits a workflow as a diagram or as text. Both show the same definition; what the
 * diagram has no fields for (triggers, retries in detail) is kept.
 */
const WorkflowEditor: React.FC = () => {
  const { id } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const { workflow, loading, error: loadError } = useWorkflow(id);

  const [def, setDef] = useState<WorkflowDefinition>(emptyWorkflow);
  const [text, setText] = useState<string | null>(null); // null: the diagram is shown
  const [saving, setSaving] = useState(false);
  const [changed, setChanged] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (workflow?.definition) setDef(workflow.definition);
  }, [workflow]);

  useEffect(() => {
    if (!changed) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [changed]);

  const change = (next: WorkflowDefinition) => {
    setDef(next);
    setChanged(true);
    setError(null);
  };

  const showDiagram = () => {
    if (text === null) return;
    try {
      setDef(fromYaml(text));
      setText(null);
      setError(null);
    } catch (e) {
      setError(errorText(e));
    }
  };

  const save = async () => {
    setSaving(true);
    setError(null);
    try {
      const content = text ?? def;
      const saved = id && workflow ? await api.workflow.update(id, content, workflow.version) : await api.workflow.create(content);
      setChanged(false);
      navigate(`/workflows/${saved.id}`);
    } catch (e) {
      const hint = e instanceof ApiError && e.status === 412 ? '. Keep your work with Download, then open the editor again.' : '';
      setError(errorText(e) + hint);
    } finally {
      setSaving(false);
    }
  };

  // The ID of a stored workflow cannot be changed, so it is not shown.
  const yaml = () => toYaml(id ? { ...def, id: undefined } : def);

  const download = () => {
    const url = URL.createObjectURL(new Blob([text ?? yaml()], { type: 'application/yaml' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = `${def.name || 'workflow'}.yaml`;
    a.click();
    URL.revokeObjectURL(url);
  };

  if (id && loading) return <p className="text-sm text-slate-500">Loading the workflow</p>;
  if (id && loadError) return <p className="text-sm text-red-700">{loadError}</p>;

  const tab = (active: boolean) =>
    `px-3 py-1.5 text-xs font-medium rounded-md ${active ? 'bg-white text-slate-900 shadow-sm' : 'text-slate-600'}`;

  return (
    <div className="-m-4 flex h-[calc(100%+2rem)] flex-col md:-m-6 md:h-[calc(100%+3rem)]">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 bg-white px-4 py-3">
        <div className="flex w-full flex-wrap gap-2 md:w-auto md:min-w-0 md:flex-1">
          <input
            type="text"
            value={def.name}
            onChange={(e) => change({ ...def, name: e.target.value })}
            placeholder="Workflow name"
            aria-label="Workflow name"
            disabled={text !== null}
            className="input md:!w-56 font-semibold disabled:bg-slate-50 disabled:text-slate-500"
          />
          <input
            type="text"
            value={def.description ?? ''}
            onChange={(e) => change({ ...def, description: e.target.value })}
            placeholder="Description"
            aria-label="Description"
            disabled={text !== null}
            className="input md:!w-72 disabled:bg-slate-50 disabled:text-slate-500"
          />
        </div>
        <div className="flex items-center gap-2">
          <div className="flex rounded-lg bg-slate-100 p-0.5">
            <button className={tab(text === null)} aria-pressed={text === null} onClick={showDiagram}>
              Diagram
            </button>
            <button className={tab(text !== null)} aria-pressed={text !== null} onClick={() => text === null && setText(yaml())}>
              YAML
            </button>
          </div>
          <button onClick={download} className="btn-secondary btn-sm">
            Download
          </button>
          <button onClick={save} disabled={saving} className="btn-primary btn-sm">
            {saving ? 'Saving' : id ? 'Save' : 'Create'}
          </button>
        </div>
      </div>

      {error && (
        <p className="whitespace-pre-wrap border-b border-red-200 bg-red-50 px-4 py-2 text-sm text-red-700" role="alert">
          {error}
        </p>
      )}

      {text === null ? (
        <DAGEditor tasks={def.tasks} onChange={(tasks) => change({ ...def, tasks })} onError={setError} />
      ) : (
        <textarea
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            setChanged(true);
          }}
          aria-label="Workflow as YAML"
          spellCheck={false}
          className="min-h-0 flex-1 resize-none border-0 bg-slate-900 p-4 font-mono text-sm leading-relaxed text-slate-100 focus:outline-none"
        />
      )}
    </div>
  );
};

export default WorkflowEditor;
