package agenttask

import "slices"

// Overlaps between live tasks: two tasks of one repository that changed the
// same file will probably conflict when the second is merged. This is a file
// level hint computed from path lists; it knows nothing about the lines.

// TaskPaths is the files one task changed. Group is the task's compare group
// ("" for a task on its own).
type TaskPaths struct {
	ID    string
	Group string
	Paths []string
}

// Overlap is the files one task shares with one other task.
type Overlap struct {
	// Task is the other task's id.
	Task string `json:"task"`
	// Files are the shared files, sorted, at most the limit given; More
	// counts the ones left out.
	Files []string `json:"files"`
	More  int      `json:"more"`
}

// TaskOverlaps lists the tasks one task shares files with, in the order of
// the input.
type TaskOverlaps struct {
	Task string    `json:"task"`
	With []Overlap `json:"with"`
}

// Overlaps finds, for each task, the other tasks that changed some of the
// same files. Only tasks with an overlap are returned, in input order, each
// with its partners in input order. Tasks of one group were given the same
// description, so they overlap by design: such pairs are left out. At most
// maxFiles shared files are listed per pair.
func Overlaps(tasks []TaskPaths, maxFiles int) []TaskOverlaps {
	sets := make([]map[string]bool, len(tasks))
	for i, t := range tasks {
		sets[i] = make(map[string]bool, len(t.Paths))
		for _, p := range t.Paths {
			sets[i][p] = true
		}
	}
	out := []TaskOverlaps{}
	for i, t := range tasks {
		var with []Overlap
		for j, o := range tasks {
			if i == j || t.ID == o.ID || (t.Group != "" && t.Group == o.Group) {
				continue
			}
			var shared []string
			for p := range sets[i] {
				if sets[j][p] {
					shared = append(shared, p)
				}
			}
			if len(shared) == 0 {
				continue
			}
			slices.Sort(shared)
			ov := Overlap{Task: o.ID, Files: shared}
			if len(shared) > maxFiles {
				ov.Files, ov.More = shared[:maxFiles], len(shared)-maxFiles
			}
			with = append(with, ov)
		}
		if len(with) > 0 {
			out = append(out, TaskOverlaps{Task: t.ID, With: with})
		}
	}
	return out
}
