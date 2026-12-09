package workflow

import (
	"fmt"
	"slices"
)

// validateForPublish aplica todas las reglas que una versión debe cumplir para
// poder ejecutarse (spec §3.1): estructura, forma del grafo, config de cada
// nodo y ancestría de las referencias.
func (d Definition) validateForPublish(l Limits) problems {
	if ps := d.validateStructure(l); len(ps) > 0 {
		// Sin estructura válida (IDs duplicados, tipos desconocidos) las
		// reglas del grafo darían errores en cascada sin sentido.
		return ps
	}

	g := newGraph(d)
	var ps problems
	ps = append(ps, g.triggerProblems()...)
	ps = append(ps, g.edgeProblems()...)
	ps = append(ps, g.cycleProblems()...)
	ps = append(ps, g.reachabilityProblems()...)
	graphValid := len(ps) == 0

	refs, configProblems := g.configs(l)
	ps = append(ps, configProblems...)
	// La ancestría solo tiene sentido sobre un árbol válido: con ciclos o joins
	// "ancestro" no está bien definido.
	if graphValid {
		ps = append(ps, g.referenceProblems(refs)...)
	}
	return ps
}

// graph indexa una definición ya validada estructuralmente.
type graph struct {
	def       Definition
	nodeIndex map[string]int   // node id -> posición en def.Nodes
	outgoing  map[string][]int // node id -> posiciones de sus edges salientes
	triggers  []int            // posiciones de los nodos trigger
}

func newGraph(d Definition) graph {
	g := graph{
		def:       d,
		nodeIndex: make(map[string]int, len(d.Nodes)),
		outgoing:  make(map[string][]int, len(d.Nodes)),
	}
	for i, n := range d.Nodes {
		g.nodeIndex[n.ID] = i
		if nodeSpecs[n.Type].trigger {
			g.triggers = append(g.triggers, i)
		}
	}
	for i, e := range d.Edges {
		g.outgoing[e.SourceNodeID] = append(g.outgoing[e.SourceNodeID], i)
	}
	return g
}

// triggerProblems exige exactamente un nodo trigger.
func (g graph) triggerProblems() []Problem {
	var ps problems
	if len(g.triggers) == 0 {
		ps.add(CodeMissingTrigger, "/nodes", "exactly one trigger node is required")
	}
	for _, i := range g.triggers[min(1, len(g.triggers)):] {
		ps.add(CodeMultipleTriggers, nodePath(i), "only one trigger node is allowed")
	}
	return ps
}

// edgeProblems revisa puertos válidos, un solo edge por puerto, que el
// trigger no tenga entradas y que ningún nodo tenga más de una (sin joins).
func (g graph) edgeProblems() []Problem {
	type portKey struct {
		node string
		port Port
	}
	var ps problems
	usedPorts := make(map[portKey]bool)
	incoming := make(map[string]int)
	for i, e := range g.def.Edges {
		path := edgePath(i)
		source := g.def.Nodes[g.nodeIndex[e.SourceNodeID]]
		key := portKey{node: e.SourceNodeID, port: e.SourcePort}
		switch {
		case !slices.Contains(nodeSpecs[source.Type].ports, e.SourcePort):
			ps.add(CodeInvalidPort, path+"/source_port", "node type %s has no output port %q", source.Type, e.SourcePort)
		case usedPorts[key]:
			ps.add(CodeDuplicatePortEdge, path+"/source_port", "port %q of node %q already has an outgoing edge", e.SourcePort, e.SourceNodeID)
		}
		usedPorts[key] = true

		if target := g.def.Nodes[g.nodeIndex[e.TargetNodeID]]; nodeSpecs[target.Type].trigger {
			ps.add(CodeTriggerIncomingEdge, path+"/target_node_id", "trigger node %q cannot have incoming edges", e.TargetNodeID)
			continue
		}
		incoming[e.TargetNodeID]++
		if incoming[e.TargetNodeID] > 1 {
			ps.add(CodeJoinNotSupported, path+"/target_node_id", "node %q already has an incoming edge; joins are not supported", e.TargetNodeID)
		}
	}
	return ps
}

// cycleProblems detecta ciclos con DFS de tres estados: encontrar un edge hacia
// un nodo que todavía está en la pila de recursión significa que ese edge
// cierra un ciclo. Se reporta en el edge que lo cierra.
func (g graph) cycleProblems() []Problem {
	const (
		unvisited = iota
		inStack
		done
	)
	var ps problems
	state := make(map[string]int, len(g.def.Nodes))
	var visit func(id string)
	visit = func(id string) {
		state[id] = inStack
		for _, ei := range g.outgoing[id] {
			target := g.def.Edges[ei].TargetNodeID
			switch state[target] {
			case inStack:
				ps.add(CodeCycle, edgePath(ei), "edge closes a cycle; workflows must be acyclic")
			case unvisited:
				visit(target)
			}
		}
		state[id] = done
	}
	for _, n := range g.def.Nodes {
		if state[n.ID] == unvisited {
			visit(n.ID)
		}
	}
	return ps
}

// reachabilityProblems exige que todo nodo sea alcanzable desde el trigger.
// Solo corre con exactamente un trigger: sin raíz única no hay desde dónde medir.
func (g graph) reachabilityProblems() []Problem {
	if len(g.triggers) != 1 {
		return nil
	}
	root := g.def.Nodes[g.triggers[0]].ID

	reached := map[string]bool{root: true}
	queue := []string{root}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, ei := range g.outgoing[id] {
			if target := g.def.Edges[ei].TargetNodeID; !reached[target] {
				reached[target] = true
				queue = append(queue, target)
			}
		}
	}

	var ps problems
	for i, n := range g.def.Nodes {
		if !reached[n.ID] {
			ps.add(CodeUnreachableNode, nodePath(i), "node %q is not reachable from the trigger", n.ID)
		}
	}
	return ps
}

// configs valida la config de cada nodo contra el registry. Devuelve las
// expresiones de los nodos con config válida, indexadas por posición del nodo.
func (g graph) configs(l Limits) (map[int][]locatedExpression, []Problem) {
	refs := make(map[int][]locatedExpression, len(g.def.Nodes))
	var ps problems
	for i, n := range g.def.Nodes {
		exprs, configProblems := nodeSpecs[n.Type].parseConfig(n.Config, l)
		if len(configProblems) > 0 {
			prefix := nodePath(i) + "/config"
			for _, p := range configProblems {
				p.Path = prefix + p.Path
				ps = append(ps, p)
			}
			continue
		}
		refs[i] = exprs
	}
	return refs, ps
}

// referenceProblems verifica que cada referencia apunte a un ancestro del nodo
// en el camino desde el trigger: solo esos nodos tienen salida garantizada
// cuando el nodo se ejecuta. Requiere un grafo válido (árbol con raíz única).
func (g graph) referenceProblems(refs map[int][]locatedExpression) []Problem {
	parent := make(map[string]string, len(g.def.Edges))
	for _, e := range g.def.Edges {
		parent[e.TargetNodeID] = e.SourceNodeID
	}

	var ps problems
	for i, n := range g.def.Nodes {
		if len(refs[i]) == 0 {
			continue
		}
		ancestors := make(map[string]bool)
		for id, ok := parent[n.ID]; ok; id, ok = parent[id] {
			ancestors[id] = true
		}

		var found []locatedExpression
		for _, le := range refs[i] {
			le.expr.collectReferences(fmt.Sprintf("%s/config%s", nodePath(i), le.path), &found)
		}
		for _, r := range found {
			path := r.path + "/node_id"
			switch _, exists := g.nodeIndex[r.expr.NodeID]; {
			case !exists:
				ps.add(CodeUnknownReferenceNode, path, "referenced node %q does not exist", r.expr.NodeID)
			case !ancestors[r.expr.NodeID]:
				ps.add(CodeReferenceNotAncestor, path, "node %q is not an ancestor of %q on its path from the trigger", r.expr.NodeID, n.ID)
			}
		}
	}
	return ps
}
