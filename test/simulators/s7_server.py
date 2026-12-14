"""Siemens S7 simulator for the Edge Node (python-snap7 >= 2).

Serves the areas used by config/s7_config.yaml on TCP port 102 (S7 is
always 102, so this needs root or CAP_NET_BIND_SERVICE):

  DB1: Temperature REAL@0, Pressure REAL@4, MotorSpeed INT@8
  DB2: ProductionCount DINT/UDINT@0, BatchNumber STRING[20]@4
  DB3: AlarmCode WORD@0
  I0.0-I1.0 inputs, Q0.0-Q0.2 outputs, M0.0/M0.1 and MB10 markers

Measurements change every second; writable values keep what a client wrote.

    pip install "python-snap7>=2"
    sudo python s7_server.py
"""

import argparse
import logging
import random
import struct
import time

import snap7
from snap7.type import SrvArea


def buffer(size):
    # python-snap7 >= 2 serves bytearrays in place (a ctypes array is copied).
    return bytearray(size)


def put(buf, offset, data):
    buf[offset:offset + len(data)] = data


def s7_string(value, capacity):
    raw = value.encode("ascii")[:capacity]
    return bytes([capacity, len(raw)]) + raw + bytes(capacity - len(raw))


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--port", type=int, default=102)
    args = parser.parse_args()

    db1, db2, db3 = buffer(16), buffer(32), buffer(8)
    inputs, outputs, markers = buffer(4), buffer(4), buffer(16)

    put(db1, 8, struct.pack(">h", 1500))
    put(db2, 4, s7_string("BATCH-001", 20))

    server = snap7.server.Server()
    server.register_area(SrvArea.DB, 1, db1)
    server.register_area(SrvArea.DB, 2, db2)
    server.register_area(SrvArea.DB, 3, db3)
    server.register_area(SrvArea.PE, 0, inputs)
    server.register_area(SrvArea.PA, 0, outputs)
    server.register_area(SrvArea.MK, 0, markers)
    server.start(tcp_port=args.port)
    logging.info("S7 simulator listening on port %d", args.port)

    count = 0
    try:
        while True:
            count += random.randint(1, 5)
            put(db1, 0, struct.pack(">f", 20 + random.random() * 5))
            put(db1, 4, struct.pack(">f", 1.0 + random.random() * 0.2))
            put(db2, 0, struct.pack(">I", count))
            put(db3, 0, struct.pack(">H", random.choice([0, 0, 0, 17])))
            inputs[0] = random.getrandbits(3)
            markers[0] = (markers[0] & 0xFD) | (random.getrandbits(1) << 1)
            time.sleep(1)
    except KeyboardInterrupt:
        pass
    finally:
        server.stop()
        server.destroy()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(message)s")
    main()
