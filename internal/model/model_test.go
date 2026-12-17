package model

import (
	"reflect"
	"testing"
)

// OZ-001
func TestOZ001_Str(t *testing.T) {
	p := Str("x")
	if p == nil || *p != "x" {
		t.Fatal("Str failed")
	}
	if e := Str(""); e == nil || *e != "" {
		t.Fatal("Str empty must be non-nil")
	}
}

// OZ-001
func TestOZ001_TouchedPathsSortedUnique(t *testing.T) {
	s := Session{Steps: []Step{
		{Index: 1, Op: OpWrite, Changes: []FileChange{{Path: "b.go"}, {Path: "a.go"}}},
		{Index: 2, Op: OpOpaque, Command: "ls"},
		{Index: 3, Op: OpEdit, Changes: []FileChange{{Path: "b.go"}, {Path: "c/d.go"}}},
	}}
	want := []string{"a.go", "b.go", "c/d.go"}
	if got := s.TouchedPaths(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := (Session{}).TouchedPaths(); len(got) != 0 {
		t.Fatalf("empty session: %v", got)
	}
}

// OZ-001
func TestOZ001_IsOpaque(t *testing.T) {
	if !(Step{Op: OpOpaque}).IsOpaque() {
		t.Fatal("opaque expected")
	}
	for _, op := range []Op{OpWrite, OpEdit, OpDelete} {
		if (Step{Op: op}).IsOpaque() {
			t.Fatalf("%s must not be opaque", op)
		}
	}
}

// OZ-001
func TestOZ001_FileChangeDeleted(t *testing.T) {
	c := FileChange{Path: "a.go", Deleted: true}
	if !c.Deleted || c.After != nil {
		t.Fatal("Deleted must be settable with After nil")
	}
}

// OZ-001
func TestOZ001_DriftFields(t *testing.T) {
	d := Drift{Step: 2, Path: "a", Reason: "r"}
	if d.Step != 2 || d.Path != "a" || d.Reason != "r" {
		t.Fatal("drift fields")
	}
}
