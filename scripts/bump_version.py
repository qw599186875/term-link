#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""同步 TermLink 版本号到各平台构建配置(发布前执行)。

用法:
    python scripts/bump_version.py 0.1.1

修改的文件:
- build/config.yml                            info.version
- build/windows/info.json                     Windows 文件/产品版本(PE 资源)
- build/darwin/Info.plist、Info.dev.plist     CFBundleShortVersionString / CFBundleVersion
- build/linux/nfpm/nfpm.yaml                  Linux deb/rpm 包版本
- backend/update/update.go                    开发默认版本 update.Version
- build/{windows,darwin,linux}/Taskfile.yml   VERSION 默认值

说明:
- 应用内显示的版本号来自 Go 变量 update.Version, 正式构建时由 -ldflags 注入覆盖。
- NSIS 安装包的 INFO_PRODUCTVERSION 由 build/windows/Taskfile.yml 通过 -D 传入 VERSION。
"""

import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SEMVER_RE = re.compile(r"^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$")

# Windows 控制台与 CI 默认编码可能是 cp1252/cp936, 统一按 UTF-8 输出, 避免中文日志抛 UnicodeEncodeError
for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8", errors="replace")
    except Exception:
        pass


def update_config_yml(version: str) -> None:
    """更新 build/config.yml 中 info.version。"""
    path = ROOT / "build" / "config.yml"
    text = path.read_text(encoding="utf-8")
    new_text, n = re.subn(
        r'(?m)^(\s{2}version:\s*")[^"]+(")',
        lambda m: m.group(1) + version + m.group(2),
        text,
        count=1,
    )
    if n != 1:
        raise SystemExit(f"未在 {path} 找到 info.version")
    path.write_text(new_text, encoding="utf-8", newline="\n")


def update_windows_info_json(version: str) -> None:
    """更新 build/windows/info.json 的文件版本与产品版本。"""
    path = ROOT / "build" / "windows" / "info.json"
    data = json.loads(path.read_text(encoding="utf-8"))
    fixed = data.get("fixed", {})
    fixed["file_version"] = version
    fixed["product_version"] = version
    for lang in (data.get("info") or {}).values():
        if isinstance(lang, dict):
            lang["FileVersion"] = version
            lang["ProductVersion"] = version
    text = json.dumps(data, ensure_ascii=False, indent="\t") + "\n"
    path.write_text(text, encoding="utf-8", newline="\n")


def update_plist(version: str) -> None:
    """更新 macOS Info.plist / Info.dev.plist 中的版本键。"""
    for name in ("Info.plist", "Info.dev.plist"):
        path = ROOT / "build" / "darwin" / name
        text = path.read_text(encoding="utf-8")
        for key in ("CFBundleVersion", "CFBundleShortVersionString"):
            pattern = re.compile(r"(<key>" + key + r"</key>\s*<string>)[^<]*(</string>)")
            text, n = pattern.subn(
                lambda m: m.group(1) + version + m.group(2), text, count=1
            )
            if n != 1:
                raise SystemExit(f"未在 {path} 找到 {key}")
        path.write_text(text, encoding="utf-8", newline="\n")


def update_nfpm_yaml(version: str) -> None:
    """更新 build/linux/nfpm/nfpm.yaml 的包版本。"""
    path = ROOT / "build" / "linux" / "nfpm" / "nfpm.yaml"
    text = path.read_text(encoding="utf-8")
    new_text, n = re.subn(
        r'(?m)^(version:\s*")[^"]+(")',
        lambda m: m.group(1) + version + m.group(2),
        text,
        count=1,
    )
    if n != 1:
        raise SystemExit(f"未在 {path} 找到 version 字段")
    path.write_text(new_text, encoding="utf-8", newline="\n")


def update_source_defaults(version: str) -> None:
    """更新开发默认版本号: 后端 update.Version 与三端 Taskfile 的 VERSION 默认值。"""
    # 后端默认版本(正式构建会被 -ldflags 注入覆盖, 这里同步开发态默认值)
    update_go = ROOT / "backend" / "update" / "update.go"
    text = update_go.read_text(encoding="utf-8")
    new_text, n = re.subn(
        r'(?m)^(var Version = ")[^"]*(")',
        lambda m: m.group(1) + version + m.group(2),
        text,
        count=1,
    )
    if n != 1:
        raise SystemExit(f"未在 {update_go} 找到 var Version")
    update_go.write_text(new_text, encoding="utf-8", newline="\n")

    # 三端 Taskfile 的 VERSION 默认值
    for rel in ("windows", "darwin", "linux"):
        path = ROOT / "build" / rel / "Taskfile.yml"
        text = path.read_text(encoding="utf-8")
        new_text, n = re.subn(
            r'(VERSION:\s*\'?\{\{\.VERSION \| default ")[^"]*(")\}\}',
            lambda m: m.group(1) + version + m.group(2) + "}}",
            text,
        )
        if n == 0:
            raise SystemExit(f"未在 {path} 找到 VERSION 默认值")
        path.write_text(new_text, encoding="utf-8", newline="\n")


def main() -> None:
    if len(sys.argv) != 2:
        raise SystemExit("用法: python scripts/bump_version.py <版本号, 如 0.1.1>")
    version = sys.argv[1].strip().lstrip("vV")
    if not SEMVER_RE.match(version):
        raise SystemExit(f"版本号格式不合法: {version}")
    update_config_yml(version)
    update_windows_info_json(version)
    update_plist(version)
    update_nfpm_yaml(version)
    update_source_defaults(version)
    print(f"[bump_version] 已同步版本号 {version} 到 build/ 下各平台配置与源码默认值")


if __name__ == "__main__":
    main()
