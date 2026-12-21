package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/adapters/minecraft"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
)

const maxModpackUploadBytes = 2 << 30 // 2 GiB

func (s *Server) handleImportModpack(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, _, _, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	if inst.Game != "minecraft" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅我的世界实例支持整合包导入/转换"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxModpackUploadBytes+1024*1024)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取上传文件失败：" + err.Error()})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(r.FormValue("mode")))
	if mode != "client" {
		mode = "server"
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择整合包压缩文件（.zip 或 .mrpack）"})
		return
	}
	defer func() { _ = file.Close() }()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	if ext != ".zip" && ext != ".mrpack" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅支持 .zip 或 .mrpack 整合包文件"})
		return
	}

	tmp, err := os.CreateTemp("", "rd-upload-mcpack-*"+ext)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err := io.Copy(tmp, file); err != nil {
		_ = tmp.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "写入临时文件失败：" + err.Error()})
		return
	}
	_ = tmp.Close()

	srvDir := inst.ResolvedServerDir(instDir)
	report, err := minecraft.ImportModpackZipWithContext(r.Context(), tmpPath, srvDir, mode, nil)
	if err != nil {
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "modpack_import_failed", Message: err.Error(), Result: "error",
		})
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	msg := fmt.Sprintf("整合包处理完成（mode=%s, format=%s）：总模组 %d，保留 %d，移除客户端模组 %d",
		report.Mode, report.Format, report.TotalMods, report.KeptMods, len(report.RemovedClientOnly))
	if report.RemoteDownloaded > 0 || report.RemoteFailed > 0 {
		msg += fmt.Sprintf("，远程下载 %d（失败 %d）", report.RemoteDownloaded, report.RemoteFailed)
	}
	_ = s.Store.AppendAudit(db.AuditEntry{
		Actor: sess.Username, Role: sess.Role, Action: "import_modpack",
		Target: id, ParamsSummary: msg, Result: "ok",
	})
	_ = s.Store.AppendEvent(db.EventEntry{
		InstanceID: id, EventType: "modpack_imported", Message: msg, Result: "ok",
	})
	writeJSON(w, http.StatusOK, report)
}
