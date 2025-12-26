# Modbus Server Simulator
# Requiere: pip install pymodbus

from pymodbus.server.sync import StartTcpServer
from pymodbus.device import ModbusDeviceIdentification
from pymodbus.datastore import ModbusSequentialDataBlock, ModbusSlaveContext, ModbusServerContext
import logging
import threading
import time
import random

logging.basicConfig()
log = logging.getLogger()
log.setLevel(logging.INFO)

def update_values(context):
    """Actualiza valores periódicamente para simular cambios"""
    register = 3  # Holding registers
    slave_id = 1
    address = 40000
    
    while True:
        # Simular cambios en registros
        values = [random.randint(0, 65535) for _ in range(20)]
        context[slave_id].setValues(register, address, values)
        time.sleep(2)

def run_server():
    # Crear bloques de datos (100 registros cada uno)
    # di = discrete inputs, co = coils, hr = holding registers, ir = input registers
    store = ModbusSlaveContext(
        di=ModbusSequentialDataBlock(0, [0]*10000),      # Discrete Inputs: 10000-19999
        co=ModbusSequentialDataBlock(0, [0]*10000),       # Coils: 0-9999
        hr=ModbusSequentialDataBlock(0, [100]*10000),    # Holding Registers: 40000-49999
        ir=ModbusSequentialDataBlock(0, [200]*10000)     # Input Registers: 30000-39999
    )
    
    context = ModbusServerContext(slaves={1: store}, single=False)
    
    # Información del dispositivo
    identity = ModbusDeviceIdentification()
    identity.VendorName = 'Sparkplug Test'
    identity.ProductCode = 'MODSIM'
    identity.VendorUrl = 'https://github.com/fabianmerino/sparkplug-host-app'
    identity.ProductName = 'Modbus Test Server'
    identity.ModelName = 'Simulator 001'
    identity.MajorMinorRevision = '1.0.0'
    
    # Iniciar thread para actualizar valores
    updater = threading.Thread(target=update_values, args=(context,))
    updater.daemon = True
    updater.start()
    
    print("=" * 50)
    print("Modbus TCP Server Simulator")
    print("=" * 50)
    print("Address: 127.0.0.1:5020")
    print("Slave ID: 1")
    print("")
    print("Configured Registers:")
    print("  Coils:            0-9999")
    print("  Discrete Inputs:  10000-19999")
    print("  Input Registers:  30000-39999")
    print("  Holding Registers: 40000-49999")
    print("")
    print("Values update every 2 seconds")
    print("=" * 50)
    print("")
    
    # Iniciar servidor
    StartTcpServer(context, identity=identity, address=("127.0.0.1", 5020))

if __name__ == "__main__":
    run_server()
