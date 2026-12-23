package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExistingV456Units(t *testing.T) {
	if stateRoot != "/etc/revlink-v42" {
		t.Fatal(stateRoot)
	}
	root := t.TempDir()
	for _, n := range []string{"revlink-v42-bridge-41300cd42458", "revlink-v42-portal-0123456789ab", "revlink-edge-portal-123123123123"} {
		p := filepath.Join(root, n)
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(p, "meta.json"), []byte(`{"Name":"`+n+`","Transport":"game","Entry":true}`), 0600); e != nil {
			t.Fatal(e)
		}
	}
	items, e := recordsFrom(root)
	if e != nil || len(items) != 2 || items[0].Name != "revlink-v42-bridge-41300cd42458" || items[1].Name != "revlink-v42-portal-0123456789ab" {
		t.Fatal(items, e)
	}
}
