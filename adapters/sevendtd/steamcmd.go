package sevendtd

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

const AppID = "294420"

// SteamCMDInstallArgs builds the anonymous SteamCMD command-line arguments for 7dtd dedicated server.
func SteamCMDInstallArgs(installDir, branch string) []string {
	args := []string{
		"+force_install_dir", installDir,
		"+login", "anonymous",
		"+app_info_update", "1",
		"+app_update", AppID,
	}
	if branch != "" && branch != "public" {
		args = append(args, "-beta", branch)
	}
	return append(args, "validate", "+quit")
}

// ApplyServerConfig updates key properties inside serverconfig.xml while preserving comments and formatting.
func ApplyServerConfig(xmlPath string, inst *config.Instance, saveDirAbs string) error {
	raw, err := os.ReadFile(xmlPath)
	if err != nil {
		return fmt.Errorf("read serverconfig %s: %w", xmlPath, err)
	}
	text := string(raw)
	updates := map[string]string{
		"ServerPort":    strconv.Itoa(inst.Ports.GameTCP),
		"TelnetEnabled": strconv.FormatBool(inst.Ports.TelnetTCP > 0),
		"TelnetPort":    strconv.Itoa(inst.Ports.TelnetTCP),
	}
	if inst.GameWorld != "" {
		updates["GameWorld"] = inst.GameWorld
	}
	if inst.GameName != "" {
		updates["GameName"] = inst.GameName
	}
	if saveDirAbs != "" {
		updates["UserDataFolder"] = saveDirAbs
	}
	for k, v := range updates {
		text = setXMLProperty(text, k, v)
	}
	return writeFileAtomic(xmlPath, []byte(text))
}

func setXMLProperty(text, name, value string) string {
	// Match both active and commented-out <property name="Key" value="..."/> lines.
	re := regexp.MustCompile(`(?m)(?:<!--\s*)?<property\s+name="` + regexp.QuoteMeta(name) + `"\s+value="[^"]*"\s*/>(?:\s*-->)?`)
	line := fmt.Sprintf(`<property name="%s" value="%s"/>`, name, value)
	if re.MatchString(text) {
		return re.ReplaceAllString(text, line)
	}
	idx := strings.LastIndex(text, "</ServerSettings>")
	if idx >= 0 {
		return text[:idx] + "  " + line + "\n" + text[idx:]
	}
	return text + "\n" + line + "\n"
}
