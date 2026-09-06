#!/usr/bin/env python3
"""
生成 TermLink 应用图标: 与主界面 TitleBar 一致风格 ——
蓝紫对角渐变圆角方块 + 深色终端字形('>_')。

输出:
  build/appicon.png          1024x1024(供 wails 各平台资源)
  build/windows/icon.ico     16/24/32/48/64/128/256 多尺寸(Windows 任务栏/资源)

依赖: Pillow (pip install pillow)
用法: python scripts/gen_icon.py
"""
from __future__ import annotations

import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
APPICON = ROOT / "build" / "appicon.png"
ICO = ROOT / "build" / "windows" / "icon.ico"

# 与前端 theme 一致的品牌色
PRIMARY = (61, 139, 255)      # #3D8BFF
VIOLET = (124, 92, 255)       # #7C5CFF
GLYPH = (11, 15, 20)          # #0B0F14
SIZE = 1024


def lerp_color(a, b, t):
    return tuple(round(a[i] + (b[i] - a[i]) * t) for i in range(3))


def draw(size: int) -> "Image.Image":
    """在给定边长上绘制(先 2x 超采样再缩小以获得平滑边缘)。"""
    from PIL import Image, ImageDraw

    s = size * 2
    img = Image.new("RGBA", (s, s), (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)

    pad = s * 0.045
    radius = int(s * 0.22)
    # 对角渐变: 左上 primary -> 右下 violet(按行逐像素插值最平滑)
    for y in range(s):
        t_top = y / (s - 1)
        row = Image.new("RGBA", (s, 1))
        px = []
        for x in range(s):
            t = (t_top + x / (s - 1)) / 2  # 沿对角线渐变
            px.append((*lerp_color(PRIMARY, VIOLET, t), 255))
        row.putdata(px)
        img.alpha_composite(row, (0, y))
    # 圆角矩形裁剪
    mask = Image.new("L", (s, s), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, s - 1, s - 1], radius=radius, fill=255)
    img.putalpha(mask)

    # 终端字形 '>_'(仿 lucide Terminal: 24 网格坐标为基准)
    g = ImageDraw.Draw(img)
    x0, x1 = pad, s - pad
    y0, y1 = pad, s - pad
    sx = (x1 - x0) / 24.0
    sy = (y1 - y0) / 24.0

    def P(nx, ny):
        return (x0 + nx * sx, y0 + ny * sy)

    stroke = int(max(2, sx * 2.1))
    # 左对齐: 字形整体再向左上压一点, 视觉居中
    chev = [P(3.5, 16.5), P(9.5, 10.5), P(3.5, 4.5)]
    g.line(chev, fill=GLYPH, width=stroke, joint="curve")
    g.line([P(11.5, 18.5), P(19.5, 18.5)], fill=GLYPH, width=stroke)
    # 线条端点圆角
    for p in [P(3.5, 16.5), P(3.5, 4.5), P(11.5, 18.5), P(19.5, 18.5)]:
        g.ellipse([p[0] - stroke // 2, p[1] - stroke // 2, p[0] + stroke // 2, p[1] + stroke // 2], fill=GLYPH)

    return img.resize((size, size), Image.LANCZOS)


def main() -> int:
    try:
        from PIL import Image
    except ImportError:
        print("缺少 Pillow, 请先执行: pip install pillow", file=sys.stderr)
        return 2

    base = draw(SIZE)
    base.save(APPICON, format="PNG")
    print(f"appicon -> {APPICON}")

    ICO.parent.mkdir(parents=True, exist_ok=True)
    sizes = [16, 24, 32, 48, 64, 128, 256]
    ico = Image.new("RGBA", (max(sizes), max(sizes)), (0, 0, 0, 0))
    ico.alpha_composite(base.resize((max(sizes), max(sizes)), Image.LANCZOS))
    ico.save(ICO, format="ICO", sizes=[(sz, sz) for sz in sizes])
    print(f"icon.ico -> {ICO} (sizes={sizes})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
