package sevendtd

import "testing"

func TestParsePlayerCount(t *testing.T) {
	n, err := ParsePlayerCount("Total of 0 in the game\r\n")
	if err != nil || n != 0 {
		t.Fatalf("got (%d, %v), want (0, nil)", n, err)
	}
	n, err = ParsePlayerCount("0. id=171, PlayerA, pos=(1,2,3)\nTotal of 2 in the game\n")
	if err != nil || n != 2 {
		t.Fatalf("got (%d, %v), want (2, nil)", n, err)
	}
	if _, err := ParsePlayerCount("unexpected response"); err == nil {
		t.Fatal("expected error on unrecognized lpi output")
	}
}
