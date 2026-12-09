package workflow

import "testing"

func TestValidateForPublish(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(d *Definition)
		want   []string
	}{
		{
			name:   "valid lead workflow",
			mutate: func(*Definition) {},
		},
		{
			name: "condition branch may end without a node",
			mutate: func(d *Definition) {
				d.Nodes = d.Nodes[:4]
				d.Edges = d.Edges[:3]
			},
		},
		{
			name: "missing trigger",
			mutate: func(d *Definition) {
				d.Nodes = []Node{newNode("transform_01", NodeDataTransform, literalTransformConfig)}
				d.Edges = nil
			},
			want: []string{"missing_trigger@/nodes"},
		},
		{
			name: "multiple triggers",
			mutate: func(d *Definition) {
				d.Nodes = append(d.Nodes, newNode("trigger_02", NodeTriggerManual, `{}`))
			},
			want: []string{"multiple_triggers@/nodes/5"},
		},
		{
			name: "edge into the trigger also closes a cycle",
			mutate: func(d *Definition) {
				d.Edges = append(d.Edges, newEdge("e5", "http_01", PortNext, "trigger_01"))
			},
			want: []string{"trigger_incoming_edge@/edges/4/target_node_id", "cycle@/edges/4"},
		},
		{
			name: "join is not supported",
			mutate: func(d *Definition) {
				d.Edges = append(d.Edges, newEdge("e5", "transform_01", PortNext, "http_01"))
			},
			want: []string{"join_not_supported@/edges/4/target_node_id"},
		},
		{
			name: "condition port on a non-condition node",
			mutate: func(d *Definition) {
				d.Edges[0].SourcePort = PortTrue
			},
			want: []string{"invalid_port@/edges/0/source_port"},
		},
		{
			name: "next port on a condition node",
			mutate: func(d *Definition) {
				d.Edges[2].SourcePort = PortNext
			},
			want: []string{"invalid_port@/edges/2/source_port"},
		},
		{
			name: "two edges from the same port",
			mutate: func(d *Definition) {
				d.Nodes = append(d.Nodes, newNode("transform_02", NodeDataTransform, literalTransformConfig))
				d.Edges = append(d.Edges, newEdge("e5", "cond_01", PortTrue, "transform_02"))
			},
			want: []string{"duplicate_port_edge@/edges/4/source_port"},
		},
		{
			name: "detached cycle",
			mutate: func(d *Definition) {
				d.Nodes = append(d.Nodes,
					newNode("a", NodeDataTransform, literalTransformConfig),
					newNode("b", NodeDataTransform, literalTransformConfig))
				d.Edges = append(d.Edges, newEdge("e5", "a", PortNext, "b"), newEdge("e6", "b", PortNext, "a"))
			},
			want: []string{"cycle@/edges/5", "unreachable_node@/nodes/5", "unreachable_node@/nodes/6"},
		},
		{
			name: "self loop",
			mutate: func(d *Definition) {
				d.Nodes = append(d.Nodes, newNode("a", NodeDataTransform, literalTransformConfig))
				d.Edges = append(d.Edges, newEdge("e5", "a", PortNext, "a"))
			},
			want: []string{"cycle@/edges/4", "unreachable_node@/nodes/5"},
		},
		{
			name: "unreachable node",
			mutate: func(d *Definition) {
				d.Nodes = append(d.Nodes, newNode("orphan", NodeDataTransform, literalTransformConfig))
			},
			want: []string{"unreachable_node@/nodes/5"},
		},
		{
			name: "reference to a sibling branch inside an operation",
			mutate: func(d *Definition) {
				d.Nodes[4].Config = []byte(`{"fields": {"summary": {"kind": "operation", "name": "to_string", "args": [
					{"kind": "reference", "node_id": "http_01", "path": "/status_code"}]}}}`)
			},
			want: []string{"reference_not_ancestor@/nodes/4/config/fields/summary/args/0/node_id"},
		},
		{
			name: "http body references a sibling branch",
			mutate: func(d *Definition) {
				d.Nodes[3].Config = []byte(`{"method": "POST", "url": "https://crm.example.com/leads",
					"body": {"kind": "reference", "node_id": "transform_01", "path": ""}}`)
			},
			want: []string{"reference_not_ancestor@/nodes/3/config/body/node_id"},
		},
		{
			name: "reference to a descendant",
			mutate: func(d *Definition) {
				d.Nodes[1].Config = []byte(`{"input": {"kind": "reference", "node_id": "cond_01", "path": "/matched"},
					"categories": ["sales", "support"]}`)
			},
			want: []string{"reference_not_ancestor@/nodes/1/config/input/node_id"},
		},
		{
			name: "reference to itself",
			mutate: func(d *Definition) {
				d.Nodes[2].Config = []byte(`{"left": {"kind": "reference", "node_id": "cond_01", "path": ""},
					"operator": "exists"}`)
			},
			want: []string{"reference_not_ancestor@/nodes/2/config/left/node_id"},
		},
		{
			name: "reference to a node that does not exist",
			mutate: func(d *Definition) {
				d.Nodes[2].Config = []byte(`{"left": {"kind": "reference", "node_id": "ghost", "path": ""},
					"operator": "exists"}`)
			},
			want: []string{"unknown_reference_node@/nodes/2/config/left/node_id"},
		},
		{
			name: "references are not checked when the graph is invalid",
			mutate: func(d *Definition) {
				d.Nodes = append(d.Nodes, newNode("orphan", NodeDataTransform,
					`{"fields": {"x": {"kind": "reference", "node_id": "ghost", "path": ""}}}`))
			},
			want: []string{"unreachable_node@/nodes/5"},
		},
		{
			name: "config problems carry the node path",
			mutate: func(d *Definition) {
				d.Nodes[3].Config = []byte(`{"method": "FETCH", "url": "https://crm.example.com/leads"}`)
			},
			want: []string{"invalid_value@/nodes/3/config/method"},
		},
		{
			name: "structural problems short-circuit graph rules",
			mutate: func(d *Definition) {
				d.Nodes[4].Type = "code.javascript"
			},
			want: []string{"unknown_node_type@/nodes/4/type"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := leadDefinition(t)
			tt.mutate(&d)
			assertKeys(t, d.validateForPublish(DefaultLimits()), tt.want)
		})
	}
}
