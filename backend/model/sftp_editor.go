package model

// SftpTextFile 远程文本文件内容(内置编辑器加载用)。
// 交付前已去除 UTF-8 BOM、换行统一为 LF, Bom/Crlf 供保存时原样还原。
type SftpTextFile struct {
	Content     string `json:"content"`
	Size        int64  `json:"size"`
	Modified    string `json:"modified"`
	Permissions string `json:"permissions"`
	// Bom 原文件带 UTF-8 BOM, 保存时需写回。
	Bom bool `json:"bom"`
	// Crlf 原文件使用 CRLF 换行, 保存时需还原。
	Crlf bool `json:"crlf"`
	// MaxBytes 本次调用允许的最大字节数(便于前端展示上限)。
	MaxBytes int64 `json:"maxBytes"`
}

// SftpSaveRequest 保存远程文本文件。
type SftpSaveRequest struct {
	ConnID     string `json:"connId"`
	RemotePath string `json:"remotePath"`
	Content    string `json:"content"`
	// ExpectedModified/ExpectedSize 打开文件时的远端基线; 保存前比对, 不一致判定冲突。
	// ExpectedModified 为空表示不做冲突检测(前端未提供基线)。
	ExpectedModified string `json:"expectedModified,omitempty"`
	ExpectedSize     int64  `json:"expectedSize,omitempty"`
	Bom              bool   `json:"bom,omitempty"`
	Crlf             bool   `json:"crlf,omitempty"`
	// Force 跳过冲突检测直接覆盖远端。
	Force bool `json:"force,omitempty"`
}

// SftpSaveResult 保存结果。Conflict=true 表示检测到远端变更且未写入。
type SftpSaveResult struct {
	OK       bool   `json:"ok"`
	Conflict bool   `json:"conflict,omitempty"`
	Modified string `json:"modified,omitempty"`
	Size     int64  `json:"size"`
	Message  string `json:"message,omitempty"`
}
