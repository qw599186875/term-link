#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""TermLink 打包并发布到 Gitee Release 的脚本。

用法示例:
    # 1) 只打包(不发布): 生成安装包与便携版 zip 到 bin/release/
    python scripts/release_gitee.py --skip-build --prepare-only

    # 2) 完整构建 + 发布(需要在环境变量 GITEE_TOKEN 中提供 Gitee 私人令牌)
    set GITEE_TOKEN=xxxx
    python scripts/release_gitee.py --version 0.1.0

    # 3) 上传现成产物(CI 三端构建完成后用, 逗号分隔文件路径)
    python scripts/release_gitee.py --version 0.1.0 --files "dist/a.exe,dist/b.zip" --notes-file notes.md

说明:
- 发布前请先确认当前分支已推送到 Gitee(脚本不会自动执行 git push)。
- 优先使用 `ai-temp/tools/nsis-3.10` 便携版 NSIS; 若不存在则要求 PATH 中已有 makensis。
- 版本号默认读取 build/config.yml 的 info.version。
- Gitee 私人令牌申请: https://gitee.com/profile/personal_access_tokens (勾选 projects 权限)。
"""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OWNER_REPO = "juede/term-link"
API_BASE = f"https://gitee.com/api/v5/repos/{OWNER_REPO}"
NSIS_PORTABLE_DIR = ROOT / "ai-temp" / "tools" / "nsis-3.10"
DEFAULT_NOTES = ROOT / "ai-temp" / "推广" / "发布说明-v{version}.md"

# Windows 控制台与 CI 默认编码可能是 cp1252/cp936, 统一按 UTF-8 输出, 避免中文日志抛 UnicodeEncodeError
for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8", errors="replace")
    except Exception:
        pass


def read_config_version() -> str:
    """从 build/config.yml 读取 info.version。"""
    text = (ROOT / "build" / "config.yml").read_text(encoding="utf-8")
    m = re.search(r'^\s{2}version:\s*"([^"]+)"', text, re.M)
    if not m:
        raise SystemExit("无法从 build/config.yml 读取 version")
    return m.group(1)


def run(cmd, env=None) -> None:
    """打印并执行命令, 失败时抛出异常。"""
    print("[run]", " ".join(str(c) for c in cmd))
    subprocess.run(cmd, cwd=str(ROOT), env=env, check=True)


def build_package(version: str) -> None:
    """调用 wails3 打包 Windows 安装程序(会自动构建前端与 Go 二进制)。"""
    env = os.environ.copy()
    if NSIS_PORTABLE_DIR.exists():
        env["PATH"] = str(NSIS_PORTABLE_DIR) + os.pathsep + env.get("PATH", "")
    if not shutil.which("makensis", path=env.get("PATH", "")):
        raise SystemExit(
            "未找到 makensis。请安装 NSIS, 或把便携版 NSIS 解压到 "
            "ai-temp/tools/nsis-3.10/ 后重试。"
        )
    wails = shutil.which("wails3", path=env.get("PATH", ""))
    if not wails:
        raise SystemExit("未找到 wails3 命令, 请确认 Wails v3 CLI 已在 PATH 中。")
    run([wails, "task", "package", f"VERSION={version}"], env=env)


def exe_subsystem(path: Path) -> int:
    """读取 PE 可选头的 Subsystem 字段: 2=Windows GUI, 3=Windows 控制台; 解析失败返回 0。"""
    try:
        with path.open("rb") as f:
            dos = f.read(0x40)
            if len(dos) < 0x40 or dos[:2] != b"MZ":
                return 0
            pe_off = int.from_bytes(dos[0x3C:0x40], "little")
            f.seek(pe_off)
            # PE 签名(4) + COFF 文件头(20) + 可选头前 70 字节, Subsystem 位于可选头偏移 68。
            header = f.read(24 + 70)
    except OSError:
        return 0
    if len(header) < 24 + 70 or header[:4] != b"PE\0\0":
        return 0
    return int.from_bytes(header[24 + 68:24 + 70], "little")


def assert_windows_gui_exe(path: Path) -> None:
    """确认待打包的 TermLink.exe 是 Windows GUI 子系统。

    wails3 dev / wails3 build DEV=true 会把 bin/TermLink.exe 覆盖成开发构建产物
    (不带 -tags production, 也没有 -ldflags "-H windowsgui"), PE 子系统变成 Windows 控制台,
    直接分发或 --skip-build 打包会多出一个控制台窗口。
    """
    sub = exe_subsystem(path)
    if sub == 2:
        return
    sub_name = "Windows 控制台" if sub == 3 else f"未知({sub})"
    raise SystemExit(
        f"错误: {path} 的子系统是 {sub_name}({sub})，不是 Windows GUI(2)，打包后会多一个控制台窗口。\n"
        "原因: 该文件是开发构建产物(wails3 dev / wails3 build DEV=true)，未带 -H windowsgui。\n"
        "请关闭 wails3 dev 后重新执行正式生产构建再打包: wails3 task windows:package VERSION=<版本号>"
    )


def prepare_artifacts(version: str) -> list[Path]:
    """把构建产物整理为发布命名: 安装包 exe 与便携版 zip。"""
    installer = ROOT / "bin" / "TermLink-amd64-installer.exe"
    exe = ROOT / "bin" / "TermLink.exe"
    for p in (installer, exe):
        if not p.exists():
            raise SystemExit(f"缺少构建产物: {p}")
    assert_windows_gui_exe(exe)
    rel_dir = ROOT / "bin" / "release"
    rel_dir.mkdir(parents=True, exist_ok=True)
    setup_path = rel_dir / f"TermLink-{version}-win-x64-setup.exe"
    shutil.copy2(installer, setup_path)
    portable_path = rel_dir / f"TermLink-{version}-win-x64-portable.zip"
    with zipfile.ZipFile(portable_path, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as zf:
        zf.write(exe, "TermLink.exe")
        readme = ROOT / "README.md"
        if readme.exists():
            zf.write(readme, "README.md")
    return [setup_path, portable_path]


def gitee_api(url: str, *, params: dict | None = None, data: bytes | None = None,
              headers: dict | None = None, timeout: int = 180,
              method: str = "") -> object:
    """调用 Gitee OpenAPI; 失败时抛出带响应片段的异常。"""
    if params:
        sep = "&" if "?" in url else "?"
        url = url + sep + urllib.parse.urlencode(params)
    req = urllib.request.Request(
        url,
        data=data,
        headers={"User-Agent": "TermLink-release-script", **(headers or {})},
        method=method or ("POST" if data is not None else "GET"),
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", "replace")
            return json.loads(raw) if raw.strip() else {}
    except urllib.error.HTTPError as e:
        detail = e.read().decode("utf-8", "replace")[:500]
        raise RuntimeError(f"Gitee API 请求失败 HTTP {e.code}: {detail}") from None
    except (urllib.error.URLError, TimeoutError, OSError) as e:
        raise RuntimeError(f"Gitee API 网络失败: {e}") from None


def find_release(token: str, tag: str) -> dict | None:
    """按 tag 查找已存在的 Release, 用于保证重复执行幂等。"""
    releases = gitee_api(f"{API_BASE}/releases", params={"access_token": token, "per_page": 100})
    for r in releases if isinstance(releases, list) else []:
        if r.get("tag_name") == tag:
            return r
    return None


def ensure_release(token: str, tag: str, name: str, body: str, target: str) -> dict:
    """创建 Release(已存在则复用并同步说明), 返回 Release 对象。"""
    existing = find_release(token, tag)
    if existing:
        print(f"[release] 已存在 {tag} (id={existing.get('id')}), 复用该 Release")
        # 说明或标题有变化时同步更新, 避免 CI 里的新发布说明不生效
        if (existing.get("body") or "").strip() != body.strip() or existing.get("name") != name:
            payload = urllib.parse.urlencode({
                "access_token": token,
                "tag_name": tag,
                "name": name,
                "body": body,
                "prerelease": "false",
            }).encode("utf-8")
            rel = gitee_api(
                f"{API_BASE}/releases/{existing.get('id')}",
                data=payload,
                headers={"Content-Type": "application/x-www-form-urlencoded"},
                method="PATCH",
            )
            print(f"[release] 已更新 {tag} 的说明与标题")
            return rel if isinstance(rel, dict) and rel.get("id") else existing
        return existing
    payload = urllib.parse.urlencode({
        "access_token": token,
        "tag_name": tag,
        "name": name,
        "body": body,
        "target_commitish": target,
        "prerelease": "false",
    }).encode("utf-8")
    rel = gitee_api(
        f"{API_BASE}/releases",
        data=payload,
        headers={"Content-Type": "application/x-www-form-urlencoded"},
    )
    print(f"[release] 已创建 {tag} (id={rel.get('id')})")
    return rel


def list_attachments(token: str, release_id: int) -> list[dict]:
    """获取 Release 的完整附件列表(含附件 id), assets 摘要里没有 id。"""
    items = gitee_api(
        f"{API_BASE}/releases/{release_id}/attach_files",
        params={"access_token": token, "per_page": 100, "page": 1},
    )
    return items if isinstance(items, list) else []


def delete_attachment(token: str, release_id: int, attach_id: object) -> None:
    """删除 Release 下的指定附件(Gitee 对连续删除有限流, 调用方需稍作间隔)。"""
    gitee_api(
        f"{API_BASE}/releases/{release_id}/attach_files/{attach_id}",
        params={"access_token": token},
        method="DELETE",
    )


def upload_asset(token: str, release: dict, path: Path, replace: bool = False) -> str:
    """上传单个附件到 Release; 同名附件已存在时默认跳过, replace=True 时先删后传。"""
    name = path.name
    release_id = int(release["id"])
    existing_url = ""
    for a in release.get("assets") or []:
        if a.get("name") == name:
            existing_url = a.get("browser_download_url") or ""
            break
    if existing_url and not replace:
        print(f"[upload] 已存在附件 {name}, 跳过")
        return existing_url
    if replace:
        # 需要附件 id 才能删除, 故再查一次完整附件列表
        for a in list_attachments(token, release_id):
            if (a.get("name") or a.get("filename")) == name:
                delete_attachment(token, release_id, a.get("id"))
                print(f"[upload] 已删除同名旧附件 {name} (id={a.get('id')})")
                time.sleep(1)
                break
    boundary = "----TermLinkBoundary" + uuid.uuid4().hex
    parts: list[bytes] = []

    def field(key: str, value: str) -> None:
        parts.append(
            f"--{boundary}\r\nContent-Disposition: form-data; name=\"{key}\"\r\n\r\n{value}\r\n".encode("utf-8")
        )

    field("access_token", token)
    parts.append(
        f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\n"
        f"Content-Type: application/octet-stream\r\n\r\n".encode("utf-8")
    )
    parts.append(path.read_bytes())
    parts.append(f"\r\n--{boundary}--\r\n".encode("utf-8"))
    # GitHub Actions 的海外机器上传几十 MB 到 Gitee 很慢, 写超时放宽到 30 分钟并允许重试
    body = b"".join(parts)
    last_err: Exception | None = None
    resp = None
    for attempt in range(1, 3):
        try:
            resp = gitee_api(
                f"{API_BASE}/releases/{release['id']}/attach_files",
                data=body,
                headers={"Content-Type": f"multipart/form-data; boundary={boundary}"},
                timeout=1800,
            )
            last_err = None
            break
        except RuntimeError as e:
            last_err = e
            msg = str(e)
            # 只有网络类错误才重试, 接口明确返回的 HTTP 错误(如权限不足)重试也没用
            if "网络失败" not in msg or attempt >= 2:
                raise
            print(f"[upload] {name} 第 {attempt} 次上传失败({msg}), 10 秒后重试")
            time.sleep(10)
    if last_err is not None:
        raise last_err
    url = (resp or {}).get("browser_download_url") if isinstance(resp, dict) else ""
    print(f"[upload] {name} -> {url or '已上传(接口未返回地址)'}")
    return url or ""


def current_branch() -> str:
    """取当前 git 分支作为 Release 目标分支。"""
    out = subprocess.run(
        ["git", "rev-parse", "--abbrev-ref", "HEAD"], cwd=str(ROOT),
        capture_output=True, text=True, check=True,
    ).stdout.strip()
    return out or "main"


def main() -> None:
    parser = argparse.ArgumentParser(description="TermLink 打包并发布到 Gitee Release")
    parser.add_argument("--version", default="", help="版本号(不带 v), 默认读取 build/config.yml")
    parser.add_argument("--token", default=os.environ.get("GITEE_TOKEN", ""), help="Gitee 私人令牌, 默认取环境变量 GITEE_TOKEN")
    parser.add_argument("--tag", default="", help="Release 标签, 默认 v<version>")
    parser.add_argument("--target", default="", help="目标分支, 默认当前 git 分支")
    parser.add_argument("--name", default="", help="Release 标题, 默认 TermLink v<version>")
    parser.add_argument("--notes-file", default="", help="更新说明 Markdown 文件路径")
    parser.add_argument("--skip-build", action="store_true", help="跳过 wails 构建, 直接用 bin/ 现有产物打包")
    parser.add_argument("--files", default="", help="逗号分隔的现成产物路径, 指定后直接上传这些文件(CI 三端构建用), 跳过构建与打包")
    parser.add_argument("--replace", action="store_true", help="同名附件已存在时先删除旧附件再上传(默认跳过)")
    parser.add_argument("--prepare-only", action="store_true", help="只生成 bin/release 发布包, 不上传")
    args = parser.parse_args()

    version = args.version.strip().lstrip("vV") or read_config_version()
    tag = args.tag.strip() or f"v{version}"
    target = args.target.strip() or current_branch()

    if args.files.strip():
        # CI 场景: 各平台产物由 workflow 构建并下载到同一目录, 这里直接上传现成文件
        artifacts = []
        for raw in args.files.split(","):
            raw = raw.strip()
            if not raw:
                continue
            p = Path(raw)
            if not p.is_absolute():
                p = ROOT / p
            if not p.exists():
                raise SystemExit(f"缺少待上传产物: {p}")
            artifacts.append(p.resolve())
        if not artifacts:
            raise SystemExit("--files 未包含有效文件路径")
    else:
        if not args.skip_build:
            build_package(version)
        artifacts = prepare_artifacts(version)
    print("[prepare] 发布包:")
    for p in artifacts:
        print(f"  - {p} ({p.stat().st_size} 字节)")
    if args.prepare_only:
        return

    token = (args.token or "").strip()
    if not token:
        raise SystemExit(
            "缺少 Gitee 私人令牌: 请设置环境变量 GITEE_TOKEN 或传入 --token。\n"
            "申请地址: https://gitee.com/profile/personal_access_tokens"
        )

    notes_file = Path(args.notes_file) if args.notes_file else Path(str(DEFAULT_NOTES).format(version=version))
    if notes_file.is_absolute():
        pass
    else:
        notes_file = ROOT / notes_file
    if notes_file.exists():
        body = notes_file.read_text(encoding="utf-8").strip()
    else:
        body = f"TermLink v{version} 发布。下载安装版或便携版后按提示使用。"
        print(f"[warn] 未找到更新说明文件 {notes_file}, 使用默认说明")

    release = ensure_release(token, tag, args.name.strip() or f"TermLink v{version}", body, target)
    for p in artifacts:
        upload_asset(token, release, p, replace=args.replace)
    # 上传后重新查询一次, 打印最终下载地址。
    final = find_release(token, tag) or release
    print(f"[done] Release: https://gitee.com/{OWNER_REPO}/releases/tag/{urllib.parse.quote(tag)}")
    for a in final.get("assets") or []:
        print(f"  - {a.get('name')}: {a.get('browser_download_url')}")


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as e:
        raise SystemExit(f"命令执行失败(exit={e.returncode})") from None
    except RuntimeError as e:
        raise SystemExit(str(e)) from None
