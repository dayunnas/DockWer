package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type multipartFileHeader struct{ *multipart.FileHeader }

func (f *multipartFileHeader) save(dest string) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(src, 1024<<20))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

func (f *multipartFileHeader) readAll() ([]byte, error) {
	src, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	return io.ReadAll(io.LimitReader(src, 512<<20))
}

func ensureMultipart(r *http.Request) error {
	if r.MultipartForm != nil {
		return nil
	}
	return r.ParseMultipartForm(128 << 20)
}

func firstUploadedFile(r *http.Request) (*multipartFileHeader, error) {
	if err := ensureMultipart(r); err != nil {
		return nil, err
	}
	if r.MultipartForm == nil {
		return nil, fmt.Errorf("no multipart form")
	}
	if files := r.MultipartForm.File["file"]; len(files) > 0 {
		return &multipartFileHeader{files[0]}, nil
	}
	for _, files := range r.MultipartForm.File {
		if len(files) > 0 {
			return &multipartFileHeader{files[0]}, nil
		}
	}
	return nil, nil
}

func allUploadedFiles(r *http.Request) ([]*multipartFileHeader, error) {
	if err := ensureMultipart(r); err != nil {
		return nil, err
	}
	if r.MultipartForm == nil {
		return nil, nil
	}
	out := []*multipartFileHeader{}
	for _, files := range r.MultipartForm.File {
		for _, fh := range files {
			out = append(out, &multipartFileHeader{fh})
		}
	}
	return out, nil
}

func slashPath(p string) string { return filepath.ToSlash(p) }

type FileItem struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Type      string `json:"type"`
	Size      int64  `json:"size"`
	Extension string `json:"extension"`
	Mtime     int64  `json:"mtime"`
}

func fileItemOf(full, name string) FileItem {
	st, err := os.Stat(full)
	if err != nil {
		st, err = os.Lstat(full)
	}
	item := FileItem{Name: name, Path: slashPath(full), Type: "file", Extension: strings.TrimPrefix(filepath.Ext(name), "."), Mtime: 0}
	if err == nil {
		item.Mtime = st.ModTime().Unix()
		if st.IsDir() {
			item.Type = "dir"
			item.Size = 0
			item.Extension = ""
		} else {
			item.Size = st.Size()
		}
	}
	return item
}

func listRealDir(full string, showHidden bool) ([]FileItem, error) {
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	out := []FileItem{}
	for _, ent := range entries {
		if !showHidden && strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		out = append(out, fileItemOf(filepath.Join(full, ent.Name()), ent.Name()))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type == "dir"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (a *App) resolveFilePath(input string) string {
	root := a.fileRoot()
	raw := input
	if strings.TrimSpace(raw) == "" {
		raw = root
	}
	if strings.ContainsRune(raw, 0) {
		raw = root
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	return filepath.Clean(filepath.Join(root, raw))
}

func (a *App) fileManagerSettings() map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s := cloneMap(mapValue(a.state.Settings["file_manager_settings"]))
	if s == nil {
		return map[string]any{"show_hidden_files": false, "default_dir": slashPath(a.fileRoot())}
	}
	return s
}

func (a *App) includeHiddenFiles(r *http.Request) bool {
	if v := r.URL.Query().Get("show_hidden"); v != "" {
		return strings.EqualFold(v, "true") || v == "1"
	}
	return boolValue(a.fileManagerSettings()["show_hidden_files"], false)
}

func addPathToZip(zw *zip.Writer, full, base string) {
	st, err := os.Stat(full)
	if err != nil {
		return
	}
	if !st.IsDir() {
		if f, err := os.Open(full); err == nil {
			if w, err := zw.Create(base); err == nil {
				_, _ = io.Copy(w, f)
			}
			_ = f.Close()
		}
		return
	}
	var walk func(dir, rel string)
	walk = func(dir, rel string) {
		prefix := base
		if rel != "" {
			prefix = base + "/" + rel
		}
		entries, _ := os.ReadDir(dir)
		wrote := 0
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			child := filepath.Join(dir, ent.Name())
			childRel := ent.Name()
			if rel != "" {
				childRel = rel + "/" + ent.Name()
			}
			st, err := os.Stat(child)
			if err != nil {
				continue
			}
			wrote++
			if st.IsDir() {
				walk(child, childRel)
			} else {
				if f, err := os.Open(child); err == nil {
					if w, err := zw.Create(base + "/" + childRel); err == nil {
						_, _ = io.Copy(w, f)
					}
					_ = f.Close()
				}
			}
		}
		if wrote == 0 {
			_, _ = zw.Create(prefix + "/.keep")
		}
	}
	walk(full, "")
}

func isSubpathOrSame(parent, child string) bool {
	p := filepath.Clean(parent)
	c := filepath.Clean(child)
	if p == c {
		return true
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func copyPath(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer in.Close()
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		out, err := os.Create(dst)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		if err := copyPath(filepath.Join(src, ent.Name()), filepath.Join(dst, ent.Name())); err != nil {
			return err
		}
	}
	return nil
}

func uniqueSiblingName(existing []string, desired string) string {
	set := map[string]bool{}
	for _, n := range existing {
		set[n] = true
	}
	if !set[desired] {
		return desired
	}
	ext := filepath.Ext(desired)
	base := strings.TrimSuffix(desired, ext)
	for i := 1; i < 10000; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if !set[cand] {
			return cand
		}
	}
	return fmt.Sprintf("%s-%s%s", base, randomHex(2), ext)
}

func safeZipRel(rel string) string {
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimLeft(rel, "/")
	if rel == "" || (len(rel) >= 2 && rel[1] == ':' && ((rel[0] >= 'a' && rel[0] <= 'z') || (rel[0] >= 'A' && rel[0] <= 'Z'))) {
		return ""
	}
	rel = path.Clean(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

func (a *App) registerFiles(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/finder/initial_dirs", func(w http.ResponseWriter, r *http.Request) {
		files, err := listRealDir(a.fileRoot(), a.includeHiddenFiles(r))
		if err != nil {
			files = []FileItem{}
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"files": files, "segments": []map[string]any{{"name": "根目录", "path": "/"}}}, "success": true})
	})
	mux.HandleFunc("GET /api/v1/finder/listfile", func(w http.ResponseWriter, r *http.Request) {
		full := a.resolveFilePath(r.URL.Query().Get("path"))
		st, err := os.Stat(full)
		if err != nil {
			writeFail(w, 404, "路径不存在")
			return
		}
		if !st.IsDir() {
			writeFail(w, 400, "目标不是文件夹")
			return
		}
		items, err := listRealDir(full, a.includeHiddenFiles(r))
		if err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, items)
	})
	mux.HandleFunc("GET /api/v1/finder/settings", func(w http.ResponseWriter, r *http.Request) {
		writeOK(w, map[string]any{"show_hidden_files": boolValue(a.fileManagerSettings()["show_hidden_files"], false)}, "获取成功")
	})
	mux.HandleFunc("POST /api/v1/finder/settings", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		a.mu.Lock()
		fm := mapValue(a.state.Settings["file_manager_settings"])
		if fm == nil {
			fm = map[string]any{"show_hidden_files": false, "default_dir": slashPath(a.fileRoot())}
			a.state.Settings["file_manager_settings"] = fm
		}
		if v, ok := b["show_hidden_files"]; ok {
			fm["show_hidden_files"] = boolValue(v, false)
		}
		_ = a.saveLocked()
		a.mu.Unlock()
		writeJSON(w, 200, map[string]any{"message": "保存成功", "success": true})
	})
	mux.HandleFunc("GET /api/v1/finder/default_dir", func(w http.ResponseWriter, r *http.Request) {
		dir := firstNonEmpty(stringValue(a.fileManagerSettings()["default_dir"]), slashPath(a.fileRoot()))
		writeOK(w, map[string]any{"default_dir": dir}, "获取成功")
	})
	mux.HandleFunc("POST /api/v1/finder/default_dir", func(w http.ResponseWriter, r *http.Request) {
		dir := stringValue(readBodyMap(r)["default_dir"])
		if dir == "" {
			writeFail(w, 400, "目录不能为空")
			return
		}
		full := a.resolveFilePath(dir)
		st, err := os.Stat(full)
		if err != nil || !st.IsDir() {
			writeFail(w, 400, "目录不存在")
			return
		}
		a.mu.Lock()
		fm := mapValue(a.state.Settings["file_manager_settings"])
		if fm == nil {
			fm = map[string]any{}
			a.state.Settings["file_manager_settings"] = fm
		}
		fm["default_dir"] = slashPath(full)
		_ = a.saveLocked()
		a.mu.Unlock()
		writeJSON(w, 200, map[string]any{"message": "配置保存成功", "success": true})
	})
	mux.HandleFunc("GET /api/v1/finder/mkdir", func(w http.ResponseWriter, r *http.Request) {
		full := a.resolveFilePath(r.URL.Query().Get("path"))
		if err := os.MkdirAll(full, 0o755); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"message": "创建成功", "success": true})
	})
	mux.HandleFunc("POST /api/v1/finder/upload", func(w http.ResponseWriter, r *http.Request) {
		fh, err := firstUploadedFile(r)
		if err != nil || fh == nil {
			writeFail(w, 400, "请选择要上传的文件")
			return
		}
		target := r.FormValue("target_path")
		if target == "" {
			target = r.FormValue("path")
		}
		full := a.resolveFilePath(target)
		baseName := filepath.Base(strings.ReplaceAll(fh.Filename, "\\", "/"))
		if st, err := os.Stat(full); err == nil && st.IsDir() {
			if baseName == "" || baseName == "." || baseName == ".." || baseName == "/" {
				writeFail(w, 400, "无效的文件名")
				return
			}
			full = filepath.Join(full, baseName)
		} else if strings.HasSuffix(target, "/") || strings.HasSuffix(target, "\\") {
			if baseName == "" || baseName == "." || baseName == ".." || baseName == "/" {
				writeFail(w, 400, "无效的文件名")
				return
			}
			if err := os.MkdirAll(full, 0o755); err != nil {
				writeFail(w, 500, err.Error())
				return
			}
			full = filepath.Join(full, baseName)
		}
		if err := saveUploadedFile(fh, full); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		st, _ := os.Stat(full)
		size := int64(0)
		if st != nil {
			size = st.Size()
		}
		writeOK(w, map[string]any{"path": slashPath(full), "size": size}, "上传成功")
	})
	mux.HandleFunc("POST /api/v1/finder/upload-folder-package", func(w http.ResponseWriter, r *http.Request) {
		fh, err := firstUploadedFile(r)
		if err != nil || fh == nil {
			writeFail(w, 400, "请选择要上传的文件夹压缩包")
			return
		}
		target := a.resolveFilePath(r.FormValue("target_path"))
		rawFolder := strings.TrimSpace(r.FormValue("folder_name"))
		var folder string
		if rawFolder != "" {
			folder = filepath.Base(strings.ReplaceAll(rawFolder, "\\", "/"))
			if folder == "" || folder == "." || folder == ".." || folder == "/" {
				writeFail(w, 400, "无效的文件夹名称")
				return
			}
		} else {
			base := filepath.Base(strings.ReplaceAll(fh.Filename, "\\", "/"))
			folder = strings.TrimSuffix(base, filepath.Ext(base))
			if folder == "" || folder == "." || folder == ".." || folder == "/" {
				folder = "folder"
			}
		}
		dest := filepath.Join(target, folder)
		if err := os.MkdirAll(dest, 0o755); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		data, err := fh.readAll()
		if err != nil {
			writeFail(w, 400, "读取上传文件失败: "+err.Error())
			return
		}
		if len(data) < 4 || data[0] != 0x50 || data[1] != 0x4b {
			fileBase := filepath.Base(strings.ReplaceAll(fh.Filename, "\\", "/"))
			if fileBase == "" || fileBase == "." || fileBase == ".." || fileBase == "/" {
				fileBase = "file"
			}
			p := filepath.Join(dest, fileBase)
			if err := os.WriteFile(p, data, 0o644); err != nil {
				writeFail(w, 500, err.Error())
				return
			}
			writeOK(w, map[string]any{"path": slashPath(p), "size": len(data)}, "上传成功")
			return
		}
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			writeFail(w, 400, "压缩包无法解析: "+err.Error())
			return
		}
		count := 0
		for _, f := range zr.File {
			rel := safeZipRel(f.Name)
			if rel == "" {
				continue
			}
			out := filepath.Join(dest, filepath.FromSlash(rel))
			if !strings.HasPrefix(out, dest+string(os.PathSeparator)) && out != dest {
				continue
			}
			if f.FileInfo().IsDir() {
				_ = os.MkdirAll(out, 0o755)
				continue
			}
			_ = os.MkdirAll(filepath.Dir(out), 0o755)
			if rc, err := f.Open(); err == nil {
				if of, err := os.Create(out); err == nil {
					_, _ = io.Copy(of, io.LimitReader(rc, 512<<20))
					_ = of.Close()
					count++
				}
				_ = rc.Close()
			}
		}
		writeOK(w, map[string]any{"path": slashPath(dest), "files": count}, "上传成功")
	})
	mux.HandleFunc("GET /api/v1/finder/readfile", func(w http.ResponseWriter, r *http.Request) {
		full := a.resolveFilePath(r.URL.Query().Get("path"))
		st, err := os.Stat(full)
		if err != nil || st.IsDir() {
			writeFail(w, 404, "文件不存在")
			return
		}
		if st.Size() > 32<<20 {
			writeFail(w, 413, "文件过大，无法在线编辑")
			return
		}
		data, err := os.ReadFile(full)
		if err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"content": string(data)})
	})
	mux.HandleFunc("POST /api/v1/finder/writefile", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		full := a.resolveFilePath(stringValue(b["path"]))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(stringValue(b["content"])), 0o644); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"message": "保存成功", "success": true})
	})
	mux.HandleFunc("GET /api/v1/finder/preview", func(w http.ResponseWriter, r *http.Request) {
		full := a.resolveFilePath(r.URL.Query().Get("path"))
		st, err := os.Stat(full)
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		if ct := mime.TypeByExtension(filepath.Ext(full)); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.Header().Set("Cache-Control", "private, max-age=60")
		http.ServeFile(w, r, full)
	})
	mux.HandleFunc("GET /api/v1/finder/download", func(w http.ResponseWriter, r *http.Request) {
		full := a.resolveFilePath(r.URL.Query().Get("path"))
		st, err := os.Stat(full)
		if err != nil {
			writeFail(w, 404, "路径不存在")
			return
		}
		base := filepath.Base(full)
		if !st.IsDir() {
			w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(base))
			http.ServeFile(w, r, full)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(base)+".zip")
		w.WriteHeader(200)
		zw := zip.NewWriter(w)
		addPathToZip(zw, full, base)
		_ = zw.Close()
	})
	mux.HandleFunc("POST /api/v1/finder/download-batch", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		paths := stringSlice(b["paths"])
		if len(paths) == 0 {
			writeFail(w, 400, "请选择要下载的文件")
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="dockwer_files_%d.zip"`, os.Getpid()))
		w.WriteHeader(200)
		zw := zip.NewWriter(w)
		used := map[string]bool{}
		for _, p := range paths {
			full := a.resolveFilePath(p)
			if _, err := os.Stat(full); err != nil {
				continue
			}
			base := uniqueSiblingName(mapKeys(used), filepath.Base(full))
			if base == "" {
				base = "file"
			}
			used[base] = true
			addPathToZip(zw, full, base)
		}
		_ = zw.Close()
	})
	mux.HandleFunc("GET /api/v1/finder/rename", func(w http.ResponseWriter, r *http.Request) {
		full := a.resolveFilePath(r.URL.Query().Get("path"))
		newName := strings.TrimSpace(r.URL.Query().Get("new_name"))
		if newName == "" || newName == "." || newName == ".." || strings.ContainsAny(newName, `/\`) {
			writeFail(w, 400, "无效的新名称")
			return
		}
		if _, err := os.Stat(full); err != nil {
			writeFail(w, 404, "路径不存在")
			return
		}
		dest := filepath.Join(filepath.Dir(full), newName)
		if _, err := os.Stat(dest); err == nil {
			writeFail(w, 409, "目标名称已存在")
			return
		}
		if err := os.Rename(full, dest); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"message": "重命名成功", "success": true})
	})
	mux.HandleFunc("GET /api/v1/finder/delete", func(w http.ResponseWriter, r *http.Request) {
		full := a.resolveFilePath(r.URL.Query().Get("path"))
		if full == a.fileRoot() || filepath.Dir(full) == full {
			writeFail(w, 400, "不能删除根目录")
			return
		}
		if _, err := os.Stat(full); err != nil {
			writeFail(w, 404, "路径不存在")
			return
		}
		if err := os.RemoveAll(full); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"message": "删除成功", "success": true})
	})
	mux.HandleFunc("POST /api/v1/finder/paste", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		src := a.resolveFilePath(stringValue(b["source_path"]))
		rawTarget := stringValue(b["target_path"])
		target := a.resolveFilePath(rawTarget)
		op := strings.ToLower(firstNonEmpty(stringValue(b["operation"]), "copy"))
		stSrc, err := os.Stat(src)
		if err != nil {
			writeFail(w, 404, "源路径不存在")
			return
		}
		isDirTarget := false
		if st, err := os.Stat(target); err == nil && st.IsDir() {
			isDirTarget = true
		} else if strings.HasSuffix(rawTarget, "/") || strings.HasSuffix(rawTarget, "\\") {
			isDirTarget = true
		}
		destDir := filepath.Dir(target)
		if isDirTarget {
			destDir = target
			target = filepath.Join(target, filepath.Base(src))
		}
		if stSrc.IsDir() {
			realSrc, err1 := filepath.EvalSymlinks(src)
			realDir, err2 := filepath.EvalSymlinks(destDir)
			if (err1 == nil && err2 == nil && isSubpathOrSame(realSrc, realDir)) || isSubpathOrSame(src, destDir) {
				writeFail(w, 400, "不能将文件夹粘贴到自身或其子目录中")
				return
			}
		}
		if target == src {
			if op == "cut" || op == "move" {
				writeFail(w, 400, "源路径和目标路径相同")
				return
			}
		}
		if _, err := os.Stat(target); err == nil {
			if op == "cut" || op == "move" {
				writeFail(w, 409, "目标路径已存在")
				return
			}
			entries, _ := os.ReadDir(filepath.Dir(target))
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			target = filepath.Join(filepath.Dir(target), uniqueSiblingName(names, filepath.Base(target)))
		}
		_ = os.MkdirAll(destDir, 0o755)
		if op == "cut" || op == "move" {
			if err := os.Rename(src, target); err != nil {
				if err := copyPath(src, target); err != nil {
					writeFail(w, 500, err.Error())
					return
				}
				_ = os.RemoveAll(src)
			}
		} else {
			if err := copyPath(src, target); err != nil {
				writeFail(w, 500, err.Error())
				return
			}
		}
		writeJSON(w, 200, map[string]any{"message": "操作成功", "success": true})
	})
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
