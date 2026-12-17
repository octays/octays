package workbench

import "slices"

var (
	hitDashboardSort     = tree.ID(dashboardHits, "sort")
	hitDashboardPickTab  = tree.ID(dashboardHits, "pick-tab")
	hitDashboardOrderTab = tree.ID(dashboardHits, "order-tab")
)

func (s *State) openDashboardOrder() {
	s.openDashboardEditor(true)
	s.dashboard.editor.page = 1
}

// moveDashboardHost moves the rows ListState.Reorder named before the row at
// to. The editor's selection is the draft order; saving keeps it.
func (s *State) moveDashboardHost(rows []int, to int) {
	e := &s.dashboard.editor
	if len(rows) == 0 || rows[0] < 0 || rows[0] >= len(e.selected) {
		return
	}
	from := rows[0]
	if to > from {
		to--
	}
	to = min(max(to, 0), len(e.selected)-1)
	if from == to {
		return
	}
	host := e.selected[from]
	e.selected = slices.Delete(e.selected, from, from+1)
	e.selected = slices.Insert(e.selected, to, host)
	e.orderMode = hostOrderManual
}
