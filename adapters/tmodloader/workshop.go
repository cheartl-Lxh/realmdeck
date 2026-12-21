package tmodloader

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/cheartl-Lxh/realmdeck/internal/adapter"
	"github.com/cheartl-Lxh/realmdeck/internal/config"
	"github.com/cheartl-Lxh/realmdeck/internal/mods"
	"github.com/cheartl-Lxh/realmdeck/internal/steamcmd"
)

func (a *Adapter) WorkshopAppID() string {
	return AppID
}

// ResolveWorkshop queries Steam Web API to inspect a single Workshop mod or expand a collection.
func (a *Adapter) ResolveWorkshop(ctx context.Context, instDir, query string) (adapter.WorkshopResolveResult, error) {
	res, err := steamcmd.ResolveWorkshopTarget(ctx, a.HTTPClient, a.SteamAPIBase, AppID, query)
	if err != nil {
		return adapter.WorkshopResolveResult{}, err
	}
	installedByWS := map[string]bool{}
	if list, _, scanErr := mods.Scan(instDir, nil); scanErr == nil {
		for _, m := range list {
			if m.WorkshopID != "" {
				installedByWS[m.WorkshopID] = true
			}
		}
	}
	out := adapter.WorkshopResolveResult{
		Kind:        res.Kind,
		RootID:      res.RootID,
		Title:       res.Title,
		Description: res.Description,
		AppID:       res.AppID,
		Warnings:    res.Warnings,
		TotalSize:   res.TotalSize,
		Items:       make([]adapter.WorkshopItem, 0, len(res.Items)),
	}
	for _, it := range res.Items {
		out.Items = append(out.Items, adapter.WorkshopItem{
			PublishedFileID:  it.PublishedFileID,
			Title:            it.Title,
			Description:      it.Description,
			Tags:             it.Tags,
			FileSize:         it.FileSize,
			ConsumerAppID:    it.ConsumerAppID,
			PreviewURL:       it.PreviewURL,
			TimeUpdated:      it.TimeUpdated,
			Subscriptions:    it.Subscriptions,
			AppMatch:         it.AppMatch,
			AlreadyInstalled: installedByWS[it.PublishedFileID],
		})
	}
	return out, nil
}

// InstallWorkshop downloads the requested Steam Workshop mods via SteamCMD and installs their .tmod files.
func (a *Adapter) InstallWorkshop(ctx context.Context, _ *config.Instance, instDir, dataDir string, items []adapter.WorkshopItem, progress func(pct int, msg string)) ([]adapter.WorkshopInstalledMod, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("未选择任何创意工坊模组")
	}
	if progress == nil {
		progress = func(int, string) {}
	}
	ids := make([]string, 0, len(items))
	titleByID := make(map[string]string, len(items))
	for _, it := range items {
		if it.PublishedFileID == "" {
			continue
		}
		ids = append(ids, it.PublishedFileID)
		titleByID[it.PublishedFileID] = it.Title
	}

	stageDir := filepath.Join(dataDir, "runtimes", "workshop-cache")
	var itemDirs map[string]string
	var err error
	if a.DownloadItemsFn != nil {
		itemDirs, err = a.DownloadItemsFn(ctx, dataDir, AppID, ids, progress)
	} else {
		var steamBin string
		steamBin, err = steamcmd.Ensure(ctx, dataDir, a.SteamCMDDownloadURL, a.HTTPClient, progress)
		if err != nil {
			return nil, err
		}
		auth := steamcmd.LoadAuth(dataDir)
		var failed map[string]string
		itemDirs, failed, err = steamcmd.DownloadWorkshopItemsWithAuth(ctx, steamBin, stageDir, AppID, ids, auth, progress)
		if err == nil && len(failed) > 0 {
			progress(-1, fmt.Sprintf("部分模组下载失败（%d 项），将继续安装其余 %d 项已下载模组", len(failed), len(itemDirs)))
		}
	}
	if err != nil {
		return nil, err
	}

	progress(88, "正在校验 .tmod 文件并写入实例模组目录…")
	installed := make([]adapter.WorkshopInstalledMod, 0, len(itemDirs))
	for i, id := range ids {
		itemDir, ok := itemDirs[id]
		if !ok || itemDir == "" {
			continue
		}
		tmodPath, err := steamcmd.FindBestTModInWorkshopDir(itemDir)
		if err != nil {
			progress(-1, fmt.Sprintf("[item:%s:failed:%s] 模组 %s（%s）未找到 .tmod", id, err.Error(), titleByID[id], id))
			continue
		}
		st, err := mods.InstallTModFromWorkshop(instDir, tmodPath, id, titleByID[id])
		if err != nil {
			progress(-1, fmt.Sprintf("[item:%s:failed:%s] 安装模组 %s（%s）失败", id, err.Error(), titleByID[id], id))
			continue
		}
		installed = append(installed, adapter.WorkshopInstalledMod{
			PublishedFileID: id,
			Folder:          st.Folder,
			Name:            st.Name,
			Version:         st.Version,
			SourceFile:      st.SourceFile,
			SHA256:          st.SHA256,
		})
		pct := 88 + int(float64(i+1)/float64(len(ids))*12)
		if pct > 100 {
			pct = 100
		}
		progress(pct, fmt.Sprintf("[item:%s:installed] 已安装 %s (%d/%d)", id, st.Folder, len(installed), len(itemDirs)))
	}
	if len(installed) == 0 {
		return nil, fmt.Errorf("未成功安装任何 .tmod 模组（请查看上方单项失败原因）")
	}
	progress(100, fmt.Sprintf("已完成 %d / %d 个创意工坊模组下载与安装", len(installed), len(ids)))
	return installed, nil
}
