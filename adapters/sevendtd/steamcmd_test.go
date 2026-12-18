package sevendtd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

func TestSteamCMDArgsAndServerConfigUpdate(t *testing.T) {
	args := SteamCMDInstallArgs(`D:\servers\7dtd`, "public")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "+login anonymous") || !strings.Contains(joined, "+app_update 294420 validate +quit") {
		t.Fatalf("unexpected args: %v", args)
	}

	xmlPath := filepath.Join(t.TempDir(), "serverconfig.xml")
	orig := `<ServerSettings>
  <!-- keep this comment -->
  <property name="ServerPort" value="26900"/>
  <property name="TelnetEnabled" value="false"/>
  <property name="TelnetPort" value="8081"/>
  <!-- <property name="UserDataFolder" value="saves"/> -->
  <property name="GameWorld" value="Navezgane"/>
  <property name="GameName" value="OldGame"/>
</ServerSettings>
`
	_ = os.WriteFile(xmlPath, []byte(orig), 0o640)

	inst := &config.Instance{
		ID:        "7dtd-2",
		Game:      "7dtd",
		GameWorld: "Redeker City",
		GameName:  "MyRWG08",
		Ports:     config.PortsConfig{GameTCP: 26905, TelnetTCP: 8082},
	}
	if err := ApplyServerConfig(xmlPath, inst, "/var/lib/realmdeck/instances/7dtd-2/saves"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(xmlPath)
	s := string(got)
	for _, want := range []string{
		"keep this comment",
		`name="ServerPort" value="26905"`,
		`name="TelnetEnabled" value="true"`,
		`name="TelnetPort" value="8082"`,
		`name="UserDataFolder" value="/var/lib/realmdeck/instances/7dtd-2/saves"`,
		`name="GameWorld" value="Redeker City"`,
		`name="GameName" value="MyRWG08"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in updated xml:\n%s", want, s)
		}
	}
	if strings.Contains(s, `<!-- <property name="UserDataFolder"`) {
		t.Errorf("UserDataFolder stayed commented out:\n%s", s)
	}
}
