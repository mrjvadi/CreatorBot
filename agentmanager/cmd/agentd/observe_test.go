package main

import "testing"

func TestTheDiskOfADirectoryIsReadAndAMissingOneIsUnknown(t *testing.T) {
	d := diskOf(t.TempDir())
	if d.TotalMB <= 0 || d.FreeMB < 0 || d.FreeMB > d.TotalMB {
		t.Fatalf("%+v", d)
	}
	if got := diskOf("/no/such/directory"); got.TotalMB != 0 {
		t.Fatalf("%+v", got)
	}
}
