package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// 只交换界面确认过的相邻项，避免配置被外部修改后移动到错误位置。
func (a *App) SwapAdjacent(first, second string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, l, err := a.load()
	if err != nil {
		return err
	}
	if err := swapAdjacent(p, l, first, second); err != nil {
		return err
	}
	return a.save(p)
}

func swapAdjacent(p profile, l Library, first, second string) error {
	for i, m := range l.Mods {
		if m.Order < 2 || m.Path != second || l.Mods[i-1].Path != first || first == second {
			continue
		}
		entries := p[m.Kind].([]any)
		j := m.Order - 1
		entries[j-1], entries[j] = entries[j], entries[j-1]
		return nil
	}
	return errors.New("两项不再相邻或类型不同，请刷新配置后重试。")
}

// 启用时和启动前共用同一套互斥规则。普通同路径资源只提示，不阻止启动。
func exclusiveKey(m Mod) (string, error) {
	if m.Kind == "natives" {
		return strings.ToLower(m.Name), nil
	}
	_, err := os.Stat(filepath.Join(m.Path, "regulation.bin"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return "regulation.bin", err
}

func blockingIssues(p profile, l Library) []string {
	var issues []string
	owners := map[string]string{}
	for _, m := range l.Mods {
		if !m.Enabled {
			continue
		}
		if m.Problem != "" {
			issues = append(issues, m.Name+"："+m.Problem)
			continue
		}
		key, err := exclusiveKey(m)
		if err != nil {
			issues = append(issues, err.Error())
		} else if key != "" {
			if prior, ok := owners[key]; ok {
				issues = append(issues, fmt.Sprintf("%s 重复加载，请停用其中一项：%s、%s", key, prior, m.Path))
			}
			owners[key] = m.Path
		}
	}
	for _, kind := range []string{"natives", "packages"} {
		entries, _ := p[kind].([]any)
		issues = append(issues, dependencyIssues(kind, entries)...)
	}
	return issues
}

// ME3 的 DLL 以文件名标识，资源包使用显式 ID，未指定时用路径。这里只校验，不重排。
func dependencyIssues(kind string, entries []any) []string {
	var issues []string
	ids := make([]string, len(entries))
	index := map[string]int{}
	early := make([]bool, len(entries))
	for i, raw := range entries {
		entry := raw.(map[string]any)
		if entry["enabled"] == false {
			continue
		}
		path := entry["path"].(string)
		id := filepath.Base(path)
		if kind == "packages" {
			id = path
			if name, ok := entry["id"].(string); ok {
				id = name
			}
			if id == "" {
				issues = append(issues, "资源包 ID 为空："+path)
				continue
			}
			if _, exists := index[id]; exists {
				issues = append(issues, "资源包 ID 重复："+id)
			}
		} else {
			early[i], _ = entry["load_early"].(bool)
		}
		ids[i], index[id] = id, i
	}
	edges := make([][]int, len(entries))
	for i, id := range ids {
		if id == "" {
			continue
		}
		entry := entries[i].(map[string]any)
		for _, key := range []string{"load_before", "load_after"} {
			deps, ok := entry[key].([]any)
			if !ok && entry[key] != nil {
				issues = append(issues, id+" 的 "+key+" 格式错误")
			}
			for _, raw := range deps {
				dep, _ := raw.(map[string]any)
				target, _ := dep["id"].(string)
				j, exists := index[target]
				if target == "" {
					issues = append(issues, id+" 的 "+key+" 缺少依赖 ID")
					continue
				}
				if !exists {
					if dep["optional"] != true {
						issues = append(issues, id+" 需要 "+target+"，请安装并启用依赖，或停用该模组。")
					}
					continue
				}
				from, to := i, j
				if key == "load_after" {
					from, to = j, i
				}
				if !early[from] && early[to] {
					issues = append(issues, ids[to]+" 要求提前加载，但又必须晚于 "+ids[from])
				}
				edges[from] = append(edges[from], to)
			}
		}
	}
	visiting, visited := make([]bool, len(ids)), make([]bool, len(ids))
	var visit func(int)
	visit = func(i int) {
		if visited[i] {
			return
		}
		visiting[i] = true
		for _, j := range edges[i] {
			if visiting[j] {
				issues = append(issues, "加载顺序存在循环依赖："+ids[i]+" → "+ids[j]+"，请检查 ME3 依赖配置。")
			} else {
				visit(j)
			}
		}
		visiting[i], visited[i] = false, true
	}
	for i := range ids {
		visit(i)
	}
	return issues
}

type ConflictReport struct {
	Blocking []string
	Overlaps []string
}

func (a *App) CheckConflicts() (ConflictReport, error) {
	a.mu.Lock()
	p, l, err := a.load()
	a.mu.Unlock()
	if err != nil {
		return ConflictReport{}, err
	}
	report := ConflictReport{Blocking: blockingIssues(p, l)}
	var packs []Mod
	for _, m := range l.Mods {
		if m.Enabled && m.Kind == "packages" && m.Problem == "" {
			packs = append(packs, m)
		}
	}
	if len(packs) < 2 {
		return report, nil
	}
	// 只比较相对路径，不读文件内容。每个包按首个提供同路径文件的包汇总。
	owners := map[string]int{}
	for i, pack := range packs {
		counts := map[int]int{}
		examples := map[int]string{}
		err := fs.WalkDir(os.DirFS(pack.Path), ".", func(rel string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			key := strings.ToLower(rel)
			if key == "regulation.bin" {
				return nil
			}
			if prev, ok := owners[key]; ok && prev != i {
				counts[prev]++
				examples[prev] = rel
			} else {
				owners[key] = i
			}
			return nil
		})
		if err != nil {
			return report, fmt.Errorf("资源扫描未完成（%s）：%w", pack.Path, err)
		}
		for j, prev := range packs[:i] {
			if counts[j] > 0 {
				report.Overlaps = append(report.Overlaps, fmt.Sprintf("资源包 #%d %s 与 #%d %s：%d 个同路径文件，例如 %s", prev.Order, prev.Name, pack.Order, pack.Name, counts[j], examples[j]))
			}
		}
	}
	return report, nil
}
