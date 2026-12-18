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

func TestParseOnlinePlayers(t *testing.T) {
	raw := "0. id=171, Alice, pos=(-12.3, 62.5, 45.6), rot=(0, 90, 0), remote=True, health=98, deaths=1, zombies=12, level=5, pltfmid=EOS_00000000000000000000000000000001, ip=192.0.2.10, ping=24\r\n" +
		"Total of 1 in the game\r\n"
	list, err := ParseOnlinePlayers(raw)
	if err != nil || len(list) != 1 {
		t.Fatalf("unexpected result: list=%+v err=%v", list, err)
	}
	p := list[0]
	if p.ID != "171" || p.Name != "Alice" || p.Health != 98 || p.Level != 5 || p.Ping != 24 || p.Pos != "-12.3, 62.5, 45.6" {
		t.Fatalf("unexpected player fields: %+v", p)
	}
	if _, err := ParseOnlinePlayers("broken output"); err == nil {
		t.Fatal("expected error on invalid lpi output")
	}
}
