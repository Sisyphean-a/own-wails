package main

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// 仅保留用户提供的 Hexinton v8.0.4 中文下拉表数据，不加载 CT 脚本。
//
//go:embed items/catalog.tsv
var catalogTSV string

type CatalogItem struct {
	Kind string
	ID   int
	Name string
}

type ItemRequest struct {
	Kind     string
	ID       int
	Quantity int
	Level    int
}

type ItemResult struct {
	Completed int
	Problem   string
}

var categories = map[string]uint32{"weapon": 0, "armor": 1, "talisman": 2, "goods": 4, "ash": 8}

type itemCatalog struct {
	entries []CatalogItem
	byID    map[uint32]string
}

var loadCatalog = sync.OnceValues(func() (itemCatalog, error) {
	c := itemCatalog{byID: make(map[uint32]string)}
	for i, row := range strings.Split(strings.TrimSpace(catalogTSV), "\n") {
		kind, rest, _ := strings.Cut(row, "\t")
		text, name, _ := strings.Cut(rest, "\t")
		name = strings.TrimSpace(name)
		id, err := strconv.Atoi(text)
		category, ok := categories[kind]
		if err != nil || !ok || name == "" || id <= 0 || id >= 1<<28 {
			return itemCatalog{}, fmt.Errorf("内置物品表第 %d 行无效", i+1)
		}
		key := category<<28 | uint32(id)
		if c.byID[key] != "" {
			return itemCatalog{}, fmt.Errorf("内置物品表第 %d 行 ID 重复", i+1)
		}
		c.entries = append(c.entries, CatalogItem{Kind: kind, ID: id, Name: name})
		c.byID[key] = name
	}
	return c, nil
})

func (a *App) ListItems() ([]CatalogItem, error) {
	c, err := loadCatalog()
	return c.entries, err
}

// 先验证整批输入，禁止前端直接传原始游戏编码。强化等级由插件核对游戏参数后再应用。
func (c itemCatalog) encode(r ItemRequest) (uint64, error) {
	category, ok := categories[r.Kind]
	if !ok || r.ID <= 0 || r.ID >= 1<<28 {
		return 0, fmt.Errorf("物品类别或 ID 无效")
	}
	key := category<<28 | uint32(r.ID)
	if c.byID[key] == "" {
		return 0, fmt.Errorf("物品 ID %d 不在所选类别中", r.ID)
	}
	if r.Quantity < 1 || r.Quantity > 999 || (r.Kind != "goods" && r.Quantity != 1) {
		return 0, fmt.Errorf("道具数量须为 1 至 999，其他类别每次只能领取 1 件")
	}
	if r.Level < 0 || r.Level > 25 || (r.Kind != "weapon" && r.Level != 0) {
		return 0, fmt.Errorf("只有武器可设置强化等级，范围为 0 至 25")
	}
	return uint64(key) | uint64(r.Quantity)<<32 | uint64(r.Level)<<48, nil
}
