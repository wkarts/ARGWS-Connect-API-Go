package main

import "testing"

func TestMigrationArguments(t *testing.T) {
	for _, args := range [][]string{{"--migrate-node", "--apply"}, {"--migrate-node", "--allow-partial"}, {"--migrate-node", "--bogus"}, {"--migrate-node", "--apply", "a", "--apply", "b"}} {
		if handled, e := nodeMigrationCommand(args); !handled || e == nil {
			t.Fatal("invalid migration arguments accepted")
		}
	}
	if handled, _ := nodeMigrationCommand([]string{"--service"}); handled {
		t.Fatal("other platform command intercepted")
	}
}
func TestExclusiveDataDirectory(t *testing.T) {
	dir := t.TempDir()
	release, e := acquireDataDirectory(dir)
	if e != nil {
		t.Fatal(e)
	}
	if another, e := acquireDataDirectory(dir); e == nil {
		another()
		release()
		t.Fatal("second writer admitted")
	}
	release()
	another, e := acquireDataDirectory(dir)
	if e != nil {
		t.Fatal("lock did not release")
	}
	another()
}
