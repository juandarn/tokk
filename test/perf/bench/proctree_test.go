package bench

import (
	"reflect"
	"testing"
)

const psSample = `  PID  PPID   RSS
    1     0  1000
  100     1  2000
  200   100  3000
  201   100  4000
  300   200  5000
  999     1  7777
`

func TestParsePS(t *testing.T) {
	procs, err := ParsePS(psSample)
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 6 {
		t.Fatalf("parsed %d procs, want 6: %+v", len(procs), procs)
	}
	if procs[2] != (Proc{PID: 200, PPID: 100, RSSKB: 3000}) {
		t.Fatalf("procs[2] = %+v", procs[2])
	}
}

func TestParsePSRejectsGarbage(t *testing.T) {
	if _, err := ParsePS("1 2 notanumber\n"); err == nil {
		t.Fatal("want error for a non-numeric RSS")
	}
}

func TestDescendants(t *testing.T) {
	procs, _ := ParsePS(psSample)
	got := Descendants(procs, 100)
	want := []int{200, 201, 300}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Descendants(100) = %v, want %v", got, want)
	}
	if got := Descendants(procs, 300); len(got) != 0 {
		t.Fatalf("leaf has descendants: %v", got)
	}
}

func TestTreeRSS(t *testing.T) {
	procs, _ := ParsePS(psSample)
	got := TreeRSS(procs, 100)
	want := TreeMem{RootKB: 2000, ChildrenKB: 12000, Children: 3}
	if got != want {
		t.Fatalf("TreeRSS(100) = %+v, want %+v", got, want)
	}
	if got.TotalKB() != 14000 {
		t.Fatalf("TotalKB = %d", got.TotalKB())
	}
	if gone := TreeRSS(procs, 4242); gone != (TreeMem{}) {
		t.Fatalf("missing root = %+v, want zero", gone)
	}
}

func TestDescendantsSurvivesCycle(t *testing.T) {
	procs := []Proc{{PID: 1, PPID: 2, RSSKB: 1}, {PID: 2, PPID: 1, RSSKB: 1}}
	if got := Descendants(procs, 1); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("Descendants with cycle = %v", got)
	}
}
