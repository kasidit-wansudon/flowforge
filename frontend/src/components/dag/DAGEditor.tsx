import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import ReactFlow, {
  Background,
  Controls,
  MarkerType,
  useEdgesState,
  useNodesState,
  type Connection,
  type Edge,
  type Node,
  type ReactFlowInstance,
} from 'reactflow';
import 'reactflow/dist/style.css';
import type { TaskDefinition, TaskType } from '../../types';
import { connect, createsCycle, disconnect, layout, newTask, removeTask, renameTask } from '../../workflow';
import { nodeTypes, type TaskNodeData } from './NodeTypes';
import TaskForm from './TaskForm';

interface DAGEditorProps {
  tasks: TaskDefinition[];
  onChange: (tasks: TaskDefinition[]) => void;
  onError: (message: string) => void;
}

const palette: { type: TaskType; label: string; color: string }[] = [
  { type: 'http', label: 'HTTP request', color: 'bg-blue-50 text-blue-700 border-blue-300' },
  { type: 'script', label: 'Script', color: 'bg-green-50 text-green-700 border-green-300' },
  { type: 'condition', label: 'Condition', color: 'bg-yellow-50 text-yellow-800 border-yellow-300' },
  { type: 'delay', label: 'Delay', color: 'bg-slate-50 text-slate-700 border-slate-300' },
];

const DRAG_TYPE = 'application/flowforge-task';

const toNode = (task: TaskDefinition, position: { x: number; y: number }): Node<TaskNodeData> => ({
  id: task.id,
  type: 'taskNode',
  position,
  data: { label: task.name || task.id, taskType: task.type },
});

const toEdges = (tasks: TaskDefinition[]): Edge[] =>
  tasks.flatMap((task) =>
    (task.depends_on ?? []).map((dep) => ({
      id: `${dep} ${task.id}`,
      source: dep,
      target: task.id,
      type: 'smoothstep',
      markerEnd: { type: MarkerType.ArrowClosed, width: 16, height: 16 },
      style: { stroke: '#94a3b8', strokeWidth: 2 },
    })),
  );

/**
 * Draws the tasks and reports changes. The tasks belong to the parent; this component
 * only remembers where they are drawn and which one is selected.
 */
const DAGEditor: React.FC<DAGEditorProps> = ({ tasks, onChange, onError }) => {
  const initial = useMemo(() => {
    const places = layout(tasks);
    return tasks.map((t) => toNode(t, places.get(t.id)!));
    // Only for the first drawing; later changes are merged below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const [nodes, setNodes, onNodesChange] = useNodesState<TaskNodeData>(initial);
  const [edges, setEdges, onEdgesChange] = useEdgesState(toEdges(tasks));
  const [selected, setSelected] = useState<string | null>(null);
  const flow = useRef<ReactFlowInstance | null>(null);
  const positions = useRef(new Map<string, { x: number; y: number }>());

  // Keep what React Flow knows about a node (size, position) and update the rest.
  useEffect(() => {
    setNodes((old) => {
      const known = new Map(old.map((n) => [n.id, n]));
      const fallback = layout(tasks);
      return tasks.map((t) => {
        const node = known.get(t.id);
        const fresh = toNode(t, positions.current.get(t.id) ?? fallback.get(t.id)!);
        return node ? { ...node, data: fresh.data } : fresh;
      });
    });
    setEdges(toEdges(tasks));
  }, [tasks, setNodes, setEdges]);

  const add = (type: TaskType, position?: { x: number; y: number }) => {
    const task = newTask(type, tasks);
    const lowest = nodes.reduce<Node | null>((low, n) => (!low || n.position.y > low.position.y ? n : low), null);
    positions.current.set(task.id, position ?? { x: lowest?.position.x ?? 0, y: lowest ? lowest.position.y + 140 : 0 });
    onChange([...tasks, task]);
    setSelected(task.id);
    if (!position) setTimeout(() => flow.current?.fitView({ padding: 0.3, maxZoom: 1 }), 50);
  };

  const handleConnect = useCallback(
    ({ source, target }: Connection) => {
      if (!source || !target) return;
      if (createsCycle(tasks, source, target)) {
        onError('These tasks would wait for each other');
        return;
      }
      onChange(connect(tasks, source, target));
    },
    [tasks, onChange, onError],
  );

  const remove = (id: string) => {
    onChange(removeTask(tasks, id));
    setSelected(null);
  };

  const rename = (from: string, to: string) => {
    if (!/^[A-Za-z0-9][A-Za-z0-9_-]*$/.test(to) || tasks.some((t) => t.id === to)) {
      onError(`"${to}" is used already or contains other characters than letters, digits, - and _`);
      return;
    }
    const node = nodes.find((n) => n.id === from);
    if (node) positions.current.set(to, node.position);
    onChange(renameTask(tasks, from, to));
    setSelected(to);
  };

  const task = tasks.find((t) => t.id === selected);

  return (
    <div className="relative flex min-h-0 flex-1 flex-col md:flex-row">
      <div className="flex gap-2 overflow-x-auto border-b border-slate-200 bg-white p-3 md:w-48 md:flex-col md:border-b-0 md:border-r md:p-4">
        {palette.map((option) => (
          <button
            key={option.type}
            draggable
            onClick={() => add(option.type)}
            onDragStart={(e) => {
              e.dataTransfer.setData(DRAG_TYPE, option.type);
              e.dataTransfer.effectAllowed = 'move';
            }}
            className={`shrink-0 rounded-lg border px-3 py-2 text-left text-sm font-medium transition-shadow hover:shadow-md ${option.color}`}
          >
            {option.label}
          </button>
        ))}
        <p className="mt-2 hidden text-xs text-slate-500 md:block">
          Click to add a task or drag it to a place. Connect tasks from the lower dot of one to the upper dot of the next. Tasks that wait for
          the same task run at the same time.
        </p>
      </div>

      <div className="min-h-0 min-w-0 flex-1">
        <ReactFlow
          nodes={nodes}
          edges={edges}
          onInit={(instance) => (flow.current = instance)}
          onNodesChange={onNodesChange}
          onEdgesChange={onEdgesChange}
          onConnect={handleConnect}
          onNodesDelete={(gone) => {
            onChange(gone.reduce((list, n) => removeTask(list, n.id), tasks));
            setSelected(null);
          }}
          onEdgesDelete={(gone) => onChange(gone.reduce((list, e) => disconnect(list, e.source, e.target), tasks))}
          onDragOver={(e) => {
            e.preventDefault();
            e.dataTransfer.dropEffect = 'move';
          }}
          onDrop={(e) => {
            e.preventDefault();
            const type = e.dataTransfer.getData(DRAG_TYPE) as TaskType;
            if (type && flow.current) add(type, flow.current.screenToFlowPosition({ x: e.clientX, y: e.clientY }));
          }}
          onNodeClick={(_, node) => setSelected(node.id)}
          onPaneClick={() => setSelected(null)}
          nodeTypes={nodeTypes}
          fitView
          fitViewOptions={{ padding: 0.3, maxZoom: 1 }}
          minZoom={0.2}
          deleteKeyCode={['Delete', 'Backspace']}
        >
          <Background color="#e2e8f0" gap={20} size={1} />
          <Controls showInteractive={false} className="!border-slate-200 !bg-white !shadow-sm" />
        </ReactFlow>
      </div>

      {task && (
        <div className="absolute inset-x-0 bottom-0 z-10 max-h-[60%] overflow-y-auto border-t border-slate-200 bg-white p-4 shadow-lg md:static md:max-h-none md:w-80 md:border-l md:border-t-0 md:shadow-none">
          <button className="btn-secondary btn-sm mb-3 w-full md:hidden" onClick={() => setSelected(null)}>
            Back to the diagram
          </button>
          <TaskForm
            key={task.id}
            task={task}
            tasks={tasks}
            onChange={(next) => onChange(tasks.map((t) => (t.id === task.id ? next : t)))}
            onRename={(id) => rename(task.id, id)}
            onDelete={() => remove(task.id)}
          />
        </div>
      )}
    </div>
  );
};

export default DAGEditor;
