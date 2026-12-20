#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""TermLink 网页面板示例插件后端。

使用标准输入/输出按行收发 JSON-RPC 2.0 消息, 提供两个演示方法:
  - demo.info  返回后端运行环境信息
  - demo.echo  回显文本并返回长度与服务器时间

网页面板前端(ui/app.js)通过宿主注入的 window.termlink.call 调用这里的方法。
"""

import json
import os
import platform
import sys
import time


class UserError(Exception):
    """业务错误: 直接作为 ok=false 的 message 返回前端。"""


def h_info(_params):
    """返回后端运行环境信息。"""
    return {
        "ok": True,
        "message": "后端运行正常",
        "state": {
            "python": platform.python_version(),
            "platform": platform.system(),
            "pid": os.getpid(),
            "serverTime": time.strftime("%Y-%m-%d %H:%M:%S"),
        },
    }


def h_echo(params):
    """回显文本并返回长度与服务器时间。"""
    text = params.get("text")
    if not isinstance(text, str):
        raise UserError("缺少字符串参数 text")
    if len(text) > 20000:
        raise UserError("text 过长(上限 20000 字符)")
    return {
        "ok": True,
        "message": "已回显 %d 个字符" % len(text),
        "state": {
            "echo": text,
            "length": len(text),
            "serverTime": time.strftime("%Y-%m-%d %H:%M:%S"),
        },
    }


HANDLERS = {
    "demo.info": h_info,
    "demo.echo": h_echo,
}


def handle_request(req):
    """按方法名分发请求, 未知方法抛出业务错误。"""
    method = req.get("method", "")
    params = req.get("params") or {}
    handler = HANDLERS.get(method)
    if handler is None:
        raise UserError("未知方法: %s" % method)
    return handler(params if isinstance(params, dict) else {})


def write_message(obj):
    """向宿主输出一行 JSON(不换行拆开, 立即刷新)。"""
    sys.stdout.write(json.dumps(obj, ensure_ascii=False, separators=(",", ":")) + "\n")
    sys.stdout.flush()


def serve():
    """主循环: 逐行读取宿主请求并回复。"""
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
        except Exception as exc:  # 非法 JSON: 记录到 stderr 后跳过
            sys.stderr.write("解析请求失败: %s\n" % exc)
            continue
        rid = req.get("id")
        if rid is None:
            continue
        try:
            result = handle_request(req)
        except UserError as exc:
            result = {"ok": False, "message": str(exc)}
        except Exception as exc:  # 未预期异常: 返回错误但保持进程存活
            result = {"ok": False, "message": "插件内部错误: %s" % exc}
        write_message({"jsonrpc": "2.0", "id": rid, "result": result})


if __name__ == "__main__":
    serve()
