package sevendtd

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type OnlinePlayer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Pos        string `json:"pos,omitempty"`
	Health     int    `json:"health,omitempty"`
	Deaths     int    `json:"deaths,omitempty"`
	Zombies    int    `json:"zombies,omitempty"`
	Level      int    `json:"level,omitempty"`
	PlatformID string `json:"platform_id,omitempty"`
	Ping       int    `json:"ping,omitempty"`
}

var (
	reLPITotal  = regexp.MustCompile(`Total of\s+(\d+)\s+in the game`)
	reLPILine   = regexp.MustCompile(`^\s*\d+\.\s+id=(\d+),\s*([^,]+),\s*(.*)$`)
	reLPIPos    = regexp.MustCompile(`pos=\(([^)]+)\)`)
	reLPIHealth = regexp.MustCompile(`health=(-?\d+)`)
	reLPIDeaths = regexp.MustCompile(`deaths=(\d+)`)
	reLPIZomb   = regexp.MustCompile(`zombies=(\d+)`)
	reLPILevel  = regexp.MustCompile(`level=(\d+)`)
	reLPIPing   = regexp.MustCompile(`ping=(-?\d+)`)
	reLPIPlat   = regexp.MustCompile(`(?:pltfmid|steamid)=([A-Za-z0-9_]+)`)
)

// ParsePlayerCount extracts the online player count from 7dtd's "lpi" telnet output.
// Returns an error on unrecognized output so guard.Evaluate safely degrades to manual confirmation.
func ParsePlayerCount(lpiOutput string) (int, error) {
	m := reLPITotal.FindStringSubmatch(lpiOutput)
	if len(m) != 2 {
		return 0, fmt.Errorf("unrecognized lpi output")
	}
	return strconv.Atoi(m[1])
}

// ParseOnlinePlayers extracts structured player entries from 7dtd's "lpi" output.
// Client IPs are intentionally omitted to avoid leaking/storing private addresses.
func ParseOnlinePlayers(lpiOutput string) ([]OnlinePlayer, error) {
	if _, err := ParsePlayerCount(lpiOutput); err != nil {
		return nil, err
	}
	out := []OnlinePlayer{}
	for _, raw := range strings.Split(lpiOutput, "\n") {
		m := reLPILine.FindStringSubmatch(raw)
		if m == nil {
			continue
		}
		rest := m[3]
		p := OnlinePlayer{
			ID:   m[1],
			Name: strings.TrimSpace(m[2]),
		}
		if pm := reLPIPos.FindStringSubmatch(rest); len(pm) == 2 {
			p.Pos = pm[1]
		}
		if hm := reLPIHealth.FindStringSubmatch(rest); len(hm) == 2 {
			p.Health, _ = strconv.Atoi(hm[1])
		}
		if dm := reLPIDeaths.FindStringSubmatch(rest); len(dm) == 2 {
			p.Deaths, _ = strconv.Atoi(dm[1])
		}
		if zm := reLPIZomb.FindStringSubmatch(rest); len(zm) == 2 {
			p.Zombies, _ = strconv.Atoi(zm[1])
		}
		if lm := reLPILevel.FindStringSubmatch(rest); len(lm) == 2 {
			p.Level, _ = strconv.Atoi(lm[1])
		}
		if pg := reLPIPing.FindStringSubmatch(rest); len(pg) == 2 {
			p.Ping, _ = strconv.Atoi(pg[1])
		}
		if pl := reLPIPlat.FindStringSubmatch(rest); len(pl) == 2 {
			p.PlatformID = pl[1]
		}
		out = append(out, p)
	}
	return out, nil
}
