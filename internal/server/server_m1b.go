package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/adapters/sevendtd"
	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/commands"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/mods"
	"github.com/cheartl-Lxh/realmdeck/internal/players"
)

type commandView struct {
	adapter.Command
	Params []string `json:"params"`
}

func (s *Server) loadInstanceAndAdapter(w http.ResponseWriter, id string) (*config.Instance, adapter.Adapter, string, string, bool) {
	yamlPath, _, _, err := s.instancePaths(id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return nil, nil, "", "", false
	}
	inst, err := config.LoadInstance(yamlPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "instance not found"})
		return nil, nil, "", "", false
	}
	ad, ok := s.Adapters[inst.Game]
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported game adapter"})
		return nil, nil, "", "", false
	}
	return inst, ad, yamlPath, filepath.Dir(yamlPath), true
}

func (s *Server) handleListCommands(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	_, ad, _, _, ok := s.loadInstanceAndAdapter(w, r.PathValue("id"))
	if !ok {
		return
	}
	cmds := ad.Spec().Commands
	out := make([]commandView, 0, len(cmds))
	for _, c := range cmds {
		out = append(out, commandView{
			Command: c,
			Params:  commands.ExtractParams(c.Template),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleExecCommand(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	var req struct {
		CommandID string            `json:"command_id"`
		Params    map[string]string `json:"params"`
		Confirm   bool              `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "command execution requires confirm=true"})
		return
	}
	var tpl *adapter.Command
	for _, c := range ad.Spec().Commands {
		if c.ID == req.CommandID {
			cc := c
			tpl = &cc
			break
		}
	}
	if tpl == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown command_id"})
		return
	}
	rendered, err := commands.Render(*tpl, req.Params)
	if err != nil {
		_ = s.Store.AppendAudit(db.AuditEntry{
			Actor: sess.Username, Role: sess.Role, Action: "exec_command",
			Target: id, ParamsSummary: "template=" + req.CommandID + " invalid", Result: "denied: " + err.Error(),
		})
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	tc := s.telnetClient(inst, instDir)
	if tc == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "telnet disabled for instance"})
		return
	}
	resp, err := tc.Exec(r.Context(), rendered)
	result := "ok"
	if err != nil {
		result = "error: " + err.Error()
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "exec_command",
		Target: id, ParamsSummary: "template=" + req.CommandID + " cmd=" + rendered, Result: result,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error(), "command": rendered})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"command": rendered, "output": resp})
}

func (s *Server) syncModsToConfig(yamlPath string, inst *config.Instance, instDir string) ([]mods.ModStatus, []string, error) {
	list, warnings, err := mods.Scan(instDir, inst.Mods)
	if err != nil {
		return nil, nil, err
	}
	inst.Mods = mods.ToConfigEntries(list)
	if _, err := config.SaveInstance(yamlPath, inst); err != nil {
		return nil, nil, err
	}
	if err := s.Store.SyncInstanceIndex(inst); err != nil {
		return nil, nil, err
	}
	return list, warnings, nil
}

func (s *Server) handleListMods(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	inst, _, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	list, warnings, err := mods.Scan(instDir, inst.Mods)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	allEvents, _ := s.Store.ListEvents(id, 50)
	modEvents := []db.EventEntry{}
	for _, ev := range allEvents {
		switch sevendtd.LogEventKind(ev.EventType) {
		case sevendtd.EventModAPIFailed, sevendtd.EventDuplicateMod, sevendtd.EventWhitelistBlock:
			modEvents = append(modEvents, ev)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mods":     list,
		"warnings": warnings,
		"events":   modEvents,
	})
}

func (s *Server) handleUploadMod(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, ad, yamlPath, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	lim := mods.DefaultLimits()
	r.Body = http.MaxBytesReader(w, r.Body, lim.MaxUploadBytes+(2<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart upload: " + err.Error()})
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file field"})
		return
	}
	defer func() { _ = file.Close() }()

	installed, err := mods.InstallZip(instDir, hdr.Filename, file, ad.Spec().Mods.AllowedExtensions, lim)
	if err != nil {
		_ = s.Store.AppendAudit(db.AuditEntry{
			Actor: sess.Username, Role: sess.Role, Action: "upload_mod",
			Target: id, ParamsSummary: filepath.Base(hdr.Filename), Result: "rejected: " + err.Error(),
		})
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// Persist source file and SHA256 into instance.yaml before syncing full directory scan.
	inst.Mods = append(inst.Mods, config.ModEntry{
		Name:       installed.Name,
		Version:    installed.Version,
		Enabled:    true,
		SourceFile: installed.SourceFile,
		SHA256:     installed.SHA256,
	})
	if _, _, err := s.syncModsToConfig(yamlPath, inst, instDir); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "upload_mod",
		Target: id, ParamsSummary: fmt.Sprintf("folder=%s sha256=%s", installed.Folder, installed.SHA256[:12]), Result: "ok",
	})
	writeJSON(w, http.StatusCreated, installed)
}

func (s *Server) handleToggleMod(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	folder := r.PathValue("folder")
	inst, _, yamlPath, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := mods.Toggle(instDir, folder, req.Enabled); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	list, warnings, err := s.syncModsToConfig(yamlPath, inst, instDir)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "toggle_mod",
		Target: id, ParamsSummary: fmt.Sprintf("folder=%s enabled=%t", folder, req.Enabled), Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{"mods": list, "warnings": warnings})
}

func (s *Server) handleDeleteMod(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	folder := r.PathValue("folder")
	inst, _, yamlPath, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	if r.URL.Query().Get("confirm") != "true" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "delete mod requires ?confirm=true"})
		return
	}
	if err := mods.Remove(instDir, folder); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	list, warnings, err := s.syncModsToConfig(yamlPath, inst, instDir)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "delete_mod",
		Target: id, ParamsSummary: "folder=" + folder, Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{"mods": list, "warnings": warnings})
}

func (s *Server) handleModManifest(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	inst, _, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	manifest, err := mods.BuildManifest(inst, instDir, s.now())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-mod-manifest.json"`, inst.ID))
	writeJSON(w, http.StatusOK, manifest)
}

func (s *Server) handleRefreshItems(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, _, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	if inst.Game != "7dtd" {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "item catalog not supported for this adapter"})
		return
	}
	catalog, err := sevendtd.BuildItemCatalog(filepath.Join(instDir, "server"), filepath.Join(instDir, "mods"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	entries := make([]db.ItemCatalogEntry, 0, len(catalog))
	for _, it := range catalog {
		entries = append(entries, db.ItemCatalogEntry{
			ItemID:      it.ItemID,
			DisplayName: it.DisplayName,
			IconPath:    it.IconPath,
			ModSource:   it.ModSource,
		})
	}
	if err := s.Store.ReplaceItemCatalog(id, entries); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "refresh_items",
		Target: id, ParamsSummary: fmt.Sprintf("count=%d", len(entries)), Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{"count": len(entries)})
}

func (s *Server) handleSearchItems(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	if _, _, _, _, ok := s.loadInstanceAndAdapter(w, id); !ok {
		return
	}
	q := r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.Store.SearchItemCatalog(id, q, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleItemIcon(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	_, _, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	filename := r.PathValue("filename")
	p, err := sevendtd.ResolveIconFile(filepath.Join(instDir, "server"), filepath.Join(instDir, "mods"), filename)
	if err != nil {
		status := http.StatusNotFound
		if !os.IsNotExist(err) {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	http.ServeFile(w, r, p)
}

func (s *Server) handleListPlayers(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	det := players.DetectServerKit(instDir, inst.ServerKitURL)
	online := []sevendtd.OnlinePlayer{}
	onlineErr := ""
	if tc := s.telnetClient(inst, instDir); tc != nil {
		if out, err := tc.Exec(r.Context(), "lpi"); err != nil {
			onlineErr = err.Error()
		} else if list, err := sevendtd.ParseOnlinePlayers(out); err != nil {
			onlineErr = err.Error()
		} else {
			online = list
		}
	} else {
		onlineErr = "telnet disabled"
	}
	caps := ad.Spec().Players
	if det.InventoryAvailable {
		caps.Actions["view_inventory"] = true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"capabilities":         caps,
		"serverkit":            det,
		"online":               online,
		"online_error":         onlineErr,
		"offline_write_policy": "requires_snapshot_and_check",
	})
}

func (s *Server) handlePlayerAction(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	var req struct {
		Action  string `json:"action"`
		Player  string `json:"player"`
		Reason  string `json:"reason"`
		Amount  string `json:"amount"`
		Unit    string `json:"unit"`
		Target  string `json:"target"`
		Item    string `json:"item"`
		Count   string `json:"count"`
		Message string `json:"message"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if !req.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "player action requires confirm=true"})
		return
	}
	if allowed, exists := ad.Spec().Players.Actions[req.Action]; !exists || !allowed {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "player action not supported by adapter"})
		return
	}

	var tpl adapter.Command
	params := map[string]string{}
	switch req.Action {
	case "kick":
		tpl = adapter.Command{ID: "kick", Template: `kick {{player}} "{{reason}}"`}
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "kicked by admin"
		}
		params = map[string]string{"player": req.Player, "reason": reason}
	case "ban":
		tpl = adapter.Command{ID: "ban", Template: `ban add {{player}} {{amount}} {{unit}} "{{reason}}"`}
		amount := strings.TrimSpace(req.Amount)
		if amount == "" {
			amount = "1"
		}
		unit := strings.TrimSpace(req.Unit)
		if unit == "" {
			unit = "days"
		}
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "banned by admin"
		}
		params = map[string]string{"player": req.Player, "amount": amount, "unit": unit, "reason": reason}
	case "unban":
		tpl = adapter.Command{ID: "unban", Template: `ban remove {{player}}`}
		params = map[string]string{"player": req.Player}
	case "whitelist":
		tpl = adapter.Command{ID: "whitelist", Template: `whitelist add {{player}}`}
		params = map[string]string{"player": req.Player}
	case "teleport":
		tpl = adapter.Command{ID: "teleport", Template: `teleportplayer {{player}} {{target}}`}
		params = map[string]string{"player": req.Player, "target": req.Target}
	case "give_item":
		tpl = adapter.Command{ID: "give", Template: `give {{player}} {{item}} {{count}}`}
		count := strings.TrimSpace(req.Count)
		if count == "" {
			count = "1"
		}
		params = map[string]string{"player": req.Player, "item": req.Item, "count": count}
	case "broadcast":
		tpl = adapter.Command{ID: "say", Template: `say "{{message}}"`}
		params = map[string]string{"message": req.Message}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported player action"})
		return
	}

	rendered, err := commands.Render(tpl, params)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	tc := s.telnetClient(inst, instDir)
	if tc == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "telnet disabled"})
		return
	}
	out, err := tc.Exec(r.Context(), rendered)
	result := "ok"
	if err != nil {
		result = "error: " + err.Error()
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "player_" + req.Action,
		Target: id, ParamsSummary: "cmd=" + rendered, Result: result,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"command": rendered, "output": out})
}

func (s *Server) handlePlayerInventory(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	playerID := r.PathValue("playerId")
	inst, _, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	det := players.DetectServerKit(instDir, inst.ServerKitURL)
	if !det.InventoryAvailable {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"error":     det.Note,
			"serverkit": det,
		})
		return
	}
	inv, err := players.FetchInventory(r.Context(), inst.ServerKitURL, playerID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "view_inventory",
		Target: id, ParamsSummary: "player=" + playerID, Result: "ok",
	})
	writeJSON(w, http.StatusOK, inv)
}
