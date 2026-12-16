package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"termlink/backend/keysx"
	"termlink/backend/model"
)

// KeyImportWithOptions 导入密钥(支持私钥/公钥文本、口令与注释)。
func (a *App) KeyImportWithOptions(req model.KeyImportRequest) (*model.KeyMeta, error) {
	if a.keys == nil {
		return nil, errNoService
	}
	if strings.TrimSpace(req.Name) == "" {
		return nil, errors.New("请输入密钥名称")
	}
	return a.keys.ImportWithOptions(req)
}

// KeyImportFromFile 从本地文件导入密钥(私钥/公钥), 由系统文件对话框选择文件。
func (a *App) KeyImportFromFile(name, passphrase, comment string) (*model.KeyMeta, error) {
	if a.keys == nil {
		return nil, errNoService
	}
	path, err := openFileDialog("选择密钥文件", nil)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	return a.keys.ImportWithOptions(model.KeyImportRequest{
		Name: name, Content: string(data), Passphrase: passphrase, Comment: comment,
	})
}

// KeyUpdateMeta 更新密钥名称与注释。
func (a *App) KeyUpdateMeta(id, name, comment string) (*model.KeyMeta, error) {
	if a.keys == nil {
		return nil, errNoService
	}
	return a.keys.UpdateMeta(id, name, comment)
}

// KeyExportToFile 导出公钥或私钥到本地文件(弹保存对话框)。
func (a *App) KeyExportToFile(id string, includePrivate bool) (string, error) {
	if a.keys == nil {
		return "", errNoService
	}
	list := a.keys.List()
	var meta *model.KeyMeta
	for i := range list {
		if list[i].ID == id {
			meta = &list[i]
			break
		}
	}
	if meta == nil {
		return "", errors.New("密钥不存在")
	}
	var content, defaultName string
	if includePrivate {
		text, err := a.keys.GetPrivate(id)
		if err != nil {
			return "", err
		}
		content = text
		defaultName = meta.Filename
	} else {
		text, err := a.keys.GetPublic(id)
		if err != nil {
			return "", err
		}
		content = text + "\n"
		defaultName = strings.TrimSuffix(meta.Filename, ".pem") + ".pub"
	}
	path, err := saveFileDialog("导出密钥", defaultName, []application.FileFilter{{DisplayName: "All Files (*.*)", Pattern: "*.*"}})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	perm := os.FileMode(0o644)
	if includePrivate {
		perm = 0o600
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		return "", err
	}
	return path, nil
}

// SshDeployKeyCheck 检查托管公钥是否已存在于当前 SSH 会话的 ~/.ssh/authorized_keys。
func (a *App) SshDeployKeyCheck(connectionID, keyID string) (*model.KeyDeployCheck, error) {
	if a.ssh == nil {
		return nil, errNoService
	}
	if strings.TrimSpace(connectionID) == "" {
		return nil, errors.New("SSH 连接尚未建立")
	}
	if a.keys == nil {
		return nil, errNoService
	}
	pub, err := a.keys.GetPublic(keyID)
	if err != nil {
		return nil, err
	}
	metaName := ""
	if list := a.keys.List(); list != nil {
		for _, k := range list {
			if k.ID == keyID {
				metaName = k.Name
				break
			}
		}
	}
	who, _ := a.ssh.ExecOutput(connectionID, `printf '%s|%s\n' "${USER:-$(id -un 2>/dev/null)}" "$(hostname 2>/dev/null)"`)
	username, host := "", ""
	if parts := strings.SplitN(strings.TrimSpace(who), "|", 2); len(parts) == 2 {
		username, host = parts[0], parts[1]
	}
	authText, err := a.ssh.ExecOutput(connectionID, `if [ -f "$HOME/.ssh/authorized_keys" ]; then cat "$HOME/.ssh/authorized_keys"; fi`)
	if err != nil {
		return nil, wrapPermissionErr(err, authText)
	}
	matches := keysx.CountMatchingKeys(authText, pub)
	res := &model.KeyDeployCheck{
		KeyID: keyID, KeyName: metaName, Host: host, Username: username,
		Path: "~/.ssh/authorized_keys", Exists: matches > 0, Matches: matches,
	}
	if matches > 0 {
		res.Message = "公钥已存在于服务器 authorized_keys"
	} else {
		res.Message = "公钥尚未部署到服务器"
	}
	return res, nil
}

// SshDeployKey 通过当前活跃 SSH 连接部署公钥到 ~/.ssh/authorized_keys。
// overwrite=false 时若公钥已存在则报错; overwrite=true 时先移除相同公钥行再追加。
// 仅使用当前登录账号权限, 不自动 sudo。
func (a *App) SshDeployKey(connectionID, keyID string, overwrite bool) error {
	chk, err := a.SshDeployKeyCheck(connectionID, keyID)
	if err != nil {
		return err
	}
	if chk.Exists && !overwrite {
		return errors.New("公钥已存在, 如需替换请选择覆盖部署")
	}
	pub, err := a.keys.GetPublic(keyID)
	if err != nil {
		return err
	}
	body := keysx.PublicKeyBody(pub)
	if body == "" {
		return errors.New("公钥内容无法解析")
	}
	line := keysx.AuthorizedKeyLine(pub, "")
	// 保留原公钥注释(若有)
	if metaList := a.keys.List(); metaList != nil {
		for _, k := range metaList {
			if k.ID == keyID && strings.TrimSpace(k.Comment) != "" {
				line = keysx.AuthorizedKeyLine(pub, k.Comment)
				break
			}
		}
	}
	base := `mkdir -p "$HOME/.ssh" && chmod 700 "$HOME/.ssh" && touch "$HOME/.ssh/authorized_keys" && chmod 600 "$HOME/.ssh/authorized_keys"`
	var cmd string
	if overwrite && chk.Exists {
		cmd = base + ` && f="$HOME/.ssh/authorized_keys" && { grep -vF -- ` + shellQuote(body) + ` "$f" || true; } > "$f.tmp" && printf '%s\n' ` + shellQuote(line) + ` >> "$f.tmp" && mv "$f.tmp" "$f" && chmod 600 "$f"`
	} else {
		cmd = base + ` && printf '%s\n' ` + shellQuote(line) + ` >> "$HOME/.ssh/authorized_keys"`
	}
	out, err := a.ssh.ExecOutput(connectionID, cmd)
	if err != nil {
		return wrapPermissionErr(err, out)
	}
	return nil
}
