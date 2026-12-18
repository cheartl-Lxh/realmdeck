package sevendtd

import (
	"fmt"
	"regexp"
	"strconv"
)

var reLPITotal = regexp.MustCompile(`Total of\s+(\d+)\s+in the game`)

// ParsePlayerCount extracts the online player count from 7dtd's "lpi" telnet output.
// Returns an error on unrecognized output so guard.Evaluate safely degrades to manual confirmation.
func ParsePlayerCount(lpiOutput string) (int, error) {
	m := reLPITotal.FindStringSubmatch(lpiOutput)
	if len(m) != 2 {
		return 0, fmt.Errorf("unrecognized lpi output")
	}
	return strconv.Atoi(m[1])
}
