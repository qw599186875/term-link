# -*- coding: utf-8 -*-
"""tlbx 远端代理(Python 3 内联版)。

经 SSH exec 通道运行, 在 stdin/stdout 上承载 mux 协议(与内置 Go helper 完全一致),
代为连接目标 TCP 地址。stdout 只输出二进制协议, 不要 print 任何调试信息。
"""
import asyncio
import struct
import sys

MAGIC = b"TLBX\x01\x00\x00\x00"
INITIAL_WINDOW = 256 * 1024
MAX_CHUNK = 32 * 1024
F_OPEN, F_OPEN_OK, F_OPEN_ERR, F_DATA, F_WINDOW, F_CLOSE = 1, 2, 3, 4, 5, 6

stdin = sys.stdin.buffer
stdout = sys.stdout.buffer


async def write_frame(typ, sid, payload=b""):
    """写出一帧: type(1) + streamID(4) + length(4) + payload。"""
    stdout.write(bytes((typ,)) + struct.pack(">II", sid, len(payload)) + payload)
    # 同步刷出(管道/无缓冲场景下确保对端尽快收到); 单帧不超过 32KB, 阻塞时间很短。
    stdout.flush()


def read_exact_sync(n):
    """在阻塞线程中从 stdin 读满 n 字节; EOF 返回 None。"""
    chunks = []
    remain = n
    while remain > 0:
        chunk = stdin.read(remain)
        if not chunk:
            return None
        chunks.append(chunk)
        remain -= len(chunk)
    return b"".join(chunks)


class Stream:
    """一条多路复用流, 对应一个远端 TCP 连接。"""

    def __init__(self, sid, reader, writer):
        self.sid = sid
        self.reader = reader
        self.writer = writer
        self.buf = bytearray()
        self.data_event = asyncio.Event()
        self.credit_event = asyncio.Event()
        self.send_credits = INITIAL_WINDOW
        self.remote_closed = False
        self.closed = False

    def push_data(self, data):
        """收到对端 DATA: 追加到缓冲, 交给 pump_to_socket 写 socket。"""
        if not self.closed and not self.remote_closed:
            self.buf.extend(data)
        self.data_event.set()

    def add_credit(self, n):
        """收到对端 WINDOW: 归还发送额度。"""
        self.send_credits += n
        self.credit_event.set()

    def mark_remote_closed(self):
        """收到对端 CLOSE: 读完缓冲后结束。"""
        self.remote_closed = True
        self.data_event.set()

    async def close(self):
        """关闭流: 关闭 socket 并通知对端。可重复调用。"""
        if self.closed:
            return
        self.closed = True
        self.data_event.set()
        self.credit_event.set()
        try:
            if self.writer is not None:
                self.writer.close()
        except Exception:
            pass
        try:
            await write_frame(F_CLOSE, self.sid)
        except Exception:
            pass

    async def pump_from_socket(self):
        """socket -> 对端: 读 socket 数据, 受发送额度限制后发 DATA 帧。"""
        try:
            while True:
                data = await self.reader.read(MAX_CHUNK)
                if not data:
                    break
                view = memoryview(data)
                while view and not self.closed:
                    while self.send_credits <= 0 and not self.closed:
                        self.credit_event.clear()
                        await self.credit_event.wait()
                    if self.closed:
                        break
                    n = min(len(view), self.send_credits, MAX_CHUNK)
                    self.send_credits -= n
                    await write_frame(F_DATA, self.sid, bytes(view[:n]))
                    view = view[n:]
        except Exception:
            pass
        await self.close()

    async def pump_to_socket(self):
        """对端 -> socket: 消费缓冲写入 socket, 写完后回 WINDOW 归还额度。"""
        try:
            while True:
                while not self.buf and not self.remote_closed and not self.closed:
                    self.data_event.clear()
                    await self.data_event.wait()
                if self.closed:
                    return
                if self.buf:
                    data = bytes(self.buf)
                    self.buf.clear()
                    self.writer.write(data)
                    await self.writer.drain()
                    await write_frame(F_WINDOW, self.sid, struct.pack(">I", len(data)))
                    continue
                if self.remote_closed:
                    return
        except Exception:
            pass
        finally:
            await self.close()


async def handle_open(sid, host, port, streams):
    """处理对端 OPEN: 连接目标并回 OPEN_OK/OPEN_ERR, 成功后启动双向泵。"""
    try:
        reader, writer = await asyncio.wait_for(asyncio.open_connection(host, port), timeout=10)
    except Exception as e:
        msg = ("连接 %s:%d 失败: %s" % (host, port, e)).encode("utf-8", "replace")
        await write_frame(F_OPEN_ERR, sid, msg)
        return
    st = Stream(sid, reader, writer)
    streams[sid] = st
    try:
        await write_frame(F_OPEN_OK, sid)
    except Exception:
        await st.close()
        return
    asyncio.create_task(st.pump_from_socket())
    asyncio.create_task(st.pump_to_socket())


async def main():
    loop = asyncio.get_running_loop()
    # 握手: 先写后读, 避免双方同时阻塞在写。
    stdout.write(MAGIC)
    stdout.flush()
    hs = await loop.run_in_executor(None, read_exact_sync, len(MAGIC))
    if hs != MAGIC:
        return

    streams = {}
    while True:
        # 读取是阻塞的(SSH 管道), 放到线程池避免卡住事件循环里的数据转发。
        hdr = await loop.run_in_executor(None, read_exact_sync, 9)
        if hdr is None:
            break
        typ = hdr[0]
        sid, plen = struct.unpack(">II", hdr[1:9])
        payload = b""
        if plen:
            payload = await loop.run_in_executor(None, read_exact_sync, plen)
            if payload is None:
                break
        if typ == F_OPEN:
            if len(payload) < 4:
                continue
            hlen = struct.unpack(">H", payload[:2])[0]
            if 2 + hlen + 2 > len(payload):
                continue
            host = payload[2:2 + hlen].decode("utf-8", "replace")
            port = struct.unpack(">H", payload[2 + hlen:4 + hlen])[0]
            asyncio.create_task(handle_open(sid, host, port, streams))
        elif typ == F_DATA:
            st = streams.get(sid)
            if st is not None:
                st.push_data(payload)
        elif typ == F_WINDOW:
            st = streams.get(sid)
            if st is not None and len(payload) >= 4:
                st.add_credit(struct.unpack(">I", payload[:4])[0])
        elif typ == F_CLOSE:
            st = streams.get(sid)
            if st is not None:
                st.mark_remote_closed()

    # 对端关闭(SSH 通道结束): 关闭全部远端连接。
    for st in list(streams.values()):
        await st.close()


if __name__ == "__main__":
    try:
        asyncio.run(main())
    except KeyboardInterrupt:
        pass
