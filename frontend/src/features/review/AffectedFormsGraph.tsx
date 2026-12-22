import { useNavigate } from 'react-router-dom';
import { Background, Controls, MarkerType, ReactFlow, type Edge, type Node } from '@xyflow/react';
import '@xyflow/react/dist/style.css';
import type { GraphEdge, GraphNode } from '@/api/review';

interface Props {
  nodes: GraphNode[];
  edges: GraphEdge[];
}

export function AffectedFormsGraph({ nodes, edges }: Props) {
  const navigate = useNavigate();

  const rfNodes: Node[] = nodes.map((n, idx) => ({
    id: n.id,
    position: { x: idx * 230 + 20, y: 40 + (idx % 2) * 30 },
    data: {
      label: (
        <div className="text-left">
          <div className="text-xs font-bold">{n.form_label}</div>
          <div className="text-[10px] uppercase opacity-75">{n.status.replace('_', ' ')}</div>
        </div>
      ),
    },
    style: {
      borderRadius: 10,
      padding: '8px 12px',
      minWidth: 165,
      border: n.is_origin ? '2px solid #dc2626' : '2px solid #d97706',
      background: n.is_origin ? '#fef2f2' : '#fffbeb',
      color: '#0f172a',
      cursor: n.prepared_form_id ? 'pointer' : 'default',
    },
  }));

  const rfEdges: Edge[] = edges.map((e) => ({
    id: e.id,
    source: e.source,
    target: e.target,
    animated: true,
    markerEnd: { type: MarkerType.ArrowClosed, color: '#6366f1' },
    style: { stroke: '#6366f1', strokeWidth: 2 },
    label: 'affects',
    labelStyle: { fontSize: 10, fill: '#475569' },
  }));

  if (nodes.length === 0) {
    return <p className="text-xs text-slate-500">No downstream form dependencies recorded for this finding.</p>;
  }

  return (
    <div className="h-56 w-full rounded-lg border border-slate-200 bg-slate-50 overflow-hidden">
      <ReactFlow
        nodes={rfNodes}
        edges={rfEdges}
        fitView
        nodesDraggable={false}
        onNodeClick={(_evt, node) => {
          const match = nodes.find((x) => x.id === node.id);
          if (match?.prepared_form_id) {
            navigate(`/forms/${match.prepared_form_id}`);
          }
        }}
      >
        <Background gap={16} size={1} color="#e2e8f0" />
        <Controls showInteractive={false} />
      </ReactFlow>
    </div>
  );
}
