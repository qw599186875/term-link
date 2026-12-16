package keysx

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"termlink/backend/model"
)

func TestGeneratePassphraseCommentAndUniqueFilename(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := m.Generate(model.KeyGenerateRequest{
		Name: "生产 密钥", KeyType: model.KeyEd25519, Comment: "ops@test", Passphrase: "s3cret",
	})
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	if meta.ID == "" || meta.KeyType != model.KeyEd25519 || meta.Comment != "ops@test" {
		t.Fatalf("元数据不正确: %+v", meta)
	}
	if !strings.HasSuffix(meta.PublicKey, " ops@test") {
		t.Fatalf("公钥应包含注释: %q", meta.PublicKey)
	}
	if meta.Filename != "key.pem" && !strings.HasSuffix(meta.Filename, ".pem") {
		t.Fatalf("文件名异常: %q", meta.Filename)
	}
	priv, err := m.GetPrivate(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(priv, "BEGIN OPENSSH PRIVATE KEY") {
		t.Fatalf("私钥应为 OpenSSH 格式: %q", priv)
	}
	// 无私钥口令解析应失败
	if _, err := ssh.ParsePrivateKey([]byte(priv)); err == nil {
		t.Fatal("加密私钥不应能无口令解析")
	}
	signer, err := ssh.ParsePrivateKeyWithPassphrase([]byte(priv), []byte("s3cret"))
	if err != nil || signer == nil {
		t.Fatalf("带口令解析失败: %v", err)
	}
	if PublicKeyBody(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) != PublicKeyBody(meta.PublicKey) {
		t.Fatalf("公钥主体不匹配: %q vs %q", string(ssh.MarshalAuthorizedKey(signer.PublicKey())), meta.PublicKey)
	}

	// 同名再生成应使用唯一文件名, 不覆盖已有密钥
	meta2, err := m.Generate(model.KeyGenerateRequest{Name: "生产 密钥", KeyType: model.KeyEd25519})
	if err != nil {
		t.Fatal(err)
	}
	if meta2.Filename == meta.Filename {
		t.Fatalf("同名密钥文件名冲突: %q", meta.Filename)
	}
	if meta2.ID == meta.ID {
		t.Fatal("密钥 ID 不应重复")
	}

	// 重新加载元数据
	m2, err := NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(m2.List()); got != 2 {
		t.Fatalf("重新加载后密钥数量应为 2, 实际 %d", got)
	}
	if _, err := filepath.Abs(m2.metaFile); err != nil {
		t.Fatal(err)
	}
}

func TestImportPublicKeyAndUpdateMeta(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	gen, err := m.Generate(model.KeyGenerateRequest{Name: "src", KeyType: model.KeyEd25519, Comment: "old@host"})
	if err != nil {
		t.Fatal(err)
	}
	pubLine := gen.PublicKey + "\n"
	pubOnly, err := m.ImportWithOptions(model.KeyImportRequest{Name: "仅公钥", Content: pubLine, Comment: "new@host"})
	if err != nil {
		t.Fatalf("导入公钥失败: %v", err)
	}
	if !pubOnly.PublicOnly {
		t.Fatal("公钥导入应标记 PublicOnly")
	}
	if pubOnly.Comment != "new@host" || !strings.HasSuffix(pubOnly.PublicKey, " new@host") {
		t.Fatalf("公钥注释覆盖失败: %+v", pubOnly)
	}
	if _, err := m.GetPrivate(pubOnly.ID); err == nil {
		t.Fatal("仅公钥条目不应能读取私钥")
	}
	// 公钥内容与生成的密钥主体一致
	if PublicKeyBody(pubOnly.PublicKey) != PublicKeyBody(gen.PublicKey) {
		t.Fatalf("导入公钥主体应一致: %q vs %q", pubOnly.PublicKey, gen.PublicKey)
	}

	// 公钥匹配忽略注释与注释行
	authText := "# comment line\n" + PublicKeyBody(gen.PublicKey) + " someone@else\n" +
		PublicKeyBody(pubOnly.PublicKey) + " another\n"
	if n := CountMatchingKeys(authText, pubOnly.PublicKey); n != 2 {
		t.Fatalf("匹配数量应为 2, 实际 %d", n)
	}
	if CountMatchingKeys(authText, "not-a-key") != 0 {
		t.Fatal("非法公钥不应匹配")
	}
	if PublicKeyBody("garbage") != "" {
		t.Fatal("非法公钥主体应为空")
	}

	// 更新名称与注释
	upd, err := m.UpdateMeta(pubOnly.ID, "改名后", "updated@host")
	if err != nil {
		t.Fatalf("更新元数据失败: %v", err)
	}
	if upd.Name != "改名后" || upd.Comment != "updated@host" || !strings.HasSuffix(upd.PublicKey, " updated@host") {
		t.Fatalf("更新结果不正确: %+v", upd)
	}
	if PublicKeyBody(upd.PublicKey) != PublicKeyBody(gen.PublicKey) {
		t.Fatalf("更新注释不应改变公钥主体: %q", upd.PublicKey)
	}
	if _, err := m.UpdateMeta("missing-id", "x", ""); err == nil {
		t.Fatal("更新不存在密钥应报错")
	}
}

func TestImportPrivateKeyWithPassphrase(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	gen, err := m.Generate(model.KeyGenerateRequest{Name: "enc", KeyType: model.KeyEd25519, Passphrase: "pw123"})
	if err != nil {
		t.Fatal(err)
	}
	content, err := m.GetPrivate(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 不传口令应报错
	if _, err := m.ImportWithOptions(model.KeyImportRequest{Name: "imp1", Content: content}); err == nil {
		t.Fatal("加密私钥无口令导入应失败")
	}
	// 错误口令应报错
	if _, err := m.ImportWithOptions(model.KeyImportRequest{Name: "imp2", Content: content, Passphrase: "wrong"}); err == nil {
		t.Fatal("错误口令导入应失败")
	}
	imp, err := m.ImportWithOptions(model.KeyImportRequest{Name: "imp3", Content: content, Passphrase: "pw123", Comment: "imported"})
	if err != nil {
		t.Fatalf("带口令导入私钥失败: %v", err)
	}
	if imp.PublicOnly || imp.Comment != "imported" || imp.Fingerprint == "" {
		t.Fatalf("导入私钥元数据不正确: %+v", imp)
	}
	if PublicKeyBody(imp.PublicKey) != PublicKeyBody(gen.PublicKey) {
		t.Fatalf("导入私钥公钥主体应一致: %q vs %q", imp.PublicKey, gen.PublicKey)
	}
	if imp.Filename == gen.Filename {
		t.Fatalf("导入应生成不冲突文件名: %q", imp.Filename)
	}
	// 无效内容
	if _, err := m.ImportWithOptions(model.KeyImportRequest{Name: "bad", Content: "hello"}); err == nil {
		t.Fatal("非法内容导入应报错")
	}
	if _, err := m.ImportWithOptions(model.KeyImportRequest{Name: "empty", Content: "  "}); err == nil {
		t.Fatal("空内容导入应报错")
	}
}
