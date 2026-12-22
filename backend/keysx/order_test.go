package keysx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"termlink/backend/model"
)

func keyIDs(list []model.KeyMeta) []string {
	ids := make([]string, len(list))
	for i, k := range list {
		ids[i] = k.ID
	}
	return ids
}

func assertKeyOrder(t *testing.T, list []model.KeyMeta, wantIDs []string) {
	t.Helper()
	ids := keyIDs(list)
	if len(ids) != len(wantIDs) {
		t.Fatalf("密钥数量不符: got %v, want %v", ids, wantIDs)
	}
	for i := range wantIDs {
		if ids[i] != wantIDs[i] {
			t.Fatalf("密钥顺序不符: got %v, want %v", ids, wantIDs)
		}
		if list[i].SortOrder != uint32(i+1) {
			t.Fatalf("密钥 %s 的 sortOrder 应为 %d, 实际 %d", ids[i], i+1, list[i].SortOrder)
		}
	}
}

// TestKeyOrderMigrationSortsByName 旧 keys.json 无 sortOrder 时按原展示顺序(名称升序)迁移并落盘。
func TestKeyOrderMigrationSortsByName(t *testing.T) {
	dir := t.TempDir()
	keyDir := filepath.Join(dir, "keys")
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := []map[string]any{
		{"id": "k3", "name": "zeta", "keyType": "ed25519", "filename": "zeta.pem", "createdAt": 1},
		{"id": "k1", "name": "alpha", "keyType": "ed25519", "filename": "alpha.pem", "createdAt": 1},
		{"id": "k2", "name": "mid", "keyType": "ed25519", "filename": "mid.pem", "createdAt": 1},
	}
	for _, name := range []string{"zeta.pem", "alpha.pem", "mid.pem"} {
		if err := os.WriteFile(filepath.Join(keyDir, name), []byte("dummy"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(keyDir, "keys.json")
	if err := os.WriteFile(metaPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"k1", "k2", "k3"}
	assertKeyOrder(t, m.List(), want)

	// 迁移结果落盘
	persisted, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk []model.KeyMeta
	if err := json.Unmarshal(persisted, &onDisk); err != nil {
		t.Fatal(err)
	}
	assertKeyOrder(t, onDisk, want)

	// 重新加载保持顺序不变
	m2, err := NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	assertKeyOrder(t, m2.List(), want)
}

// TestKeyReorderAndAppend 生成顺序决定默认顺序, 重排持久化; 未知/重复 id 忽略; 追加末尾与删除连续。
func TestKeyReorderAndAppend(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	g1, err := m.Generate(model.KeyGenerateRequest{Name: "zeta", KeyType: model.KeyEd25519})
	if err != nil {
		t.Fatal(err)
	}
	g2, err := m.Generate(model.KeyGenerateRequest{Name: "alpha", KeyType: model.KeyEd25519})
	if err != nil {
		t.Fatal(err)
	}
	g3, err := m.Generate(model.KeyGenerateRequest{Name: "mid", KeyType: model.KeyEd25519})
	if err != nil {
		t.Fatal(err)
	}
	// 新密钥按生成顺序排列, 不再按名称排序
	assertKeyOrder(t, m.List(), []string{g1.ID, g2.ID, g3.ID})

	if err := m.Reorder([]string{g3.ID, g1.ID, g2.ID}); err != nil {
		t.Fatal(err)
	}
	assertKeyOrder(t, m.List(), []string{g3.ID, g1.ID, g2.ID})

	// 未知 id 忽略, 重复 id 不产生重复条目; 未指定条目保持相对顺序排在后面
	if err := m.Reorder([]string{g2.ID, "missing", g2.ID}); err != nil {
		t.Fatal(err)
	}
	assertKeyOrder(t, m.List(), []string{g2.ID, g3.ID, g1.ID})

	// 新生成密钥排在末尾
	g4, err := m.Generate(model.KeyGenerateRequest{Name: "new", KeyType: model.KeyEd25519})
	if err != nil {
		t.Fatal(err)
	}
	assertKeyOrder(t, m.List(), []string{g2.ID, g3.ID, g1.ID, g4.ID})

	// 删除后序号保持连续
	if err := m.Delete(g3.ID); err != nil {
		t.Fatal(err)
	}
	assertKeyOrder(t, m.List(), []string{g2.ID, g1.ID, g4.ID})

	// 重新加载保持顺序
	m2, err := NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	assertKeyOrder(t, m2.List(), []string{g2.ID, g1.ID, g4.ID})
}
