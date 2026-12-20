#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""TermLink 加解密插件后端（纯 Python 标准库，无第三方依赖）。

协议：标准输入/输出 按行 NDJSON + JSON-RPC 2.0。
- 宿主 -> 插件：读取 stdin 请求，调用 HANDLERS 中的方法，向 stdout 写响应；
- 插件 -> 宿主：通过 host.call 调用宿主能力（storage / clipboard / sessions）。

算法：SM2（GB/T 32918 加解密）、SM3 摘要、SM4（ECB/CBC + PKCS7）。
配置：通过宿主 storage 能力保存在插件私有数据目录（configs 键），支持多配置与分享码。
"""
import base64
import collections
import hmac
import json
import re
import secrets
import sys
import time

# ============================================================================
# 错误与通用辅助
# ============================================================================


class UserError(Exception):
    """业务错误：返回 {ok:false, message} 由界面提示用户。"""


def _now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


# ============================================================================
# SM3 密码杂凑算法（GB/T 32905-2016）
# ============================================================================

_SM3_IV = [
    0x7380166F, 0x4914B2B9, 0x172442D7, 0xDA8A0600,
    0xA96F30BC, 0x163138AA, 0xE38DEE4D, 0xB0FB0E4E,
]


def _rotl32(x, n):
    n &= 31
    return ((x << n) | (x >> (32 - n))) & 0xFFFFFFFF


def sm3_digest(data):
    """计算 SM3 摘要，返回 32 字节。"""
    msg = bytearray(data)
    bit_len = len(msg) * 8
    msg.append(0x80)
    while len(msg) % 64 != 56:
        msg.append(0)
    msg += bit_len.to_bytes(8, "big")
    v = list(_SM3_IV)
    for offset in range(0, len(msg), 64):
        block = msg[offset:offset + 64]
        w = [int.from_bytes(block[i * 4:i * 4 + 4], "big") for i in range(16)]
        for j in range(16, 68):
            x = w[j - 16] ^ w[j - 9] ^ _rotl32(w[j - 3], 15)
            p1 = x ^ _rotl32(x, 15) ^ _rotl32(x, 23)
            w.append((p1 ^ _rotl32(w[j - 13], 7) ^ w[j - 6]) & 0xFFFFFFFF)
        w1 = [w[j] ^ w[j + 4] for j in range(64)]
        a, b, c, d, e, f, g, h = v
        for j in range(64):
            tj = 0x79CC4519 if j < 16 else 0x7A879D8A
            ss1 = _rotl32((_rotl32(a, 12) + e + _rotl32(tj, j)) & 0xFFFFFFFF, 7)
            ss2 = ss1 ^ _rotl32(a, 12)
            if j < 16:
                ff = a ^ b ^ c
                gg = e ^ f ^ g
            else:
                ff = (a & b) | (a & c) | (b & c)
                gg = (e & f) | ((~e & 0xFFFFFFFF) & g)
            tt1 = (ff + d + ss2 + w1[j]) & 0xFFFFFFFF
            tt2 = (gg + h + ss1 + w[j]) & 0xFFFFFFFF
            d = c
            c = _rotl32(b, 9)
            b = a
            a = tt1
            h = g
            g = _rotl32(f, 19)
            f = e
            e = (tt2 ^ _rotl32(tt2, 9) ^ _rotl32(tt2, 17)) & 0xFFFFFFFF
        v = [v[0] ^ a, v[1] ^ b, v[2] ^ c, v[3] ^ d,
             v[4] ^ e, v[5] ^ f, v[6] ^ g, v[7] ^ h]
    return b"".join(x.to_bytes(4, "big") for x in v)


# ============================================================================
# SM4 分组密码算法（GB/T 32907-2016）
# ============================================================================

_SM4_SBOX = [
    0xD6, 0x90, 0xE9, 0xFE, 0xCC, 0xE1, 0x3D, 0xB7, 0x16, 0xB6, 0x14, 0xC2, 0x28, 0xFB, 0x2C, 0x05,
    0x2B, 0x67, 0x9A, 0x76, 0x2A, 0xBE, 0x04, 0xC3, 0xAA, 0x44, 0x13, 0x26, 0x49, 0x86, 0x06, 0x99,
    0x9C, 0x42, 0x50, 0xF4, 0x91, 0xEF, 0x98, 0x7A, 0x33, 0x54, 0x0B, 0x43, 0xED, 0xCF, 0xAC, 0x62,
    0xE4, 0xB3, 0x1C, 0xA9, 0xC9, 0x08, 0xE8, 0x95, 0x80, 0xDF, 0x94, 0xFA, 0x75, 0x8F, 0x3F, 0xA6,
    0x47, 0x07, 0xA7, 0xFC, 0xF3, 0x73, 0x17, 0xBA, 0x83, 0x59, 0x3C, 0x19, 0xE6, 0x85, 0x4F, 0xA8,
    0x68, 0x6B, 0x81, 0xB2, 0x71, 0x64, 0xDA, 0x8B, 0xF8, 0xEB, 0x0F, 0x4B, 0x70, 0x56, 0x9D, 0x35,
    0x1E, 0x24, 0x0E, 0x5E, 0x63, 0x58, 0xD1, 0xA2, 0x25, 0x22, 0x7C, 0x3B, 0x01, 0x21, 0x78, 0x87,
    0xD4, 0x00, 0x46, 0x57, 0x9F, 0xD3, 0x27, 0x52, 0x4C, 0x36, 0x02, 0xE7, 0xA0, 0xC4, 0xC8, 0x9E,
    0xEA, 0xBF, 0x8A, 0xD2, 0x40, 0xC7, 0x38, 0xB5, 0xA3, 0xF7, 0xF2, 0xCE, 0xF9, 0x61, 0x15, 0xA1,
    0xE0, 0xAE, 0x5D, 0xA4, 0x9B, 0x34, 0x1A, 0x55, 0xAD, 0x93, 0x32, 0x30, 0xF5, 0x8C, 0xB1, 0xE3,
    0x1D, 0xF6, 0xE2, 0x2E, 0x82, 0x66, 0xCA, 0x60, 0xC0, 0x29, 0x23, 0xAB, 0x0D, 0x53, 0x4E, 0x6F,
    0xD5, 0xDB, 0x37, 0x45, 0xDE, 0xFD, 0x8E, 0x2F, 0x03, 0xFF, 0x6A, 0x72, 0x6D, 0x6C, 0x5B, 0x51,
    0x8D, 0x1B, 0xAF, 0x92, 0xBB, 0xDD, 0xBC, 0x7F, 0x11, 0xD9, 0x5C, 0x41, 0x1F, 0x10, 0x5A, 0xD8,
    0x0A, 0xC1, 0x31, 0x88, 0xA5, 0xCD, 0x7B, 0xBD, 0x2D, 0x74, 0xD0, 0x12, 0xB8, 0xE5, 0xB4, 0xB0,
    0x89, 0x69, 0x97, 0x4A, 0x0C, 0x96, 0x77, 0x7E, 0x65, 0xB9, 0xF1, 0x09, 0xC5, 0x6E, 0xC6, 0x84,
    0x18, 0xF0, 0x7D, 0xEC, 0x3A, 0xDC, 0x4D, 0x20, 0x79, 0xEE, 0x5F, 0x3E, 0xD7, 0xCB, 0x39, 0x48,
]

_SM4_FK = [0xA3B1BAC6, 0x56AA3350, 0x677D9197, 0xB27022DC]
_SM4_CK = [
    0x00070E15, 0x1C232A31, 0x383F464D, 0x545B6269,
    0x70777E85, 0x8C939AA1, 0xA8AFB6BD, 0xC4CBD2D9,
    0xE0E7EEF5, 0xFC030A11, 0x181F262D, 0x343B4249,
    0x50575E65, 0x6C737A81, 0x888F969D, 0xA4ABB2B9,
    0xC0C7CED5, 0xDCE3EAF1, 0xF8FF060D, 0x141B2229,
    0x30373E45, 0x4C535A61, 0x686F767D, 0x848B9299,
    0xA0A7AEB5, 0xBCC3CAD1, 0xD8DFE6ED, 0xF4FB0209,
    0x10171E25, 0x2C333A41, 0x484F565D, 0x646B7279,
]


def _sm4_tau(a):
    """S 盒替换（4 字节并行）。"""
    return ((_SM4_SBOX[(a >> 24) & 0xFF] << 24)
            | (_SM4_SBOX[(a >> 16) & 0xFF] << 16)
            | (_SM4_SBOX[(a >> 8) & 0xFF] << 8)
            | _SM4_SBOX[a & 0xFF])


def _sm4_l(b):
    """线性变换 L。"""
    return b ^ _rotl32(b, 2) ^ _rotl32(b, 10) ^ _rotl32(b, 18) ^ _rotl32(b, 24)


def _sm4_lp(b):
    """密钥扩展线性变换 L'。"""
    return b ^ _rotl32(b, 13) ^ _rotl32(b, 23)


def _sm4_key_schedule(key):
    mk = [int.from_bytes(key[i * 4:i * 4 + 4], "big") for i in range(4)]
    k = [mk[i] ^ _SM4_FK[i] for i in range(4)]
    rk = []
    for i in range(32):
        t = _sm4_tau(k[i + 1] ^ k[i + 2] ^ k[i + 3] ^ _SM4_CK[i])
        nk = (k[i] ^ _sm4_lp(t)) & 0xFFFFFFFF
        rk.append(nk)
        k.append(nk)
    return rk


def _sm4_block(block, rk):
    x = [int.from_bytes(block[i * 4:i * 4 + 4], "big") for i in range(4)]
    for i in range(32):
        t = _sm4_tau(x[i + 1] ^ x[i + 2] ^ x[i + 3] ^ rk[i])
        x.append((x[i] ^ _sm4_l(t)) & 0xFFFFFFFF)
    # 反序变换：输出 (X35, X34, X33, X32)
    return b"".join(x[35 - i].to_bytes(4, "big") for i in range(4))


def _pkcs7_pad(data):
    pad = 16 - (len(data) % 16)
    return data + bytes([pad]) * pad


def _pkcs7_unpad(data):
    if not data or len(data) % 16 != 0:
        raise UserError("解密失败：密文长度不是 16 字节的整数倍")
    pad = data[-1]
    if pad < 1 or pad > 16 or data[-pad:] != bytes([pad]) * pad:
        raise UserError("解密失败：填充校验不通过（密钥、IV、模式或密文不正确）")
    return data[:-pad]


def sm4_encrypt(key, iv, data, mode):
    rk = _sm4_key_schedule(key)
    padded = _pkcs7_pad(data)
    out = bytearray()
    if mode == "ECB":
        for i in range(0, len(padded), 16):
            out += _sm4_block(padded[i:i + 16], rk)
        return bytes(out)
    prev = iv
    for i in range(0, len(padded), 16):
        block = bytes(a ^ b for a, b in zip(padded[i:i + 16], prev))
        enc = _sm4_block(block, rk)
        out += enc
        prev = enc
    return bytes(out)


def sm4_decrypt(key, iv, data, mode):
    if not data or len(data) % 16 != 0:
        raise UserError("解密失败：密文长度不是 16 字节的整数倍")
    rk = _sm4_key_schedule(key)
    rk.reverse()  # 解密使用逆序轮密钥
    out = bytearray()
    if mode == "ECB":
        for i in range(0, len(data), 16):
            out += _sm4_block(data[i:i + 16], rk)
        return _pkcs7_unpad(bytes(out))
    prev = iv
    for i in range(0, len(data), 16):
        block = data[i:i + 16]
        dec = _sm4_block(block, rk)
        out += bytes(a ^ b for a, b in zip(dec, prev))
        prev = block
    return _pkcs7_unpad(bytes(out))


# ============================================================================
# SM2 椭圆曲线公钥密码算法（GB/T 32918，256 位推荐曲线，加解密部分）
# ============================================================================

_SM2_P = 0xFFFFFFFEFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF00000000FFFFFFFFFFFFFFFF
_SM2_A = 0xFFFFFFFEFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF00000000FFFFFFFFFFFFFFFC
_SM2_B = 0x28E9FA9E9D9F5E344D5A9E4BCF6509A7F39789F515AB8F92DDBCBD414D940E93
_SM2_N = 0xFFFFFFFEFFFFFFFFFFFFFFFFFFFFFFFF7203DF6B21C6052B53BBF40939D54123
_SM2_G = (
    0x32C4AE2C1F1981195F9904466A39C9948FE30BBFF2660BE1715A4589334C74C7,
    0xBC3736A2F4F6779C59BDCEE36B692153D0A9877CC62A474002DF32E52139F0A0,
)


def _sm2_on_curve(point):
    if point is None:
        return False
    x, y = point
    if x < 0 or x >= _SM2_P or y < 0 or y >= _SM2_P:
        return False
    return (y * y - (x * x * x + _SM2_A * x + _SM2_B)) % _SM2_P == 0


def _sm2_point_add(p1, p2):
    if p1 is None:
        return p2
    if p2 is None:
        return p1
    x1, y1 = p1
    x2, y2 = p2
    if x1 == x2:
        if (y1 + y2) % _SM2_P == 0:
            return None
        lam = (3 * x1 * x1 + _SM2_A) * pow(2 * y1, _SM2_P - 2, _SM2_P) % _SM2_P
    else:
        lam = (y2 - y1) * pow((x2 - x1) % _SM2_P, _SM2_P - 2, _SM2_P) % _SM2_P
    x3 = (lam * lam - x1 - x2) % _SM2_P
    y3 = (lam * (x1 - x3) - y1) % _SM2_P
    return (x3, y3)


def _sm2_scalar_mul(k, point):
    k %= _SM2_N
    if k == 0 or point is None:
        return None
    result = None
    addend = point
    while k:
        if k & 1:
            result = _sm2_point_add(result, addend)
        addend = _sm2_point_add(addend, addend)
        k >>= 1
    return result


def sm2_generate_keypair():
    """生成 SM2 密钥对：返回 (公钥 hex[04+x+y], 私钥 hex)。"""
    d = secrets.randbelow(_SM2_N - 1) + 1
    x, y = _sm2_scalar_mul(d, _SM2_G)
    pub = "04" + x.to_bytes(32, "big").hex() + y.to_bytes(32, "big").hex()
    return pub, d.to_bytes(32, "big").hex()


def _parse_sm2_public_key(text):
    clean = "".join((text or "").split())
    if clean.startswith("04") and len(clean) == 130:
        body = clean[2:]
    elif len(clean) == 128:
        body = clean
    else:
        raise UserError("SM2 公钥格式不正确：应为 04 开头的 130 位十六进制（65 字节非压缩）或 128 位十六进制（x||y）")
    try:
        raw = bytes.fromhex(body)
    except ValueError:
        raise UserError("SM2 公钥包含非十六进制字符")
    point = (int.from_bytes(raw[:32], "big"), int.from_bytes(raw[32:], "big"))
    if not _sm2_on_curve(point):
        raise UserError("SM2 公钥不在推荐曲线上，请检查是否填错")
    return point


def _parse_sm2_private_key(text):
    clean = "".join((text or "").split())
    if not clean:
        raise UserError("请填写 SM2 私钥（32 字节十六进制）")
    if len(clean) != 64:
        raise UserError("SM2 私钥格式不正确：应为 64 位十六进制（32 字节）")
    try:
        d = int(clean, 16)
    except ValueError:
        raise UserError("SM2 私钥包含非十六进制字符")
    if not (1 <= d < _SM2_N - 1):
        raise UserError("SM2 私钥取值超出有效范围")
    return d


def _sm2_kdf(z, klen):
    out = bytearray()
    ct = 1
    while len(out) < klen:
        out += sm3_digest(z + ct.to_bytes(4, "big"))
        ct += 1
    return bytes(out[:klen])


def _sm2_cipher_mode(text):
    mode = (text or "C1C3C2").strip().upper()
    if mode not in ("C1C3C2", "C1C2C3"):
        raise UserError("SM2 密文格式不受支持（仅支持 C1C3C2 与 C1C2C3）")
    return mode


def sm2_encrypt(public_key_text, plaintext, mode):
    pb = _parse_sm2_public_key(public_key_text)
    klen = len(plaintext)
    if klen == 0:
        raise UserError("请输入要加密的明文")
    while True:
        k = secrets.randbelow(_SM2_N - 1) + 1
        c1 = _sm2_scalar_mul(k, _SM2_G)
        s = _sm2_scalar_mul(k, pb)
        if s is None:
            continue
        x2 = s[0].to_bytes(32, "big")
        y2 = s[1].to_bytes(32, "big")
        t = _sm2_kdf(x2 + y2, klen)
        if all(b == 0 for b in t):
            continue
        c2 = bytes(a ^ b for a, b in zip(plaintext, t))
        c3 = sm3_digest(x2 + plaintext + y2)
        c1_bytes = b"\x04" + c1[0].to_bytes(32, "big") + c1[1].to_bytes(32, "big")
        if mode == "C1C2C3":
            return c1_bytes + c2 + c3
        return c1_bytes + c3 + c2


def _parse_sm2_ciphertext(data, mode):
    def parse_point(raw):
        if len(raw) != 64:
            return None
        point = (int.from_bytes(raw[:32], "big"), int.from_bytes(raw[32:], "big"))
        return point if _sm2_on_curve(point) else None

    parsed = None
    # 优先按标准非压缩点（0x04 前缀，65 字节 C1）解析；兼容省略 0x04 的 64 字节 C1。
    if data and data[0] == 0x04 and len(data) >= 1 + 64 + 32:
        point = parse_point(data[1:65])
        if point is not None:
            parsed = (point, data[65:])
    if parsed is None and len(data) >= 64 + 32:
        point = parse_point(data[:64])
        if point is not None:
            parsed = (point, data[64:])
    if parsed is None:
        raise UserError("SM2 密文中的 C1 点无效或密文格式/长度不正确")
    point, rest = parsed
    if len(rest) < 32:
        raise UserError("SM2 密文过短：缺少 C2 或 C3")
    if mode == "C1C2C3":
        return point, rest[:-32], rest[-32:]
    return point, rest[32:], rest[:32]


def sm2_decrypt(private_key_text, data, mode):
    d = _parse_sm2_private_key(private_key_text)
    point, c2, c3 = _parse_sm2_ciphertext(data, mode)
    s = _sm2_scalar_mul(d, point)
    if s is None:
        raise UserError("SM2 解密失败：C1 点无效")
    x2 = s[0].to_bytes(32, "big")
    y2 = s[1].to_bytes(32, "big")
    t = _sm2_kdf(x2 + y2, len(c2))
    if all(b == 0 for b in t):
        raise UserError("SM2 解密失败：KDF 输出全零")
    msg = bytes(a ^ b for a, b in zip(c2, t))
    u = sm3_digest(x2 + msg + y2)
    if not hmac.compare_digest(u, c3):
        raise UserError("SM2 解密失败：C3 校验不通过（私钥、密文格式或密文内容不匹配）")
    return msg


# ============================================================================
# 编码/格式辅助
# ============================================================================

_ALGO_LABELS = {"sm2": "SM2", "sm3": "SM3", "sm4": "SM4"}
_PARAM_KEYS = {
    "sm2": ("sm2PublicKey", "sm2PrivateKey", "sm2CipherMode"),
    "sm3": (),
    "sm4": ("sm4Key", "sm4Iv", "sm4Mode"),
}


def _s(st, key, default=""):
    v = st.get(key, default)
    return v if isinstance(v, str) else default


def _output_format(st):
    fmt = _s(st, "outputFormat", "hex").strip().lower()
    return "base64" if fmt == "base64" else "hex"


def _encode_output(data, fmt):
    if fmt == "base64":
        return base64.b64encode(data).decode("ascii")
    return data.hex()


def _decode_input(text, fmt, label):
    s = "".join((text or "").split())
    if not s:
        raise UserError("请输入%s" % label)
    if fmt == "base64":
        try:
            return base64.b64decode(s, validate=True)
        except Exception:
            raise UserError("%s不是合法的 Base64 编码" % label)
    try:
        return bytes.fromhex(s)
    except ValueError:
        raise UserError("%s不是合法的十六进制（Hex）编码" % label)


def _parse_sm4_key(text, label, required=True):
    s = "".join((text or "").split())
    if not s:
        if required:
            raise UserError("请填写 SM4 %s" % label)
        return None
    if len(s) != 32:
        raise UserError("SM4 %s需为 32 位十六进制（16 字节），当前 %d 位" % (label, len(s)))
    try:
        return bytes.fromhex(s)
    except ValueError:
        raise UserError("SM4 %s包含非十六进制字符" % label)


def _sm4_mode_of(st):
    mode = _s(st, "sm4Mode", "CBC").strip().upper()
    if mode not in ("CBC", "ECB"):
        raise UserError("SM4 分组模式不受支持（仅支持 CBC 与 ECB）")
    return mode


def _decode_utf8(data, what):
    try:
        return data.decode("utf-8")
    except UnicodeDecodeError:
        raise UserError("%s解密完成，但明文不是有效的 UTF-8 文本，无法在文本框中显示" % what)


# ============================================================================
# 宿主能力调用（JSON-RPC 反向调用 host.call）与配置存储
# ============================================================================

_host_seq = 0
_deferred_requests = collections.deque()


def _send(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False, separators=(",", ":")) + "\n")
    sys.stdout.flush()


def _read_stdin_message():
    while True:
        line = sys.stdin.readline()
        if not line:
            raise RuntimeError("宿主连接已关闭")
        line = line.strip()
        if not line:
            continue
        try:
            return json.loads(line)
        except json.JSONDecodeError:
            continue


def host_call(cap, method, params=None):
    """调用宿主能力；未授权/失败时抛出 UserError（消息为宿主返回的中文说明）。"""
    global _host_seq
    _host_seq += 1
    rid = "host-%d" % _host_seq
    _send({
        "jsonrpc": "2.0",
        "id": rid,
        "method": "host.call",
        "params": {"cap": cap, "method": method, "params": params or {}},
    })
    while True:
        msg = _read_stdin_message()
        if not isinstance(msg, dict):
            continue
        if "method" in msg:
            # 理论串行下不会出现；寄存后由主循环处理，避免丢失宿主请求。
            _deferred_requests.append(msg)
            continue
        if msg.get("id") != rid:
            continue
        if msg.get("error"):
            err = msg["error"]
            raise UserError(err.get("message") or "宿主能力调用失败")
        return msg.get("result")


_CONFIG_KEY = "configs"


def _clean_params(algo, src):
    out = {}
    if not isinstance(src, dict):
        src = {}
    for key in _PARAM_KEYS.get(algo, ()):
        val = src.get(key)
        if isinstance(val, str):
            out[key] = val[:4096]
    if algo == "sm2":
        out.setdefault("sm2CipherMode", "C1C3C2")
        out["sm2CipherMode"] = out["sm2CipherMode"].strip().upper()
        if out["sm2CipherMode"] not in ("C1C3C2", "C1C2C3"):
            out["sm2CipherMode"] = "C1C3C2"
    if algo == "sm4":
        out.setdefault("sm4Mode", "CBC")
        out["sm4Mode"] = out["sm4Mode"].strip().upper()
        if out["sm4Mode"] not in ("CBC", "ECB"):
            out["sm4Mode"] = "CBC"
    return out


def _load_configs():
    res = host_call("storage", "get", {"key": _CONFIG_KEY})
    val = res.get("value") if isinstance(res, dict) else None
    if not isinstance(val, list):
        return []
    out = []
    for item in val:
        if not isinstance(item, dict):
            continue
        cid = item.get("id")
        name = item.get("name")
        algo = item.get("algorithm")
        if not isinstance(cid, str) or not cid or not isinstance(name, str) or not name.strip():
            continue
        if algo not in _ALGO_LABELS:
            continue
        out.append({
            "id": cid,
            "name": name.strip()[:60],
            "algorithm": algo,
            "params": _clean_params(algo, item.get("params")),
            "createdAt": str(item.get("createdAt") or ""),
            "updatedAt": str(item.get("updatedAt") or ""),
        })
    return out


def _save_configs(configs):
    host_call("storage", "set", {"key": _CONFIG_KEY, "value": configs})


def _config_items(configs):
    return [{
        "id": c["id"],
        "name": c["name"],
        "algorithm": c["algorithm"],
        "algorithmLabel": _ALGO_LABELS[c["algorithm"]],
        "updatedAt": c.get("updatedAt", ""),
    } for c in configs]


def _find_config_index(configs, cid):
    for i, c in enumerate(configs):
        if c["id"] == cid:
            return i
    return None


def _snapshot_params(st, algo):
    if algo == "sm2":
        return {
            "sm2PublicKey": _s(st, "sm2PublicKey").strip(),
            "sm2PrivateKey": _s(st, "sm2PrivateKey").strip(),
            "sm2CipherMode": _sm2_cipher_mode(_s(st, "sm2CipherMode", "C1C3C2")),
        }
    if algo == "sm4":
        return {
            "sm4Key": _s(st, "sm4Key").strip(),
            "sm4Iv": _s(st, "sm4Iv").strip(),
            "sm4Mode": _sm4_mode_of(st),
        }
    return {}


def _load_patch(rec):
    patch = {"algorithm": rec["algorithm"], "selectedConfig": rec["id"]}
    patch.update(_clean_params(rec["algorithm"], rec.get("params")))
    return patch


def _validate_config_name(raw):
    name = (raw or "").strip() if isinstance(raw, str) else ""
    if not name:
        raise UserError("请输入配置名称")
    if len(name) > 60:
        raise UserError("配置名称不能超过 60 个字符")
    return name


def _dedupe_name(configs, base):
    existing = {c["name"] for c in configs}
    if base not in existing:
        return base
    stem = base[:50]
    for i in range(2, 1000):
        cand = "%s (%d)" % (stem, i)
        if cand not in existing:
            return cand
    raise UserError("同名配置过多，请先整理已有配置")


def _normalize_imported(obj):
    if not isinstance(obj, dict):
        raise UserError("配置格式不是 JSON 对象")
    if isinstance(obj.get("config"), dict):
        obj = obj["config"]
    name = obj.get("name")
    algo = obj.get("algorithm")
    params = obj.get("params")
    if not isinstance(name, str) or not name.strip():
        raise UserError("配置缺少名称 name")
    if algo not in _ALGO_LABELS:
        raise UserError("配置算法不受支持: %r" % (algo,))
    if not isinstance(params, dict):
        params = {}
    return name.strip()[:60], algo, _clean_params(algo, params)


def _extract_import_records(data):
    if isinstance(data, dict) and isinstance(data.get("configs"), list):
        raw = data["configs"]
    elif isinstance(data, dict) and isinstance(data.get("config"), dict):
        raw = [data]
    elif isinstance(data, dict) and "algorithm" in data and "name" in data:
        raw = [data]
    elif isinstance(data, list):
        raw = data
    else:
        raise UserError("无法识别的配置文件格式（需为导出的 JSON 配置）")
    if not raw:
        raise UserError("配置文件中没有可导入的配置")
    if len(raw) > 200:
        raise UserError("导入配置数量过多（上限 200）")
    return [_normalize_imported(x) for x in raw]


def _merge_imports(configs, records):
    now = _now()
    first_id = ""
    renamed = []
    for name, algo, params in records:
        new_name = _dedupe_name(configs, name)
        if new_name != name:
            renamed.append("%s → %s" % (name, new_name))
        cid = "cfg_" + secrets.token_hex(6)
        configs.append({
            "id": cid,
            "name": new_name,
            "algorithm": algo,
            "params": params,
            "createdAt": now,
            "updatedAt": now,
        })
        if not first_id:
            first_id = cid
    return first_id, renamed


# ============================================================================
# 动作处理器（与插件清单 schema 中的 method 一一对应）
# ============================================================================


def _state(params):
    st = params.get("state")
    return st if isinstance(st, dict) else {}


def h_sm2_generate(params):
    pub, priv = sm2_generate_keypair()
    return {
        "ok": True,
        "state": {"sm2PublicKey": pub, "sm2PrivateKey": priv, "output": ""},
        "message": "已生成 SM2 密钥对（请及时保存配置）",
    }


def h_sm4_generate(params):
    return {
        "ok": True,
        "state": {"sm4Key": secrets.token_hex(16), "sm4Iv": secrets.token_hex(16), "output": ""},
        "message": "已生成随机 SM4 密钥与 IV",
    }


def h_params_copy(params):
    st = _state(params)
    algo = _s(st, "algorithm", "sm2")
    if algo not in ("sm2", "sm4"):
        raise UserError("当前算法没有可复制的参数")
    snap = _snapshot_params(st, algo)
    if not any(v for v in snap.values() if v):
        raise UserError("参数为空，请先生成或填写参数")
    return {
        "ok": True,
        "clipboard": json.dumps(snap, ensure_ascii=False, separators=(",", ":")),
        "message": "已复制参数到剪贴板",
    }


def h_params_paste(params):
    res = host_call("clipboard", "read", {})
    text = res.get("text") if isinstance(res, dict) else ""
    if not isinstance(text, str) or not text.strip():
        raise UserError("剪贴板为空，请先复制参数")
    try:
        obj = json.loads(text)
    except json.JSONDecodeError:
        raise UserError("剪贴板内容不是参数 JSON，请先点击「复制参数」")
    if not isinstance(obj, dict):
        raise UserError("剪贴板内容不是有效的参数 JSON")
    if isinstance(obj.get("params"), dict):
        obj = obj["params"]
    patch = {}
    for key in ("sm2PublicKey", "sm2PrivateKey", "sm2CipherMode", "sm4Key", "sm4Iv", "sm4Mode"):
        val = obj.get(key)
        if isinstance(val, str):
            patch[key] = val.strip()
    if not patch:
        raise UserError("剪贴板内容中没有可识别的参数")
    if "sm2CipherMode" in patch:
        mode = patch["sm2CipherMode"].upper()
        patch["sm2CipherMode"] = mode if mode in ("C1C3C2", "C1C2C3") else "C1C3C2"
    if "sm4Mode" in patch:
        mode = patch["sm4Mode"].upper()
        patch["sm4Mode"] = mode if mode in ("CBC", "ECB") else "CBC"
    return {"ok": True, "state": patch, "message": "已从剪贴板粘贴参数"}


def h_result_copy(params):
    st = _state(params)
    out = _s(st, "output")
    if not out:
        raise UserError("暂无可复制的结果")
    return {"ok": True, "clipboard": out, "message": "已复制结果到剪贴板"}


def h_result_upper(params):
    st = _state(params)
    out = _s(st, "output")
    if not out:
        raise UserError("暂无输出内容")
    upper = out.upper()
    if upper == out:
        return {"ok": True, "message": "输出已是大写"}
    return {"ok": True, "state": {"output": upper}, "message": "已转换为大写"}


def h_io_clear(params):
    return {"ok": True, "state": {"input": "", "output": ""}, "message": "已清空输入与输出"}


def h_crypto_encrypt(params):
    st = _state(params)
    algo = _s(st, "algorithm", "sm2")
    fmt = _output_format(st)
    text = _s(st, "input")
    if not text:
        raise UserError("请输入要加密的明文")
    if algo == "sm2":
        pub = _s(st, "sm2PublicKey")
        if not pub.strip():
            raise UserError("请填写 SM2 公钥，或先点击「生成密钥对」")
        mode = _sm2_cipher_mode(_s(st, "sm2CipherMode", "C1C3C2"))
        raw = sm2_encrypt(pub, text.encode("utf-8"), mode)
        out = _encode_output(raw, fmt)
        return {
            "ok": True,
            "state": {"output": out},
            "message": "SM2 加密完成（%s 密文）" % fmt.upper(),
        }
    if algo == "sm4":
        key = _parse_sm4_key(_s(st, "sm4Key"), "密钥")
        mode = _sm4_mode_of(st)
        iv = None
        if mode == "CBC":
            iv = _parse_sm4_key(_s(st, "sm4Iv"), "初始向量 IV")
        raw = sm4_encrypt(key, iv, text.encode("utf-8"), mode)
        return {
            "ok": True,
            "state": {"output": _encode_output(raw, fmt)},
            "message": "SM4-%s 加密完成（%s 密文）" % (mode, fmt.upper()),
        }
    raise UserError("SM3 不支持加密，请切换到 SM3 页签使用「计算哈希」")


def h_crypto_decrypt(params):
    st = _state(params)
    algo = _s(st, "algorithm", "sm2")
    fmt = _output_format(st)
    text = _s(st, "input")
    if not text.strip():
        raise UserError("请输入要解密的密文")
    raw = _decode_input(text, fmt, "密文")
    if algo == "sm2":
        priv = _s(st, "sm2PrivateKey")
        if not priv.strip():
            raise UserError("请填写 SM2 私钥")
        mode = _sm2_cipher_mode(_s(st, "sm2CipherMode", "C1C3C2"))
        msg = sm2_decrypt(priv, raw, mode)
        plain = _decode_utf8(msg, "SM2 ")
        return {"ok": True, "state": {"output": plain}, "message": "SM2 解密完成"}
    if algo == "sm4":
        key = _parse_sm4_key(_s(st, "sm4Key"), "密钥")
        mode = _sm4_mode_of(st)
        iv = None
        if mode == "CBC":
            iv = _parse_sm4_key(_s(st, "sm4Iv"), "初始向量 IV")
        msg = sm4_decrypt(key, iv, raw, mode)
        plain = _decode_utf8(msg, "SM4-%s " % mode)
        return {"ok": True, "state": {"output": plain}, "message": "SM4-%s 解密完成" % mode}
    raise UserError("SM3 不支持解密，请切换到 SM3 页签使用「计算哈希」")


def h_crypto_hash(params):
    st = _state(params)
    if _s(st, "algorithm", "sm2") != "sm3":
        raise UserError("请切换到 SM3 页签计算哈希")
    text = _s(st, "input")
    if not text:
        raise UserError("请输入要计算哈希的内容")
    digest = sm3_digest(text.encode("utf-8"))
    out = _encode_output(digest, _output_format(st))
    return {"ok": True, "state": {"output": out}, "message": "SM3 哈希计算完成（256 位）"}


def h_configs_list(params):
    st = _state(params)
    configs = _load_configs()
    selected = _s(st, "selectedConfig")
    if _find_config_index(configs, selected) is None:
        selected = configs[0]["id"] if configs else ""
    return {
        "ok": True,
        "state": {"configs": _config_items(configs), "selectedConfig": selected},
    }


def h_configs_save(params):
    st = _state(params)
    name = _validate_config_name(params.get("prompt"))
    algo = _s(st, "algorithm", "sm2")
    if algo not in _ALGO_LABELS:
        raise UserError("当前算法不受支持")
    snap = _snapshot_params(st, algo)
    configs = _load_configs()
    selected_id = _s(st, "selectedConfig")
    idx = _find_config_index(configs, selected_id)
    now = _now()
    if idx is not None and configs[idx]["name"] == name:
        configs[idx]["algorithm"] = algo
        configs[idx]["params"] = snap
        configs[idx]["updatedAt"] = now
        cid = configs[idx]["id"]
        msg = "配置已更新: %s" % name
    else:
        for c in configs:
            if c["name"] == name:
                raise UserError("配置名称已存在: %s（请换一个名称，或先加载该配置后再保存）" % name)
        cid = "cfg_" + secrets.token_hex(6)
        configs.append({
            "id": cid, "name": name, "algorithm": algo, "params": snap,
            "createdAt": now, "updatedAt": now,
        })
        msg = "配置已保存: %s" % name
    _save_configs(configs)
    return {
        "ok": True,
        "state": {"configs": _config_items(configs), "selectedConfig": cid},
        "message": msg,
    }


def h_configs_load(params):
    st = _state(params)
    configs = _load_configs()
    selected = _s(st, "selectedConfig")
    idx = _find_config_index(configs, selected)
    if idx is None:
        raise UserError("请先选择要加载的配置")
    rec = configs[idx]
    return {
        "ok": True,
        "state": _load_patch(rec),
        "message": "已加载配置: %s（%s）" % (rec["name"], _ALGO_LABELS[rec["algorithm"]]),
    }


def h_configs_delete(params):
    st = _state(params)
    configs = _load_configs()
    selected = _s(st, "selectedConfig")
    idx = _find_config_index(configs, selected)
    if idx is None:
        raise UserError("请先选择要删除的配置")
    removed = configs.pop(idx)
    _save_configs(configs)
    next_sel = configs[0]["id"] if configs else ""
    return {
        "ok": True,
        "state": {"configs": _config_items(configs), "selectedConfig": next_sel},
        "message": "已删除配置: %s" % removed["name"],
    }


def h_configs_rename(params):
    st = _state(params)
    new_name = _validate_config_name(params.get("prompt"))
    configs = _load_configs()
    selected = _s(st, "selectedConfig")
    idx = _find_config_index(configs, selected)
    if idx is None:
        raise UserError("请先选择要编辑的配置")
    old_name = configs[idx]["name"]
    if new_name == old_name:
        raise UserError("新名称与原名称相同")
    for i, c in enumerate(configs):
        if i != idx and c["name"] == new_name:
            raise UserError("配置名称已存在: %s" % new_name)
    configs[idx]["name"] = new_name
    configs[idx]["updatedAt"] = _now()
    _save_configs(configs)
    return {
        "ok": True,
        "state": {"configs": _config_items(configs), "selectedConfig": configs[idx]["id"]},
        "message": "已重命名配置: %s → %s" % (old_name, new_name),
    }


def h_configs_export(params):
    st = _state(params)
    configs = _load_configs()
    selected = _s(st, "selectedConfig")
    idx = _find_config_index(configs, selected)
    if idx is None:
        raise UserError("请先选择要导出的配置")
    rec = configs[idx]
    payload = {
        "type": "termlink.crypto.config",
        "version": 1,
        "exportedAt": _now(),
        "config": {
            "name": rec["name"],
            "algorithm": rec["algorithm"],
            "params": rec["params"],
        },
    }
    content = json.dumps(payload, ensure_ascii=False, indent=2)
    safe = re.sub(r'[\\/:*?"<>|\s]+', "_", rec["name"]).strip("._") or "config"
    return {
        "ok": True,
        "file": {"name": "termlink-crypto-%s.json" % safe[:40], "content": content},
        "message": "已导出配置: %s" % rec["name"],
    }


def h_configs_import(params):
    file_obj = params.get("file")
    if not isinstance(file_obj, dict) or not isinstance(file_obj.get("content"), str):
        raise UserError("未选择要导入的配置文件")
    try:
        data = json.loads(file_obj["content"])
    except json.JSONDecodeError as e:
        raise UserError("导入文件不是合法的 JSON: %s" % e)
    records = _extract_import_records(data)
    configs = _load_configs()
    first_id, renamed = _merge_imports(configs, records)
    _save_configs(configs)
    msg = "已导入 %d 个配置" % len(records)
    if renamed:
        msg += "（重名已自动改名: %s）" % "、".join(renamed)
    return {
        "ok": True,
        "state": {"configs": _config_items(configs), "selectedConfig": first_id},
        "message": msg,
    }


def h_configs_share(params):
    st = _state(params)
    configs = _load_configs()
    selected = _s(st, "selectedConfig")
    idx = _find_config_index(configs, selected)
    if idx is None:
        raise UserError("请先选择要分享的配置")
    rec = configs[idx]
    payload = {"name": rec["name"], "algorithm": rec["algorithm"], "params": rec["params"]}
    raw = json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
    code = "TLCRYPTO1:" + base64.b64encode(raw).decode("ascii")
    return {
        "ok": True,
        "clipboard": code,
        "message": "分享码已复制到剪贴板（包含密钥/私钥，请仅通过可信渠道分享）",
    }


def h_configs_import_share(params):
    prompt = params.get("prompt")
    if not isinstance(prompt, str) or not prompt.strip():
        raise UserError("请粘贴分享码")
    text = "".join(prompt.split())
    prefix = "TLCRYPTO1:"
    if not text.startswith(prefix):
        raise UserError("分享码格式不正确（应以 TLCRYPTO1: 开头）")
    try:
        raw = base64.b64decode(text[len(prefix):], validate=True)
        data = json.loads(raw.decode("utf-8"))
    except Exception:
        raise UserError("分享码已损坏或格式不正确")
    rec = _normalize_imported(data)
    configs = _load_configs()
    first_id, renamed = _merge_imports(configs, [rec])
    _save_configs(configs)
    msg = "已导入分享配置: %s" % (renamed[0] if renamed else rec[0])
    return {
        "ok": True,
        "state": {"configs": _config_items(configs), "selectedConfig": first_id},
        "message": msg,
    }


HANDLERS = {
    "sm2.generateKeyPair": h_sm2_generate,
    "sm4.generateKey": h_sm4_generate,
    "params.copy": h_params_copy,
    "params.paste": h_params_paste,
    "result.copy": h_result_copy,
    "result.upper": h_result_upper,
    "io.clear": h_io_clear,
    "crypto.encrypt": h_crypto_encrypt,
    "crypto.decrypt": h_crypto_decrypt,
    "crypto.hash": h_crypto_hash,
    "configs.list": h_configs_list,
    "configs.save": h_configs_save,
    "configs.load": h_configs_load,
    "configs.delete": h_configs_delete,
    "configs.rename": h_configs_rename,
    "configs.export": h_configs_export,
    "configs.import": h_configs_import,
    "configs.share": h_configs_share,
    "configs.importShare": h_configs_import_share,
}


def handle_request(req):
    method = req.get("method")
    handler = HANDLERS.get(method)
    if handler is None:
        raise LookupError(method)
    params = req.get("params")
    if not isinstance(params, dict):
        params = {}
    try:
        return handler(params)
    except UserError as e:
        return {"ok": False, "message": str(e)}
    except Exception as e:  # 兜底: 不因单次异常让插件进程退出
        return {"ok": False, "message": "插件内部错误: %s" % e}


def _serve():
    while True:
        if _deferred_requests:
            msg = _deferred_requests.popleft()
        else:
            msg = _read_stdin_message()
        if not isinstance(msg, dict) or "method" not in msg:
            continue
        rid = msg.get("id")
        try:
            result = handle_request(msg)
            _send({"jsonrpc": "2.0", "id": rid, "result": result})
        except LookupError as e:
            _send({"jsonrpc": "2.0", "id": rid, "error": {"code": -32601, "message": "未知方法: %s" % e}})
        except Exception as e:
            _send({"jsonrpc": "2.0", "id": rid, "error": {"code": -32000, "message": "插件内部错误: %s" % e}})


# ============================================================================
# 自检（python server.py --self-test）：标准向量 + 往返验证
# ============================================================================


def _self_test():
    # SM3 标准测试向量
    assert sm3_digest(b"abc").hex() == "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0", "SM3 abc 向量失败"
    assert sm3_digest(b"abcd" * 16).hex() == "debe9ff92275b8a138604889c18e5a4d6fdb70e5387e5765293dcba39c0c5732", "SM3 多块向量失败"
    # SM4 标准测试向量
    key = bytes.fromhex("0123456789abcdeffedcba9876543210")
    rk = _sm4_key_schedule(key)
    ct = _sm4_block(key, rk)
    assert ct.hex() == "681edf34d206965e86b3e94f536e4246", "SM4 单块向量失败: %s" % ct.hex()
    ct = sm4_encrypt(key, b"\x00" * 16, b"hello sm4", "CBC")
    assert sm4_decrypt(key, b"\x00" * 16, ct, "CBC") == b"hello sm4"
    ct = sm4_encrypt(key, None, "中文测试".encode("utf-8"), "ECB")
    assert sm4_decrypt(key, None, ct, "ECB") == "中文测试".encode("utf-8")
    # SM2 密钥生成/加解密（两种密文顺序 + 篡改校验）
    pub, priv = sm2_generate_keypair()
    assert _sm2_on_curve(_parse_sm2_public_key(pub)), "SM2 公钥不在曲线上"
    for mode in ("C1C3C2", "C1C2C3"):
        msg = ("SM2 测试消息 / " + mode).encode("utf-8")
        enc = sm2_encrypt(pub, msg, mode)
        assert sm2_decrypt(priv, enc, mode) == msg, "SM2 %s 往返失败" % mode
        tampered = bytearray(enc)
        tampered[-1] ^= 0x01
        try:
            sm2_decrypt(priv, tampered, mode)
            raise AssertionError("SM2 篡改密文未被发现")
        except UserError:
            pass
    other_pub, other_priv = sm2_generate_keypair()
    enc = sm2_encrypt(pub, b"secret", "C1C3C2")
    try:
        sm2_decrypt(other_priv, enc, "C1C3C2")
        raise AssertionError("SM2 错误私钥未报错")
    except UserError:
        pass
    # 省略 04 前缀的 C1 兼容
    enc = sm2_encrypt(pub, b"legacy", "C1C3C2")
    assert sm2_decrypt(priv, enc[1:], "C1C3C2") == b"legacy", "SM2 省略 04 前缀兼容失败"
    print("SELFTEST_OK")


def main():
    if "--self-test" in sys.argv[1:]:
        _self_test()
        return
    try:
        _serve()
    except KeyboardInterrupt:
        pass
    except BrokenPipeError:
        pass


if __name__ == "__main__":
    main()
