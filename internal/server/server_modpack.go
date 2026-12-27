package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/cheartl-Lxh/realmdeck/adapters/minecraft"
	"github.com/cheartl-Lxh/realmdeck/internal/auth"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/db"
	"github.com/cheartl-Lxh/realmdeck/internal/javaruntime"
	"github.com/cheartl-Lxh/realmdeck/internal/space"
)

const maxModpackUploadBytes int64 = 16 << 30 // 16 GiB (supports multi-GB modpack server zips)

func (s *Server) handleImportModpack(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	inst, _, yamlPath, instDir, ok := s.loadInstanceAndAdapter(w, id)
	if !ok {
		return
	}
	if inst.Game != "minecraft" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅我的世界实例支持整合包导入/转换"})
		return
	}

	rt := s.getRuntime(id)
	rt.mu.Lock()
	running := rt.starting
	if !running && rt.mgr != nil {
		running, _ = rt.mgr.Status()
	}
	rt.mu.Unlock()
	if running {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "请先停止运行中的实例，再导入或覆盖整合包"})
		return
	}

	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	serverDirOverride := strings.TrimSpace(r.URL.Query().Get("server_dir"))
	var archivePath string
	var cleanupArchive bool
	defer func() {
		if cleanupArchive && archivePath != "" {
			_ = os.Remove(archivePath)
		}
	}()

	applyServerDir := func(rawDir string) (string, bool) {
		next := *inst
		if strings.TrimSpace(rawDir) != "" {
			next.ServerDir = strings.TrimSpace(rawDir)
		}
		if err := next.Validate(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return "", false
		}
		srvDir := next.ResolvedServerDir(instDir)
		if err := os.MkdirAll(srvDir, 0o750); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无法自动创建目标安装目录：" + err.Error()})
			return "", false
		}
		if err := space.EnsureCanStart(nearestExistingDir(srvDir), s.minFree()); err != nil {
			writeJSON(w, http.StatusInsufficientStorage, map[string]string{"error": err.Error()})
			return "", false
		}
		if next.ServerDir != inst.ServerDir {
			if _, err := config.SaveInstance(yamlPath, &next); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return "", false
			}
			_ = s.Store.SyncInstanceIndex(&next)
			inst = &next
		}
		return srvDir, true
	}

	var srvDir string
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "application/json") {
		var req struct {
			LocalPath string `json:"local_path"`
			Mode      string `json:"mode"`
			ServerDir string `json:"server_dir"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		if req.Mode != "" {
			mode = strings.ToLower(strings.TrimSpace(req.Mode))
		}
		if req.ServerDir != "" {
			serverDirOverride = strings.TrimSpace(req.ServerDir)
		}
		cleanLocal := filepath.Clean(strings.TrimSpace(req.LocalPath))
		if !filepath.IsAbs(cleanLocal) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "本机整合包路径必须为绝对路径"})
			return
		}
		ext := strings.ToLower(filepath.Ext(cleanLocal))
		if ext != ".zip" && ext != ".mrpack" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅支持 .zip 或 .mrpack 整合包文件"})
			return
		}
		st, err := os.Stat(cleanLocal)
		if err != nil || st.IsDir() {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "未找到指定的本机整合包文件：" + cleanLocal})
			return
		}
		var ok bool
		srvDir, ok = applyServerDir(serverDirOverride)
		if !ok {
			return
		}
		archivePath = cleanLocal
	} else {
		// Streaming multipart upload directly to the target drive (avoids buffering multi-GB zips on system temp).
		r.Body = http.MaxBytesReader(w, r.Body, maxModpackUploadBytes+(8<<20))
		mr, err := r.MultipartReader()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取上传流失败：" + err.Error()})
			return
		}
		var fileFound bool
		for {
			part, pErr := mr.NextPart()
			if pErr == io.EOF {
				break
			}
			if pErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "解析上传内容失败：" + pErr.Error()})
				return
			}
			name := part.FormName()
			if name == "mode" {
				b, _ := io.ReadAll(io.LimitReader(part, 64))
				mode = strings.ToLower(strings.TrimSpace(string(b)))
				_ = part.Close()
				continue
			}
			if name == "server_dir" {
				b, _ := io.ReadAll(io.LimitReader(part, 1024))
				serverDirOverride = strings.TrimSpace(string(b))
				_ = part.Close()
				continue
			}
			if name != "file" {
				_ = part.Close()
				continue
			}
			ext := strings.ToLower(filepath.Ext(part.FileName()))
			if ext != ".zip" && ext != ".mrpack" {
				_ = part.Close()
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅支持 .zip 或 .mrpack 整合包文件"})
				return
			}
			var ok bool
			srvDir, ok = applyServerDir(serverDirOverride)
			if !ok {
				_ = part.Close()
				return
			}
			tmp, tErr := os.CreateTemp(srvDir, ".rd-upload-mcpack-*"+ext)
			if tErr != nil {
				_ = part.Close()
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": tErr.Error()})
				return
			}
			archivePath = tmp.Name()
			cleanupArchive = true
			n, cErr := io.Copy(tmp, io.LimitReader(part, maxModpackUploadBytes+1))
			_ = tmp.Close()
			_ = part.Close()
			if cErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "写入整合包失败：" + cErr.Error()})
				return
			}
			if n > maxModpackUploadBytes {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "整合包文件超过 16 GiB 上限"})
				return
			}
			fileFound = true
			break
		}
		if !fileFound {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择整合包压缩文件（.zip 或 .mrpack）"})
			return
		}
	}

	if mode != "client" {
		mode = "server"
	}
	report, err := minecraft.ImportModpackZipWithContext(r.Context(), archivePath, srvDir, mode, nil)
	if err != nil {
		_ = s.Store.AppendEvent(db.EventEntry{
			InstanceID: id, EventType: "modpack_import_failed", Message: err.Error(), Result: "error",
		})
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// Sync detected MC version and recommended JVM memory back to instance.yaml so start picks the right JDK and heap.
	updated := false
	next := *inst
	if report.MCVersionDetected != "" && (next.Version == "" || next.Version == "latest" || next.Version == "public") {
		next.Version = report.MCVersionDetected
		updated = true
	}
	if report.RecommendedMemoryMB > 0 {
		// Leave ~33% RSS headroom above the pack's -Xmx heap so guard matches the actual JVM heap.
		guardTarget := (report.RecommendedMemoryMB*4 + 2) / 3
		if guardTarget > next.Guard.MemoryThresholdMB {
			next.Guard.MemoryThresholdMB = guardTarget
			updated = true
		}
	}
	if updated {
		if _, sErr := config.SaveInstance(yamlPath, &next); sErr == nil {
			_ = s.Store.SyncInstanceIndex(&next)
			inst = &next
		}
	}

	// Ensure matching Java runtime for the imported server pack (non-fatal if offline).
	if report.MCVersionDetected != "" || inst.Version != "" {
		minJDK := javaruntime.RequiredMajor(inst.Version)
		if _, _, ok := javaruntime.FindLocal(minJDK, s.DataDir); !ok {
			if _, jErr := javaruntime.Ensure(r.Context(), s.DataDir, minJDK, nil, nil); jErr != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("未检测到 Java %d+，自动下载便携 JRE 失败（%s）；启服前请手动安装 JDK %d 或检查网络。", minJDK, jErr.Error(), minJDK))
			}
		}
	}

	msg := fmt.Sprintf("整合包处理完成（mode=%s, format=%s）：总模组 %d，保留 %d，移除客户端模组 %d",
		report.Mode, report.Format, report.TotalMods, report.KeptMods, len(report.RemovedClientOnly))
	if report.RemoteDownloaded > 0 || report.RemoteFailed > 0 {
		msg += fmt.Sprintf("，远程下载 %d（失败 %d）", report.RemoteDownloaded, report.RemoteFailed)
	}
	if report.MCVersionDetected != "" {
		msg += fmt.Sprintf("，MC %s", report.MCVersionDetected)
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
