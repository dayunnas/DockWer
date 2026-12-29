package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func (a *App) taskJSON(w http.ResponseWriter, id string) {
	pub, ok := a.tasks.Public(id)
	if !ok {
		writeJSON(w, 404, map[string]any{"data": nil, "message": "任务不存在", "success": false})
		return
	}
	msg := stringValue(pub["message"])
	writeJSON(w, 200, map[string]any{"data": pub, "message": msg, "success": true})
}

func (a *App) registerDocker(mux *http.ServeMux) {
	// ---------------- containers ----------------
	mux.HandleFunc("POST /api/v1/containers/stats/batch", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		data := a.statsBatch(r.Context(), stringSlice(b["container_ids"]))
		writeOK(w, data, "获取统计信息成功")
	})
	mux.HandleFunc("GET /api/v1/tasks/{id}", func(w http.ResponseWriter, r *http.Request) { a.taskJSON(w, r.PathValue("id")) })
	mux.HandleFunc("GET /api/v1/tasks/{id}/stream", func(w http.ResponseWriter, r *http.Request) { a.tasks.StreamSSE(w, r, r.PathValue("id")) })
	mux.HandleFunc("GET /api/v1/containers/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		rest := r.PathValue("rest")
		parts := strings.Split(rest, "/")
		switch {
		case rest == "list":
			data, err := a.listContainers(r.Context(), r.URL.Query().Get("all") != "false")
			if err != nil {
				writeErr(w, err)
				return
			}
			writeOK(w, data, "获取容器列表成功")
		case len(parts) == 2 && parts[0] == "tasks":
			a.taskJSON(w, parts[1])
		case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "stream":
			a.tasks.StreamSSE(w, r, parts[1])
		case len(parts) == 2 && parts[1] == "to-compose":
			_, inspect, err := a.resolveContainer(r.Context(), parts[0])
			if err != nil {
				writeErr(w, err)
				return
			}
			writeOK(w, a.containerToCompose(inspect), "转换成功")
		case len(parts) == 1:
			_, inspect, err := a.resolveContainer(r.Context(), parts[0])
			if err != nil {
				writeErr(w, err)
				return
			}
			writeOK(w, inspect, "获取容器详情成功")
		default:
			writeFail(w, 404, "接口不存在")
		}
	})

	mux.HandleFunc("POST /api/v1/containers/batch", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		ids := stringSlice(b["container_ids"])
		action := stringValue(b["action"])
		removeImage := boolValue(b["remove_image"], false)
		if len(ids) == 0 {
			writeFail(w, 400, "请先选择容器")
			return
		}
		valid := map[string]bool{"start": true, "stop": true, "restart": true, "pause": true, "unpause": true, "kill": true, "remove": true, "delete": true}
		if !valid[action] {
			writeFail(w, 400, "不支持的操作: "+action)
			return
		}
		success, failed := []map[string]any{}, []map[string]any{}
		for _, id := range ids {
			var err error
			if action == "remove" || action == "delete" {
				_, err = a.removeContainer(r.Context(), id, false, removeImage)
			} else {
				err = a.docker.ContainerAction(r.Context(), id, action)
			}
			if err != nil {
				failed = append(failed, map[string]any{"id": id, "error": err.Error()})
			} else {
				success = append(success, map[string]any{"id": id})
			}
		}
		_, _ = a.syncContainers(r.Context())
		verbs := map[string]string{"start": "启动", "stop": "停止", "restart": "重启", "pause": "暂停", "unpause": "恢复", "kill": "终止", "remove": "删除", "delete": "删除"}
		verb := verbs[action]
		msg := fmt.Sprintf("成功%s %d 个容器", verb, len(success))
		if len(success) == 0 {
			msg = fmt.Sprintf("操作失败，所有容器%s均失败", verb)
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"success": success, "failed": failed, "total": len(ids)}, "message": msg, "success": len(success) > 0})
	})
	mux.HandleFunc("POST /api/v1/containers/by-name/{name}/action", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.PathValue("name"), "/")
		action := stringValue(readBodyMap(r)["action"])
		if err := a.docker.ContainerAction(r.Context(), name, action); err != nil {
			writeErr(w, err)
			return
		}
		verbs := map[string]string{"start": "启动", "stop": "停止", "restart": "重启", "pause": "暂停", "unpause": "恢复", "kill": "终止"}
		writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": "容器" + firstNonEmpty(verbs[action], action) + "成功", "success": true})
	})
	mux.HandleFunc("POST /api/v1/containers/create-from-docker-run", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		task, err := a.startDockerRunTask(stringValue(b["docker_run_command"]))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"task_id": task.ID}, "容器创建任务已提交")
	})
	mux.HandleFunc("POST /api/v1/containers", func(w http.ResponseWriter, r *http.Request) {
		card, err := a.createContainerFromSpec(r.Context(), readBodyMap(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"data": card, "message": "容器创建成功", "success": true})
	})
	mux.HandleFunc("POST /api/v1/containers/{id}/action", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		action := stringValue(readBodyMap(r)["action"])
		if err := a.docker.ContainerAction(r.Context(), id, action); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": "容器" + action + "成功", "success": true})
	})
	mux.HandleFunc("POST /api/v1/containers/{id}/update", func(w http.ResponseWriter, r *http.Request) {
		task, err := a.startContainerUpdateTask(r.Context(), r.PathValue("id"), readBodyMap(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"task_id": task.ID}, "更新任务已提交")
	})
	mux.HandleFunc("POST /api/v1/containers/{id}/settings", func(w http.ResponseWriter, r *http.Request) {
		res, err := a.updateContainerSettings(r.Context(), r.PathValue("id"), readBodyMap(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, res, "设置保存成功")
	})
	mux.HandleFunc("DELETE /api/v1/containers/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, err := a.removeContainer(r.Context(), r.PathValue("id"), queryBool(r, "force", true), queryBool(r, "remove_image", false))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": "容器删除成功", "success": true})
	})

	// ---------------- compose ----------------
	mux.HandleFunc("GET /api/v1/compose/list", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.composeList(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, data, "获取 Compose 项目列表成功")
	})
	mux.HandleFunc("GET /api/v1/compose/backup", func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		// Back up only Compose definitions and .env files. Stack roots can
		// contain multi-gigabyte bind-mounted data directories; recursively
		// zipping the whole root would block the request for minutes.
		addFile := func(rel, path string) {
			f, e := os.Open(path)
			if e != nil {
				return
			}
			if wtr, e := zw.Create(strings.ReplaceAll(filepath.ToSlash(rel), "\\", "/")); e == nil {
				_, _ = io.Copy(wtr, f)
			}
			_ = f.Close()
		}
		seen := map[string]bool{}
		for _, root := range a.composeRoots() {
			entries, err := os.ReadDir(root)
			if err != nil {
				continue
			}
			for _, ent := range entries {
				if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") || seen[ent.Name()] {
					continue
				}
				dir := filepath.Join(root, ent.Name())
				file := a.projectFile(dir, a.composeFilename())
				if file == "" {
					continue
				}
				seen[ent.Name()] = true
				addFile(ent.Name()+"/"+filepath.Base(file), file)
				envFile := filepath.Join(dir, ".env")
				if _, err := os.Stat(envFile); err == nil {
					addFile(ent.Name()+"/.env", envFile)
				}
			}
		}
		if p := a.composePublicEnvPath(); fileExists(p) {
			addFile("public.env", p)
		}
		_ = zw.Close()
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="dockwer_compose_backup.zip"`)
		w.WriteHeader(200)
		_, _ = w.Write(buf.Bytes())
	})
	mux.HandleFunc("GET /api/v1/compose/public-env", func(w http.ResponseWriter, r *http.Request) {
		writeOK(w, map[string]any{"content": a.getPublicEnv()}, "获取公共环境变量成功")
	})
	mux.HandleFunc("POST /api/v1/compose/public-env", func(w http.ResponseWriter, r *http.Request) {
		if err := os.WriteFile(a.composePublicEnvPath(), []byte(stringValue(readBodyMap(r)["content"])), 0o644); err != nil {
			writeFail(w, 500, err.Error())
			return
		}
		writeMsg(w, "公共环境变量文件更新成功")
	})
	mux.HandleFunc("POST /api/v1/compose/env-replace/preview", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.envReplacePreview(stringSlice(readBodyMap(r)["project_names"]))
		if err != nil {
			writeErr(w, err)
			return
		}
		msg := "没有找到可替换的内容"
		if len(data) > 0 {
			msg = fmt.Sprintf("成功找到 %d 个可替换的项目", len(data))
		}
		writeJSON(w, 200, map[string]any{"data": data, "message": msg, "success": true})
	})
	mux.HandleFunc("POST /api/v1/compose/env-replace/execute", func(w http.ResponseWriter, r *http.Request) {
		projects, _, err := a.envReplaceExecute(stringSlice(readBodyMap(r)["project_names"]))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeMsg(w, fmt.Sprintf("成功替换 %d 个项目的环境变量", projects))
	})
	mux.HandleFunc("POST /api/v1/compose/create", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.createComposeProject(readBodyMap(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, data, "项目创建成功")
	})
	mux.HandleFunc("POST /api/v1/compose/batch", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		names := stringSlice(b["project_names"])
		action := stringValue(b["action"])
		deleteFolder := boolValue(b["delete_project_folder"], false)
		if len(names) == 0 {
			writeFail(w, 400, "请先选择项目")
			return
		}
		success, failed, taskIDs := []map[string]any{}, []map[string]any{}, []string{}
		verbs := map[string]string{"start": "启动", "stop": "停止", "restart": "重启", "update": "更新", "delete": "删除"}
		if action == "delete" {
			for _, name := range names {
				if err := a.removeComposeProject(r.Context(), name, deleteFolder); err != nil {
					failed = append(failed, map[string]any{"name": name, "error": err.Error()})
				} else {
					success = append(success, map[string]any{"name": name})
				}
			}
		} else if action == "start" || action == "stop" || action == "restart" || action == "update" {
			for _, name := range names {
				task, err := a.enqueueComposeTask(name, action, false)
				if err != nil {
					failed = append(failed, map[string]any{"name": name, "error": err.Error()})
				} else {
					success = append(success, map[string]any{"name": name, "task_id": task.ID})
					taskIDs = append(taskIDs, task.ID)
				}
			}
		} else {
			writeFail(w, 400, "不支持的操作: "+action)
			return
		}
		_, _ = a.syncContainers(r.Context())
		msg := fmt.Sprintf("成功%s %d 个项目", verbs[action], len(success))
		if len(success) == 0 {
			msg = fmt.Sprintf("操作失败，所有项目%s均失败", verbs[action])
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"success": success, "failed": failed, "task_ids": taskIDs, "total": len(names)}, "message": msg, "success": len(success) > 0})
	})
	for _, action := range []string{"start", "stop", "restart", "update"} {
		act := action
		mux.HandleFunc("POST /api/v1/compose/{name}/"+act, func(w http.ResponseWriter, r *http.Request) {
			task, err := a.enqueueComposeTask(r.PathValue("name"), act, queryBool(r, "force_rebuild", false))
			if err != nil {
				writeErr(w, err)
				return
			}
			writeOK(w, map[string]any{"task_id": task.ID}, "任务已提交")
		})
	}
	mux.HandleFunc("POST /api/v1/compose/{name}/config", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.updateComposeConfig(r.PathValue("name"), readBodyMap(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, data, "配置更新成功")
	})
	mux.HandleFunc("POST /api/v1/compose/{name}/env", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		data, err := a.updateComposeEnv(r.PathValue("name"), stringValue(b["env_content"]))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, data, "环境变量更新成功")
	})
	mux.HandleFunc("POST /api/v1/compose/{name}/settings", func(w http.ResponseWriter, r *http.Request) {
		if err := a.setComposeIcon(r.PathValue("name"), readBodyMap(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeMsg(w, "图标设置更新成功")
	})
	mux.HandleFunc("GET /api/v1/compose/{name}/env-variables", func(w http.ResponseWriter, r *http.Request) {
		vars, err := a.composeEnvVariables(r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"variables": vars}, "获取环境变量成功")
	})
	mux.HandleFunc("GET /api/v1/compose/{name}", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.composeDetail(r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, data, "获取项目详情成功")
	})
	mux.HandleFunc("DELETE /api/v1/compose/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := a.removeComposeProject(r.Context(), r.PathValue("name"), queryBool(r, "delete_project_folder", false)); err != nil {
			writeErr(w, err)
			return
		}
		_, _ = a.syncContainers(r.Context())
		writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": "项目删除成功", "success": true})
	})

	// ---------------- images ----------------
	mux.HandleFunc("GET /api/v1/images/list", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.listImages(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, data, "获取镜像列表成功")
	})
	mux.HandleFunc("POST /api/v1/images/pull", func(w http.ResponseWriter, r *http.Request) {
		task, err := a.startImagePullTask(stringValue(readBodyMap(r)["image_ref"]))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"task_id": task.ID}, "开始拉取镜像")
	})
	mux.HandleFunc("POST /api/v1/images/batch-delete", func(w http.ResponseWriter, r *http.Request) {
		var raw any
		_ = json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&raw)
		ids := []string{}
		if arr, ok := raw.([]any); ok {
			for _, v := range arr {
				if s, ok := v.(string); ok {
					ids = append(ids, s)
				}
			}
		} else if m, ok := raw.(map[string]any); ok {
			ids = stringSlice(m["image_ids"])
			if len(ids) == 0 {
				ids = stringSlice(m["ids"])
			}
		}
		force := queryBool(r, "force", false)
		successCount := 0
		failed := []map[string]any{}
		for _, id := range ids {
			ok, err := a.removeImage(r.Context(), id, force)
			if err != nil {
				failed = append(failed, map[string]any{"id": id, "error": err.Error()})
			} else if !ok {
				failed = append(failed, map[string]any{"id": id, "error": "镜像正在被容器使用，无法删除。如需强制删除，请勾选强制删除选项。"})
			} else {
				successCount++
			}
		}
		msg := any("未删除任何镜像")
		if len(failed) > 0 {
			msg = failed[0]["error"]
		}
		if successCount > 0 {
			msg = fmt.Sprintf("成功删除 %d 个镜像", successCount)
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"fail_count": len(failed), "failed_images": failed, "success_count": successCount}, "message": msg, "success": successCount > 0})
	})
	mux.HandleFunc("POST /api/v1/images/prune", func(w http.ResponseWriter, r *http.Request) {
		all := r.URL.Query().Get("prune_type") == "" || r.URL.Query().Get("prune_type") == "all"
		deleted, reclaimed, err := a.docker.PruneImages(r.Context(), all)
		if err != nil {
			writeErr(w, err)
			return
		}
		data := map[string]any{"ImagesDeleted": deleted, "deleted_count": len(deleted), "space_reclaimed": reclaimed}
		writeOK(w, data, fmt.Sprintf("清理成功，删除了 %d 个镜像，释放了 %s 空间", len(deleted), humanBytes(reclaimed)))
	})
	mux.HandleFunc("DELETE /api/v1/images/{id}", func(w http.ResponseWriter, r *http.Request) {
		ok, err := a.removeImage(r.Context(), r.PathValue("id"), queryBool(r, "force", false))
		if err != nil {
			writeErr(w, err)
			return
		}
		if !ok {
			writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": "镜像正在被容器使用，无法删除。如需强制删除，请勾选强制删除选项。", "success": false})
			return
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": "镜像删除成功", "success": true})
	})

	// ---------------- networks ----------------
	mux.HandleFunc("GET /api/v1/networks/list", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.listNetworks(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, data, "获取网络列表成功")
	})
	mux.HandleFunc("POST /api/v1/networks/create", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		name := strings.TrimSpace(stringValue(b["name"]))
		if name == "" {
			writeFail(w, 400, "请输入网络名称")
			return
		}
		body := map[string]any{
			"Name": name, "Driver": firstNonEmpty(stringValue(b["driver"]), "bridge"), "CheckDuplicate": true,
			"Internal": boolValue(b["internal"], false), "Attachable": true, "Options": b["options"], "Labels": b["labels"],
		}
		if boolValue(b["ipv6"], false) {
			body["EnableIPv6"] = true
		}
		if subnet := stringValue(b["subnet"]); subnet != "" || stringValue(b["gateway"]) != "" {
			cfg := map[string]any{}
			if subnet != "" {
				cfg["Subnet"] = subnet
			}
			if gw := stringValue(b["gateway"]); gw != "" {
				cfg["Gateway"] = gw
			}
			body["IPAM"] = map[string]any{"Driver": "default", "Config": []any{cfg}}
		}
		id, err := a.docker.CreateNetwork(r.Context(), body)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"id": id}, "网络创建成功")
	})
	mux.HandleFunc("POST /api/v1/networks/batch", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		ids := stringSlice(b["network_ids"])
		action := stringValue(b["action"])
		if len(ids) == 0 {
			writeFail(w, 400, "请先选择网络")
			return
		}
		success, failed := []string{}, []map[string]any{}
		for _, id := range ids {
			if action != "delete" && action != "remove" {
				failed = append(failed, map[string]any{"id": id, "error": "不支持的操作: " + action})
				continue
			}
			if err := a.removeNetwork(r.Context(), id); err != nil {
				failed = append(failed, map[string]any{"id": id, "error": err.Error()})
			} else {
				success = append(success, id)
			}
		}
		msg := fmt.Sprintf("成功删除 %d 个网络", len(success))
		if len(success) == 0 {
			msg = "操作失败，所有网络操作均失败"
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"failed": failed, "success": success, "total": len(ids)}, "message": msg, "success": len(success) > 0})
	})
	mux.HandleFunc("GET /api/v1/networks/{id}", func(w http.ResponseWriter, r *http.Request) {
		n, err := a.docker.InspectNetwork(r.Context(), r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		shape := networkShape(n)
		shape.Options = n.Options
		writeOK(w, shape, "获取网络详情成功")
	})
	mux.HandleFunc("DELETE /api/v1/networks/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := a.removeNetwork(r.Context(), r.PathValue("id")); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": "网络删除成功", "success": true})
	})

	// ---------------- volumes ----------------
	mux.HandleFunc("GET /api/v1/volumes/list", func(w http.ResponseWriter, r *http.Request) {
		data, err := a.listVolumes(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, data, "获取卷列表成功")
	})
	mux.HandleFunc("POST /api/v1/volumes/create", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		name := strings.TrimSpace(stringValue(b["name"]))
		if name == "" {
			writeJSON(w, 200, map[string]any{"data": nil, "message": "创建卷失败: 创建卷失败: 请输入卷名称", "success": false})
			return
		}
		body := map[string]any{"Name": name, "Driver": firstNonEmpty(stringValue(b["driver"]), "local")}
		if opts := mapValue(firstNonNil(b["options"], b["driverOpts"])); opts != nil {
			body["DriverOpts"] = opts
		}
		if labels := mapValue(b["labels"]); labels != nil {
			body["Labels"] = labels
		}
		v, err := a.docker.CreateVolume(r.Context(), body)
		if err != nil {
			writeJSON(w, 200, map[string]any{"data": nil, "message": "创建卷失败: 创建卷失败: " + err.Error(), "success": false})
			return
		}
		writeOK(w, map[string]any{"id": v.Name, "name": v.Name, "driver": v.Driver, "mountpoint": v.Mountpoint}, "卷创建成功")
	})
	mux.HandleFunc("POST /api/v1/volumes/batch", func(w http.ResponseWriter, r *http.Request) {
		b := readBodyMap(r)
		ids := stringSlice(b["volume_ids"])
		action := stringValue(b["action"])
		force := boolValue(b["force"], false)
		if len(ids) == 0 {
			writeFail(w, 400, "请先选择卷")
			return
		}
		success, failed := []string{}, []map[string]any{}
		for _, id := range ids {
			if action != "delete" && action != "remove" {
				failed = append(failed, map[string]any{"id": id, "error": "不支持的操作: " + action})
				continue
			}
			if err := a.docker.RemoveVolume(r.Context(), id, force); err != nil {
				failed = append(failed, map[string]any{"id": id, "error": err.Error()})
			} else {
				success = append(success, id)
			}
		}
		msg := fmt.Sprintf("成功删除 %d 个卷", len(success))
		if len(success) == 0 {
			msg = "操作失败，所有卷操作均失败"
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"failed": failed, "success": success, "total": len(ids)}, "message": msg, "success": len(success) > 0})
	})
	mux.HandleFunc("POST /api/v1/volumes/prune", func(w http.ResponseWriter, r *http.Request) {
		count, reclaimed, err := a.pruneVolumes(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		data := map[string]any{"space_reclaimed": reclaimed, "volumes_deleted": count}
		writeOK(w, data, fmt.Sprintf("成功清理 %d 个未使用的卷，回收空间 %d 字节", count, reclaimed))
	})
	mux.HandleFunc("GET /api/v1/volumes/{id}", func(w http.ResponseWriter, r *http.Request) {
		item, err := a.inspectVolume(r.Context(), r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, item, "获取卷详情成功")
	})
	mux.HandleFunc("DELETE /api/v1/volumes/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := a.docker.RemoveVolume(r.Context(), r.PathValue("id"), queryBool(r, "force", false)); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{}, "message": "卷删除成功", "success": true})
	})
}

var _ = sort.Strings
var _ = strconv.Itoa
