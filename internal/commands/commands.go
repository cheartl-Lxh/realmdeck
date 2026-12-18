package commands

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
)

var rePlaceholder = regexp.MustCompile(`\{\{([a-zA-Z0-9_]+)\}\}`)

// ExtractParams returns unique template placeholder names in order of appearance.
func ExtractParams(tmpl string) []string {
	matches := rePlaceholder.FindAllStringSubmatch(tmpl, -1)
	seen := map[string]bool{}
	var out []string
	for _, m := range matches {
		name := m[1]
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// Render validates parameters and renders an adapter command template safely.
// Rejects control characters, quotes, and whitespace in unquoted tokens to prevent injection.
func Render(cmd adapter.Command, params map[string]string) (string, error) {
	if cmd.Template == "" {
		return "", fmt.Errorf("command %q has empty template", cmd.ID)
	}
	var renderErr error
	rendered := rePlaceholder.ReplaceAllStringFunc(cmd.Template, func(token string) string {
		if renderErr != nil {
			return ""
		}
		name := strings.TrimSuffix(strings.TrimPrefix(token, "{{"), "}}")
		val := strings.TrimSpace(params[name])
		if val == "" {
			renderErr = fmt.Errorf("missing required parameter %q", name)
			return ""
		}
		if strings.ContainsAny(val, "\r\n\x00\"") {
			renderErr = fmt.Errorf("parameter %q contains forbidden characters", name)
			return ""
		}
		idx := strings.Index(cmd.Template, token)
		quoted := idx > 0 && cmd.Template[idx-1] == '"'
		if !quoted && strings.ContainsAny(val, " \t;") {
			renderErr = fmt.Errorf("unquoted parameter %q cannot contain spaces or semicolons", name)
			return ""
		}
		return val
	})
	if renderErr != nil {
		return "", renderErr
	}
	return rendered, nil
}
