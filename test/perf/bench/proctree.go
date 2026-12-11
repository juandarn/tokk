package bench

import (
	"fmt"
	"strconv"
	"strings"
)

// Proc is one row of `ps -axo pid=,ppid=,rss=`.
type Proc struct {
	PID   int
	PPID  int
	RSSKB int
}

// TreeMem is the resident memory of a process and of all its descendants.
type TreeMem struct {
	RootKB     int `json:"root_kb"`
	ChildrenKB int `json:"children_kb"`
	Children   int `json:"children"`
}

// TotalKB is root plus descendants.
func (t TreeMem) TotalKB() int { return t.RootKB + t.ChildrenKB }

// ParsePS parses ps output with pid, ppid and rss (KB) columns. Lines that
// start with a non-digit (a header) are skipped; a malformed numeric row is an
// error.
func ParsePS(out string) ([]Proc, error) {
	var procs []Proc
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0][0] < '0' || f[0][0] > '9' {
			continue
		}
		if len(f) != 3 {
			return nil, fmt.Errorf("ps line %q: want 3 fields", line)
		}
		var n [3]int
		for i, s := range f {
			v, err := strconv.Atoi(s)
			if err != nil {
				return nil, fmt.Errorf("ps line %q: %w", line, err)
			}
			n[i] = v
		}
		procs = append(procs, Proc{PID: n[0], PPID: n[1], RSSKB: n[2]})
	}
	return procs, nil
}

// Descendants returns every descendant PID of root in breadth-first order,
// excluding root itself. Cycles in malformed input are cut.
func Descendants(procs []Proc, root int) []int {
	kids := map[int][]int{}
	for _, p := range procs {
		kids[p.PPID] = append(kids[p.PPID], p.PID)
	}
	seen := map[int]bool{root: true}
	var out []int
	queue := []int{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, k := range kids[cur] {
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, k)
			queue = append(queue, k)
		}
	}
	return out
}

// TreeRSS sums the RSS of root and its descendants. A root that is not in
// procs yields the zero value.
func TreeRSS(procs []Proc, root int) TreeMem {
	rss := map[int]int{}
	found := false
	for _, p := range procs {
		rss[p.PID] = p.RSSKB
		if p.PID == root {
			found = true
		}
	}
	if !found {
		return TreeMem{}
	}
	t := TreeMem{RootKB: rss[root]}
	for _, pid := range Descendants(procs, root) {
		t.ChildrenKB += rss[pid]
		t.Children++
	}
	return t
}
