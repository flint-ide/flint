package database

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"flint/nativeui/database/db"
)

// Helpers of the EXPLAIN view (features/database/lib/explainTree.ts).

// PlanRow is a node in display order; Path is its child indices ("0.1.0").
type PlanRow struct {
	Node        *db.PlanNode
	Path        string
	Depth       int
	HasChildren bool
}

// VisiblePlanRows lists the nodes, skipping descendants of collapsed paths.
func VisiblePlanRows(root *db.PlanNode, collapsed map[string]bool) []PlanRow {
	var out []PlanRow
	var walk func(n *db.PlanNode, path string, depth int)
	walk = func(n *db.PlanNode, path string, depth int) {
		out = append(out, PlanRow{n, path, depth, len(n.Children) > 0})
		if collapsed[path] {
			return
		}
		for i := range n.Children {
			walk(&n.Children[i], path+"."+strconv.Itoa(i), depth+1)
		}
	}
	walk(root, "0", 0)
	return out
}

// ParentPaths are the paths of nodes with children ("Collapse all").
func ParentPaths(root *db.PlanNode) []string {
	var out []string
	for _, r := range VisiblePlanRows(root, nil) {
		if r.HasChildren {
			out = append(out, r.Path)
		}
	}
	return out
}

// timeMetric: ANALYZE plans are measured by self time, estimates by cost.
func timeMetric(root *db.PlanNode) bool { return root.Analyzed }

func selfOf(n *db.PlanNode, byTime bool) float64 {
	if byTime {
		return max(0, n.SelfMs)
	}
	return max(0, n.SelfCost)
}

// PlanTotal sums every node's self value.
func PlanTotal(n *db.PlanNode, byTime bool) float64 {
	t := selfOf(n, byTime)
	for i := range n.Children {
		t += PlanTotal(&n.Children[i], byTime)
	}
	return t
}

// ShareOf is a node's share of the total (0…1).
func ShareOf(n *db.PlanNode, total float64, byTime bool) float64 {
	if total <= 0 {
		return 0
	}
	return min(1, selfOf(n, byTime)/total)
}

// NodeLabel is "Index Scan using users_pkey on public.users u".
func NodeLabel(n *db.PlanNode) string {
	parts := []string{n.NodeType}
	if n.JoinType != "" && n.JoinType != "Inner" && !strings.Contains(n.NodeType, n.JoinType) {
		parts = append(parts, "("+n.JoinType+")")
	}
	if n.Index != "" {
		parts = append(parts, "using "+n.Index)
	}
	if n.Relation != "" {
		parts = append(parts, "on "+n.Relation)
		bare := n.Relation[strings.LastIndex(n.Relation, ".")+1:]
		if n.Alias != "" && n.Alias != bare {
			parts = append(parts, n.Alias)
		}
	}
	return strings.Join(parts, " ")
}

func trim1(n float64) string { return strings.TrimSuffix(fmt.Sprintf("%.1f", n), ".0") }

// CompactCount: 12 → "12", 12345 → "12.3k", 4.2e6 → "4.2M".
func CompactCount(n float64) string {
	a := math.Abs(n)
	switch {
	case a >= 1e9:
		return trim1(n/1e9) + "G"
	case a >= 1e6:
		return trim1(n/1e6) + "M"
	case a >= 1e4:
		return trim1(n/1e3) + "k"
	}
	if n == math.Trunc(n) {
		return strconv.FormatFloat(n, 'f', 0, 64)
	}
	return trim1(n)
}

// FormatMs: 0.012 ms, 4.5 ms, 1.24 s.
func FormatMs(ms float64) string {
	switch {
	case ms >= 1000:
		return fmt.Sprintf("%.2f s", ms/1000)
	case ms >= 10:
		return fmt.Sprintf("%.1f ms", ms)
	case ms >= 1:
		return fmt.Sprintf("%.2f ms", ms)
	}
	return fmt.Sprintf("%.3f ms", ms)
}

// TextParents says which text plan lines have nested lines.
func TextParents(lines []db.ExplainLine) []bool {
	out := make([]bool, len(lines))
	for i := range lines {
		out[i] = i+1 < len(lines) && lines[i+1].Depth > lines[i].Depth
	}
	return out
}

// VisibleTextLines are the text plan lines shown under the collapsed ones.
func VisibleTextLines(lines []db.ExplainLine, collapsed map[int]bool) []int {
	var out []int
	hide := -1
	for i, l := range lines {
		if hide >= 0 && l.Depth > hide {
			continue
		}
		hide = -1
		out = append(out, i)
		if collapsed[i] {
			hide = l.Depth
		}
	}
	return out
}

// explainTitle and explainFacts are ExplainView.tsx's summary line.
func explainFacts(r *db.ExplainResult) string {
	title := "EXPLAIN"
	switch {
	case r.Driver == db.ClickHouse && r.Analyze:
		title = "EXPLAIN PIPELINE"
	case r.Driver == db.ClickHouse:
		title = "EXPLAIN PLAN"
	case r.Analyze:
		title = "EXPLAIN ANALYZE"
	}
	facts := []string{title}
	if r.Plan != nil && r.Analyze {
		facts = append(facts, "planning "+FormatMs(r.PlanningMs), "execution "+FormatMs(r.ExecutionMs))
	}
	if r.Plan != nil && !r.Analyze {
		facts = append(facts, fmt.Sprintf("cost %.2f", r.Plan.TotalCost))
	}
	if r.Warnings > 0 {
		facts = append(facts, plural(r.Warnings, "warning"))
	}
	if r.RolledBack {
		facts = append(facts, "rolled back")
	}
	return strings.Join(facts, " · ")
}

// planDetails are PlanDetails' lines: key and value.
func planDetails(n *db.PlanNode) [][2]string {
	var items [][2]string
	if n.Filter != "" {
		items = append(items, [2]string{"Filter", n.Filter})
	}
	if n.RowsRemovedByFilter != 0 {
		items = append(items, [2]string{"Rows Removed by Filter", CompactCount(n.RowsRemovedByFilter)})
	}
	for _, d := range n.Details {
		items = append(items, [2]string{d.Key, d.Value})
	}
	g := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	if n.Analyzed {
		items = append(items, [2]string{"Actual", fmt.Sprintf("rows %s × %s loops, %s..%s per loop", g(n.ActualRows), g(n.ActualLoops), FormatMs(n.ActualStartupMs), FormatMs(n.ActualTotalMs))})
	}
	items = append(items, [2]string{"Estimate", fmt.Sprintf("rows %s, width %d, cost %.2f..%.2f", g(n.PlanRows), n.PlanWidth, n.StartupCost, n.TotalCost)})
	if b := n.Buffers; b != nil {
		parts := []string{fmt.Sprintf("shared hit %d read %d", b.SharedHit, b.SharedRead)}
		if b.SharedDirtied != 0 || b.SharedWritten != 0 {
			parts = append(parts, fmt.Sprintf("dirtied %d written %d", b.SharedDirtied, b.SharedWritten))
		}
		if b.LocalHit != 0 || b.LocalRead != 0 {
			parts = append(parts, fmt.Sprintf("local hit %d read %d", b.LocalHit, b.LocalRead))
		}
		if b.TempRead != 0 || b.TempWritten != 0 {
			parts = append(parts, fmt.Sprintf("temp read %d written %d", b.TempRead, b.TempWritten))
		}
		items = append(items, [2]string{"Buffers", strings.Join(parts, ", ")})
	}
	return items
}

// plural is "1 change", "3 changes".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
