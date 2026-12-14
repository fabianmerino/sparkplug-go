"""Modbus TCP simulator for the Edge Node (pymodbus 3.6 - 3.8).

Serves slave 1 on 127.0.0.1:5020 with the raw PDU addresses used by
config/modbus_devices.yaml (coils 0.., discrete inputs 10000..,
input registers 30000.., holding registers 40000..). Input registers and
discrete inputs change every 2 seconds; coils and holding registers keep
whatever a client (for example a DCMD from the host) writes.

    pip install "pymodbus>=3.6,<3.9"   # 3.9+ deprecates the datastore API used here
    python modbus_server.py [--host 0.0.0.0] [--port 5020]
"""

import argparse
import asyncio
import logging
import random
import struct

from pymodbus.datastore import (
    ModbusSequentialDataBlock,
    ModbusServerContext,
    ModbusSlaveContext,
)
from pymodbus.server import StartAsyncTcpServer

SLAVE_ID = 1
SIZE = 40100  # covers every address in config/modbus_devices.yaml

# Function codes used by ModbusSlaveContext.setValues/getValues.
COILS, DISCRETE_INPUTS, HOLDING, INPUT = 1, 2, 3, 4


def words_u32(value):
    return [(value >> 16) & 0xFFFF, value & 0xFFFF]


def words_f32(value):
    hi, lo = struct.unpack(">HH", struct.pack(">f", value))
    return [hi, lo]


def initial_holding():
    regs = [100, 200, 300, 400]                           # UINT16
    regs += [v & 0xFFFF for v in (-1, -100, 50, 0)]      # INT16
    regs += words_u32(70000) + words_u32(123456)          # UINT32
    regs += words_u32(-5 & 0xFFFFFFFF) + words_u32(42)    # INT32
    regs += words_f32(3.5) + words_f32(-12.25)            # FLOAT32
    return regs


async def update_values(device, interval):
    tick = 0
    while True:
        tick += 1
        regs = [random.randint(0, 65535) for _ in range(4)]
        regs += [random.randint(-1000, 1000) & 0xFFFF for _ in range(4)]
        regs += words_u32(random.randint(0, 2**32 - 1)) + words_u32(tick)
        regs += words_u32(random.randint(-(2**31), 2**31 - 1) & 0xFFFFFFFF)
        regs += words_u32(-tick & 0xFFFFFFFF)
        regs += words_f32(20 + random.random() * 5) + words_f32(tick * 0.5)
        device.setValues(INPUT, 30000, regs)
        device.setValues(DISCRETE_INPUTS, 10000, [random.random() > 0.5 for _ in range(16)])
        logging.info("tick %d: input_reg01=%d input_reg10=%d", tick, regs[0], tick)
        await asyncio.sleep(interval)


async def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=5020)
    parser.add_argument("--interval", type=float, default=2.0)
    args = parser.parse_args()

    device = ModbusSlaveContext(
        di=ModbusSequentialDataBlock(0, [False] * SIZE),
        co=ModbusSequentialDataBlock(0, [False] * SIZE),
        hr=ModbusSequentialDataBlock(0, [0] * SIZE),
        ir=ModbusSequentialDataBlock(0, [0] * SIZE),
    )
    device.setValues(HOLDING, 40000, initial_holding())
    device.setValues(COILS, 0, [True, False] * 8)
    context = ModbusServerContext(slaves={SLAVE_ID: device}, single=False)

    logging.info("Modbus TCP simulator on %s:%d (slave %d)", args.host, args.port, SLAVE_ID)
    updater = asyncio.create_task(update_values(device, args.interval))
    try:
        await StartAsyncTcpServer(context=context, address=(args.host, args.port))
    finally:
        updater.cancel()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(message)s")
    asyncio.run(main())
