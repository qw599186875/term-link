package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"termlink/backend/model"
)

func credentialIDs(list []model.Credential) []string {
	ids := make([]string, len(list))
	for i, c := range list {
		ids[i] = c.ID
	}
	return ids
}

func assertCredentialOrder(t *testing.T, list []model.Credential, wantIDs []string) {
	t.Helper()
	ids := credentialIDs(list)
	if len(ids) != len(wantIDs) {
		t.Fatalf("凭据数量不符: got %v, want %v", ids, wantIDs)
	}
	for i := range wantIDs {
		if ids[i] != wantIDs[i] {
			t.Fatalf("凭据顺序不符: got %v, want %v", ids, wantIDs)
		}
		if list[i].SortOrder != uint32(i+1) {
			t.Fatalf("凭据 %s 的 sortOrder 应为 %d, 实际 %d", ids[i], i+1, list[i].SortOrder)
		}
	}
}

// TestCredentialOrderMigration 旧 credentials.json 无 sortOrder 时按原数组顺序补齐连续序号并落盘。
func TestCredentialOrderMigration(t *testing.T) {
	s, dataDir := openTemp(t)
	legacy := []map[string]any{
		{"id": "c1", "name": "first", "type": "password", "value": "v1", "createdAt": "t", "updatedAt": "t"},
		{"id": "c2", "name": "second", "type": "password", "value": "v2", "createdAt": "t", "updatedAt": "t"},
		{"id": "c3", "name": "third", "type": "privateKey", "value": "k", "createdAt": "t", "updatedAt": "t"},
	}
	raw, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dataDir, CredentialsFile)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// 重新打开触发迁移
	s2, err := Open(Options{ConfigDir: s.ConfigDir()})
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Credentials()
	assertCredentialOrder(t, got, []string{"c1", "c2", "c3"})
	if got[0].Name != "first" || got[2].Name != "third" {
		t.Fatalf("迁移不应改变原有字段: %+v", got)
	}
	// 迁移结果应写回文件
	persisted, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk []model.Credential
	if err := json.Unmarshal(persisted, &onDisk); err != nil {
		t.Fatal(err)
	}
	assertCredentialOrder(t, onDisk, []string{"c1", "c2", "c3"})
}

// TestReorderCredentials 重排、未知/重复 id、更新保序、追加末尾、删除连续与重载保持。
func TestReorderCredentials(t *testing.T) {
	s, _ := openTemp(t)
	for _, c := range []model.Credential{
		{ID: "a", Name: "A"}, {ID: "b", Name: "B"}, {ID: "c", Name: "C"},
	} {
		if err := s.AddCredential(c); err != nil {
			t.Fatal(err)
		}
	}
	assertCredentialOrder(t, s.Credentials(), []string{"a", "b", "c"})

	if err := s.ReorderCredentials([]string{"c", "a", "b"}); err != nil {
		t.Fatal(err)
	}
	assertCredentialOrder(t, s.Credentials(), []string{"c", "a", "b"})

	// 未知 id 忽略, 重复 id 不产生重复条目; 未指定条目保持相对顺序排在后面
	if err := s.ReorderCredentials([]string{"b", "missing", "b"}); err != nil {
		t.Fatal(err)
	}
	assertCredentialOrder(t, s.Credentials(), []string{"b", "c", "a"})

	// 更新时未携带 sortOrder 应保留原位置
	cItem, ok := s.CredentialByID("c")
	if !ok {
		t.Fatal("凭据 c 不存在")
	}
	cItem.Name = "C-renamed"
	cItem.SortOrder = 0
	if err := s.UpdateCredential(cItem); err != nil {
		t.Fatal(err)
	}
	got := s.Credentials()
	assertCredentialOrder(t, got, []string{"b", "c", "a"})
	if got[1].Name != "C-renamed" {
		t.Fatalf("更新结果不正确: %+v", got[1])
	}

	// 新增凭据排在末尾
	if err := s.AddCredential(model.Credential{ID: "d", Name: "D"}); err != nil {
		t.Fatal(err)
	}
	assertCredentialOrder(t, s.Credentials(), []string{"b", "c", "a", "d"})

	// 删除后序号保持连续
	if err := s.DeleteCredential("c"); err != nil {
		t.Fatal(err)
	}
	assertCredentialOrder(t, s.Credentials(), []string{"b", "a", "d"})

	// 重新加载保持顺序与 sortOrder
	s2, err := Open(Options{ConfigDir: s.ConfigDir()})
	if err != nil {
		t.Fatal(err)
	}
	assertCredentialOrder(t, s2.Credentials(), []string{"b", "a", "d"})
}
