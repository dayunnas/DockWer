package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var selfUpdateMu sync.Mutex

func selfUpdateAssetURL() string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("DOCKWER_RELEASE_BASE_URL")), "/")
	if base == "" {
		base = "https://github.com/dayunnas/DockWer/releases/latest/download"
	}
	return base + "/dockwer-node-linux-" + runtime.GOARCH + ".tar.gz"
}

func downloadToFile(ctx context.Context, rawURL, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "DockWer-SelfUpdate")
	client := &http.Client{Timeout: 3 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("下载返回 HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	const maxSize = 200 << 20
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return err
	}
	if n > maxSize {
		return errors.New("更新包超过 200MB 限制")
	}
	return nil
}

func extractTarGz(archivePath, stageDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(filepath.Clean(hdr.Name), string(os.PathSeparator))
		if name == "." || name == "" {
			continue
		}
		if name == ".." || strings.HasPrefix(name, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("更新包包含非法路径: %s", hdr.Name)
		}
		target := filepath.Join(stageDir, name)
		if target != stageDir && !strings.HasPrefix(target, stageDir+string(os.PathSeparator)) {
			return fmt.Errorf("更新包包含非法路径: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		default:
			// Release archives only contain regular files and directories.
		}
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(path, target, info.Mode().Perm())
	})
}

// applyStagedUpdate replaces only the binary and static assets, preserving the
// data directory and environment file. Directories are swapped through a
// sibling temporary path so the update is atomic on the same filesystem.
func applyStagedUpdate(rootDir, stageDir string) error {
	binSrc := filepath.Join(stageDir, "dockwer-go")
	if st, err := os.Stat(binSrc); err != nil || st.IsDir() || st.Size() == 0 {
		return errors.New("更新包缺少 dockwer-go")
	}
	ts := fmt.Sprintf("%d", time.Now().UnixNano())
	type swappedDir struct {
		dst    string
		backup string
		hadOld bool
	}
	var swapped []swappedDir
	rollback := func() {
		for i := len(swapped) - 1; i >= 0; i-- {
			s := swapped[i]
			_ = os.RemoveAll(s.dst)
			if s.hadOld {
				_ = os.Rename(s.backup, s.dst)
			}
		}
	}
	for _, name := range []string{"public", "site", "brand", "agent"} {
		src := filepath.Join(stageDir, name)
		if st, err := os.Stat(src); err != nil || !st.IsDir() {
			continue
		}
		dst := filepath.Join(rootDir, name)
		tmpNew := filepath.Join(rootDir, "."+name+".new-"+ts)
		backup := filepath.Join(rootDir, "."+name+".old-"+ts)
		if err := copyTree(src, tmpNew); err != nil {
			_ = os.RemoveAll(tmpNew)
			rollback()
			return err
		}
		hadOld := false
		if _, err := os.Stat(dst); err == nil {
			if err := os.Rename(dst, backup); err != nil {
				_ = os.RemoveAll(tmpNew)
				rollback()
				return err
			}
			hadOld = true
		}
		if err := os.Rename(tmpNew, dst); err != nil {
			if hadOld {
				_ = os.Rename(backup, dst)
			}
			_ = os.RemoveAll(tmpNew)
			rollback()
			return err
		}
		swapped = append(swapped, swappedDir{dst: dst, backup: backup, hadOld: hadOld})
	}
	newBin := filepath.Join(rootDir, "dockwer-go.new-"+ts)
	if err := copyFile(binSrc, newBin, 0o755); err != nil {
		rollback()
		return err
	}
	if err := os.Rename(newBin, filepath.Join(rootDir, "dockwer-go")); err != nil {
		_ = os.Remove(newBin)
		rollback()
		return err
	}
	for _, s := range swapped {
		if s.hadOld {
			_ = os.RemoveAll(s.backup)
		}
	}
	return nil
}

func scheduleServiceRestart(service string) error {
	unit := fmt.Sprintf("dockwer-node-selfupdate-%d", time.Now().UnixNano())
	if path, err := exec.LookPath("systemd-run"); err == nil {
		cmd := exec.Command(path, "--unit="+unit, "--collect", "--on-active=2", "/bin/systemctl", "restart", service)
		if out, err := cmd.CombinedOutput(); err == nil {
			return nil
		} else if len(out) > 0 {
			// Fall through to the no-block restart path below.
		}
	}
	if path, err := exec.LookPath("systemctl"); err == nil {
		go func() {
			time.Sleep(2 * time.Second)
			_ = exec.Command(path, "--no-block", "restart", service).Run()
		}()
		return nil
	}
	return errors.New("未找到 systemctl，无法重启节点服务")
}

func (a *App) handleSelfUpdate(w http.ResponseWriter, r *http.Request) {
	if !selfUpdateMu.TryLock() {
		writeFail(w, 409, "节点正在更新中，请稍后再试")
		return
	}
	defer selfUpdateMu.Unlock()
	if _, err := os.Stat("/.dockerenv"); err == nil {
		writeFail(w, 400, "容器部署模式不支持在线自更新，请通过 Docker 镜像或宿主机 Compose 更新")
		return
	}
	rootDir := strings.TrimSpace(a.rootDir)
	if rootDir == "" {
		writeFail(w, 400, "无法确定节点安装目录")
		return
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		writeFail(w, 500, "未找到 systemctl，无法执行节点服务重启")
		return
	}
	service := strings.TrimSpace(os.Getenv("DOCKWER_UPDATE_SERVICE"))
	if service == "" {
		service = "dockwer-node"
	}
	stageRoot, err := os.MkdirTemp("", "dockwer-selfupdate-*")
	if err != nil {
		writeFail(w, 500, "创建更新临时目录失败: "+err.Error())
		return
	}
	defer os.RemoveAll(stageRoot)
	archivePath := filepath.Join(stageRoot, "node.tar.gz")
	stageDir := filepath.Join(stageRoot, "stage")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		writeFail(w, 500, err.Error())
		return
	}
	url := selfUpdateAssetURL()
	if err := downloadToFile(r.Context(), url, archivePath); err != nil {
		writeFail(w, 502, "下载节点更新失败: "+err.Error())
		return
	}
	if err := extractTarGz(archivePath, stageDir); err != nil {
		writeFail(w, 500, "解压节点更新失败: "+err.Error())
		return
	}
	if err := applyStagedUpdate(rootDir, stageDir); err != nil {
		writeFail(w, 500, "应用节点更新失败: "+err.Error())
		return
	}
	if err := scheduleServiceRestart(service); err != nil {
		writeFail(w, 500, "更新文件已写入，但重启服务失败: "+err.Error())
		return
	}
	writeOK(w, map[string]any{"restarting": true, "service": service, "asset": url}, "节点更新已下载，即将重启")
}
