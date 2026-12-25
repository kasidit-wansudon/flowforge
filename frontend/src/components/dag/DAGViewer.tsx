import React, { useMemo } from 'react';
import ReactFlow, {
  Background,
  Controls,
  type Node,
  type Edge,
  MarkerType,
} from 'reactflow';
import 'reactflow/dist/style.css';
import { nodeTypes, type TaskNodeData } from './NodeTypes';
import { layout } from '../../workflow';
import type { TaskDefinition, TaskState } from '../../types';

interface DAGViewerProps {
  tasks: TaskDefinition[];
  taskStates?: TaskState[];
  className?: string;
}

function layoutNodes(tasks: TaskDefinition[]): Node<TaskNodeData>[] {
  const places = layout(tasks);
  return tasks.map((task) => ({
    id: task.id,
    type: 'taskNode',
    position: places.get(task.id)!,
    data: { label: task.name || task.id, taskType: task.type },
  }));
}

const DAGViewer: React.FC<DAGViewerProps> = ({ tasks, taskStates, className = '' }) => {
  const { nodes, edges } = useMemo(() => {
    const baseNodes = layoutNodes(tasks);

    // Apply task states if available
    const stateMap = new Map<string, TaskState>();
    taskStates?.forEach((s) => stateMap.set(s.id, s));

    const nodes = baseNodes.map((node) => {
      const state = stateMap.get(node.id);
      if (state) {
        return {
          ...node,
          data: { ...node.data, status: state.status },
        };
      }
      return node;
    });

    const edges: Edge[] = [];
    tasks.forEach((task) => {
      task.depends_on?.forEach((dep) => {
        const sourceState = stateMap.get(dep);
        const isAnimated = sourceState?.status === 'running';
        edges.push({
          id: `${dep}-${task.id}`,
          source: dep,
          target: task.id,
          type: 'smoothstep',
          animated: isAnimated,
          markerEnd: { type: MarkerType.ArrowClosed, width: 16, height: 16 },
          style: {
            stroke: sourceState?.status === 'success' ? '#22c55e' :
                    sourceState?.status === 'running' ? '#3b82f6' :
                    sourceState?.status === 'failed' ? '#ef4444' : '#94a3b8',
            strokeWidth: 2,
          },
        });
      });
    });

    return { nodes, edges };
  }, [tasks, taskStates]);

  return (
    <div className={`h-[400px] rounded-lg border border-slate-200 bg-white ${className}`}>
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        fitView
        fitViewOptions={{ padding: 0.2 }}
        nodesDraggable={false}
        nodesConnectable={false}
        elementsSelectable={false}
        panOnDrag
        zoomOnScroll={false}
        preventScrolling={false}
        minZoom={0.3}
        maxZoom={1.5}
      >
        <Background color="#e2e8f0" gap={20} size={1} />
        <Controls
          showInteractive={false}
          className="!border-slate-200 !bg-white !shadow-sm"
        />
      </ReactFlow>
    </div>
  );
};

export default DAGViewer;
