package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/commands"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/mods"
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
		Raw       string            `json:"raw"`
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
	var rendered string
	var auditTag string
	if strings.TrimSpace(req.CommandID) == "" && strings.TrimSpace(req.Raw) != "" {
		raw := strings.TrimSpace(req.Raw)
		if strings.ContainsAny(raw, "\r\n\x00") || len(raw) > 512 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "快捷指令必须是单行且不超过 512 字节"})
			return
		}
		rendered = raw
		auditTag = "raw=true"
	} else {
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
		var err error
		rendered, err = commands.Render(*tpl, req.Params)
		if err != nil {
			_ = s.Store.AppendAudit(db.AuditEntry{
				Actor: sess.Username, Role: sess.Role, Action: "exec_command",
				Target: id, ParamsSummary: "template=" + req.CommandID + " invalid", Result: "denied: " + err.Error(),
			})
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		auditTag = "template=" + req.CommandID
	}
	cc, ok := ad.(adapter.ConsoleController)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "console commands not supported by adapter"})
		return
	}
	resp, err := cc.ExecCommand(r.Context(), inst, instDir, rendered)
	result := "ok"
	if err != nil {
		result = "error: " + err.Error()
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "exec_command",
		Target: id, ParamsSummary: auditTag + " cmd=" + rendered, Result: result,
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
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	var list []mods.ModStatus
	var warnings []string
	var err error
	if inst.Game == "minecraft" {
		list, err = mods.ScanJarDir(filepath.Join(inst.ResolvedServerDir(instDir), "mods"))
	} else {
		list, warnings, err = mods.Scan(instDir, inst.Mods)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	allowed := map[string]bool{}
	for _, t := range ad.Spec().Mods.ModEventTypes {
		allowed[t] = true
	}
	allEvents, _ := s.Store.ListEvents(id, 50)
	modEvents := []db.EventEntry{}
	for _, ev := range allEvents {
		if allowed[ev.EventType] {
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
	skipDisallowed := r.URL.Query().Get("skip_disallowed")
	lim.SkipDisallowed = skipDisallowed == "true" || skipDisallowed == "1"
	r.Body = http.MaxBytesReader(w, r.Body, lim.MaxUploadBytes+(8<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart upload: " + err.Error()})
		return
	}
	var filename string
	var filePart io.Reader
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read multipart upload: " + err.Error()})
			return
		}
		if part.FormName() == "file" {
			filename = part.FileName()
			filePart = part
			break
		}
		_ = part.Close()
	}
	if filePart == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file field"})
		return
	}

	var installed []mods.ModStatus
	if strings.EqualFold(filepath.Ext(filename), ".tmod") && allowsExtension(ad.Spec().Mods.AllowedExtensions, ".tmod") {
		one, upErr := mods.InstallTModUpload(instDir, filename, filePart, lim)
		err = upErr
		if err == nil {
			installed = []mods.ModStatus{one}
		}
	} else {
		installed, err = mods.InstallZipBatch(instDir, filename, filePart, ad.Spec().Mods.AllowedExtensions, lim)
	}
	if err != nil {
		_ = s.Store.AppendAudit(db.AuditEntry{
			Actor: sess.Username, Role: sess.Role, Action: "upload_mod",
			Target: id, ParamsSummary: filepath.Base(filename), Result: "rejected: " + err.Error(),
		})
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	for _, m := range installed {
		inst.Mods = append(inst.Mods, config.ModEntry{
			Name:       m.Name,
			Version:    m.Version,
			Enabled:    true,
			SourceFile: m.SourceFile,
			SHA256:     m.SHA256,
		})
	}
	if _, _, err := s.syncModsToConfig(yamlPath, inst, instDir); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	summary := installed[0]
	if len(installed) > 1 {
		folders := make([]string, 0, len(installed))
		for _, m := range installed {
			folders = append(folders, m.Folder)
		}
		summary.Folder = strings.Join(folders, ", ")
		summary.Name = fmt.Sprintf("%s 等 %d 个模组", installed[0].Name, len(installed))
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "upload_mod",
		Target: id, ParamsSummary: fmt.Sprintf("count=%d sha256=%s", len(installed), installed[0].SHA256[:12]), Result: "ok",
	})
	writeJSON(w, http.StatusCreated, summary)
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
	var list []mods.ModStatus
	var warnings []string
	if inst.Game == "minecraft" {
		mcModsDir := filepath.Join(inst.ResolvedServerDir(instDir), "mods")
		if err := mods.ToggleJar(mcModsDir, folder, req.Enabled); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var sErr error
		list, sErr = mods.ScanJarDir(mcModsDir)
		if sErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": sErr.Error()})
			return
		}
	} else {
		if err := mods.Toggle(instDir, folder, req.Enabled); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var sErr error
		list, warnings, sErr = s.syncModsToConfig(yamlPath, inst, instDir)
		if sErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": sErr.Error()})
			return
		}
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
	var list []mods.ModStatus
	var warnings []string
	if inst.Game == "minecraft" {
		mcModsDir := filepath.Join(inst.ResolvedServerDir(instDir), "mods")
		if err := mods.RemoveJar(mcModsDir, folder); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var sErr error
		list, sErr = mods.ScanJarDir(mcModsDir)
		if sErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": sErr.Error()})
			return
		}
	} else {
		if err := mods.Remove(instDir, folder); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var sErr error
		list, warnings, sErr = s.syncModsToConfig(yamlPath, inst, instDir)
		if sErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": sErr.Error()})
			return
		}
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
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	ic, ok := ad.(adapter.ItemCatalogProvider)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "item catalog not supported for this adapter"})
		return
	}
	catalog, err := ic.BuildItemCatalog(inst, instDir)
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
	source := r.URL.Query().Get("source")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, total, sources, err := s.Store.SearchItemCatalogFiltered(id, q, source, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	if m := r.URL.Query().Get("meta"); m == "1" || m == "true" {
		writeJSON(w, http.StatusOK, map[string]any{
			"items":   items,
			"total":   total,
			"sources": sources,
		})
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleItemIcon(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	id := r.PathValue("id")
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	ic, ok := ad.(adapter.ItemCatalogProvider)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "item icons not supported for this adapter"})
		return
	}
	filename := r.PathValue("filename")
	p, err := ic.ResolveIconFile(inst, instDir, filename)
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
	det := adapter.InventoryStatus{Note: "当前游戏适配器不支持背包读取"}
	if invp, ok := ad.(adapter.InventoryProvider); ok {
		det = invp.InventoryStatus(inst, instDir)
	}
	if _, ok := ad.(adapter.InventorySetupProvider); ok {
		det.SetupSupported = true
	}
	online := []adapter.OnlinePlayer{}
	onlineErr := ""
	if pc, ok := ad.(adapter.PlayerController); ok {
		if list, err := pc.ListOnlinePlayers(r.Context(), inst, instDir); err != nil {
			onlineErr = err.Error()
		} else if list != nil {
			online = list
		}
	} else {
		onlineErr = "online player list unsupported"
	}
	specPlayers := ad.Spec().Players
	actions := make(map[string]bool, len(specPlayers.Actions)+1)
	for k, v := range specPlayers.Actions {
		actions[k] = v
	}
	if det.InventoryAvailable {
		actions["view_inventory"] = true
	}
	specPlayers.Actions = actions
	writeJSON(w, http.StatusOK, map[string]any{
		"capabilities":         specPlayers,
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
		Quality string `json:"quality"`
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

	pc, ok := ad.(adapter.PlayerController)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "player actions not supported by adapter"})
		return
	}
	tpl, params, err := pc.BuildPlayerAction(adapter.PlayerActionRequest{
		Action:  req.Action,
		Player:  req.Player,
		Reason:  req.Reason,
		Amount:  req.Amount,
		Unit:    req.Unit,
		Target:  req.Target,
		Item:    req.Item,
		Count:   req.Count,
		Quality: req.Quality,
		Message: req.Message,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rendered, err := commands.Render(tpl, params)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	cc, ok := ad.(adapter.ConsoleController)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "console controller not supported by adapter"})
		return
	}
	out, err := cc.ExecCommand(r.Context(), inst, instDir, rendered)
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

func (s *Server) handleSetupServerKit(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, ad, yamlPath, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	sp, ok := ad.(adapter.InventorySetupProvider)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "inventory plugin setup not supported by this adapter"})
		return
	}
	var req adapter.InventorySetupRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	next := *inst
	status, err := sp.SetupInventoryPlugin(r.Context(), &next, instDir, req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if _, err := config.SaveInstance(yamlPath, &next); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.SyncInstanceIndex(&next); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "setup_serverkit",
		Target: id, ParamsSummary: fmt.Sprintf("install=%t url=%s", req.Install, next.ServerKitURL), Result: "ok",
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"serverkit": status,
	})
}

func (s *Server) handlePlayerInventory(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	playerID := r.PathValue("playerId")
	inst, ad, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	invp, ok := ad.(adapter.InventoryProvider)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"error": "inventory view not supported by this adapter",
		})
		return
	}
	det := invp.InventoryStatus(inst, instDir)
	if !det.InventoryAvailable {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"error":     det.Note,
			"serverkit": det,
		})
		return
	}
	inv, err := invp.FetchInventory(r.Context(), inst, instDir, playerID)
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
