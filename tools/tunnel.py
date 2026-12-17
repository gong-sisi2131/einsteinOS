"""A TCP forwarder standing in for the ssh tunnel (ssh -L LISTEN:127.0.0.1:TARGET) in a test:
kill -9 it to drop the tunnel the way a dead ssh does, start it again to reconnect.

    python3 tunnel.py LISTEN_PORT TARGET_PORT [BYTES_PER_SECOND]

BYTES_PER_SECOND: the tunnel carries no more than that each way, as a slow ssh path does.
"""
import socket
import sys
import threading
import time

RATE = float(sys.argv[3]) if len(sys.argv) > 3 else 0


def pump(a, b):
    try:
        while True:
            d = a.recv(65536 if not RATE else max(1024, int(RATE / 20)))
            if not d:
                break
            b.sendall(d)
            if RATE:
                time.sleep(len(d) / RATE)
    except OSError:
        pass
    for s in (a, b):
        try:
            s.shutdown(socket.SHUT_RDWR)
        except OSError:
            pass


srv = socket.socket()
srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", int(sys.argv[1])))
srv.listen(8)
while True:
    c, _ = srv.accept()
    t = socket.create_connection(("127.0.0.1", int(sys.argv[2])))
    threading.Thread(target=pump, args=(c, t), daemon=True).start()
    threading.Thread(target=pump, args=(t, c), daemon=True).start()
