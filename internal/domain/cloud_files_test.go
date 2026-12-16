package domain

import "testing"

func TestReservedUsernameSetAlwaysHoldsCloudFilesChannel(t *testing.T) {
	var empty ReservedUsernameSet
	for _, name := range []string{"tdhbcfiles", "@TDHBCFILES", " tdhbcFiles "} {
		if !empty.Contains(name) {
			t.Fatalf("%q is not reserved", name)
		}
	}
	if empty.Contains("tdhbcfiles2") {
		t.Fatal("tdhbcfiles2 is reserved")
	}
}
