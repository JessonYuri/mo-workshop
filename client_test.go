package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChanges(t *testing.T) {
	before := []fileRecord{
		{P: "rulesmo.ini", H: strptr("aaa")},
		{P: "INI/BattleClient.ini", H: strptr("bbb")},
		{P: "old.map", H: strptr("ccc")},
	}
	after := []fileRecord{
		{P: "rulesmo.ini", H: strptr("aaa")},
		{P: "INI/BattleClient.ini", H: strptr("zzz")},
		{P: "new.map", H: strptr("ddd")},
	}
	got := changes(before, after)
	if len(got) != 3 {
		t.Fatalf("expected 3 changes, got %d: %+v", len(got), got)
	}
	byPath := map[string]deltaRecord{}
	for _, r := range got {
		byPath[r.P] = r
	}
	if v := byPath["INI/BattleClient.ini"]; !same(v.Old, strptr("bbb")) || !same(v.H, strptr("zzz")) {
		t.Errorf("update mismatch: %+v", v)
	}
	if v := byPath["new.map"]; v.Old != nil || !same(v.H, strptr("ddd")) {
		t.Errorf("add mismatch: %+v", v)
	}
	if v := byPath["old.map"]; !same(v.Old, strptr("ccc")) || v.H != nil {
		t.Errorf("delete mismatch: %+v", v)
	}
}

func TestManifestIDStable(t *testing.T) {
	m := &manifestData{
		Commit: "0123456789abcdef0123456789abcdef01234567",
		Files:  []fileRecord{{P: "rulesmo.ini", H: strptr("abc")}},
		Base:   []fileRecord{{P: "gamemd.exe", H: strptr("def")}},
	}
	a, b := manifestID(m), manifestID(m)
	if a != b || len(a) != 64 {
		t.Fatalf("unstable manifest id: %q %q", a, b)
	}
}

func TestScanGame(t *testing.T) {
	root := t.TempDir()
	write := func(rel, data string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("gamemd.exe", "game")
	write("rulesmo.ini", "[S]\r\nX=1\r\n")
	write("INI/BattleClient.ini", "[S]\r\nY=2\r\n")
	write("MapsMO/Standard/a.map", "map")

	got, err := scanGame(root, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 3 {
		t.Fatalf("expected 3 shared files, got %d: %+v", len(got.Files), got.Files)
	}
	if len(got.Base) != 1 || got.Base[0].P != "gamemd.exe" {
		t.Fatalf("base mismatch: %+v", got.Base)
	}
	for _, f := range got.Files {
		if f.H == nil || len(*f.H) != 64 {
			t.Errorf("bad hash for %s: %v", f.P, f.H)
		}
	}
}

func TestCsLocalRejectsTraversal(t *testing.T) {
	csRoot = t.TempDir()
	if _, err := csLocal("../secret.txt"); err == nil {
		t.Error("traversal accepted")
	}
	got, err := csLocal("INI/BattleClient.ini")
	if err != nil || got != filepath.Join(csRoot, "INI", "BattleClient.ini") {
		t.Fatalf("valid path rejected: %q %v", got, err)
	}
}
