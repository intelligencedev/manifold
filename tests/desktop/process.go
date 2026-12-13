package desktop

import "slices"

// descendants lists every process below pid. The app's children must be
// listed before it exits, because the system reparents orphans.
func descendants(pid int) []process {
	rows := processTable()
	var found []process
	parents := []int{pid}
	for len(parents) > 0 {
		parent := parents[0]
		parents = parents[1:]
		for _, row := range rows {
			if row.parent == parent && row.PID != parent && !slices.Contains(found, row.process) {
				found = append(found, row.process)
				parents = append(parents, row.PID)
			}
		}
	}
	return found
}

// alive compares the name as well because process IDs are reused.
func (p process) alive() bool {
	return slices.ContainsFunc(processTable(), func(row processRow) bool { return row.process == p })
}
