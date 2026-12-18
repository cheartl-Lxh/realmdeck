package commands

import (
	"testing"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
)

func TestExtractParamsAndRender(t *testing.T) {
	say := adapter.Command{ID: "say", Template: `say "{{message}}"`}
	kick := adapter.Command{ID: "kick", Template: `kick {{player}} "{{reason}}"`}

	if got := ExtractParams(kick.Template); len(got) != 2 || got[0] != "player" || got[1] != "reason" {
		t.Fatalf("unexpected params: %v", got)
	}
	if out, err := Render(say, map[string]string{"message": "服务器 5 分钟后维护"}); err != nil || out != `say "服务器 5 分钟后维护"` {
		t.Fatalf("say render failed: out=%q err=%v", out, err)
	}
	if out, err := Render(kick, map[string]string{"player": "171", "reason": "afk"}); err != nil || out != `kick 171 "afk"` {
		t.Fatalf("kick render failed: out=%q err=%v", out, err)
	}
	if _, err := Render(kick, map[string]string{"player": "171"}); err == nil {
		t.Fatal("expected error for missing required parameter")
	}
	if _, err := Render(say, map[string]string{"message": "hi\"\nshutdown"}); err == nil {
		t.Fatal("expected quote/newline injection to be rejected")
	}
	if _, err := Render(kick, map[string]string{"player": "171;shutdown", "reason": "x"}); err == nil {
		t.Fatal("expected semicolon in unquoted param to be rejected")
	}
}
