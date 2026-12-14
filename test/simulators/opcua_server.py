# OPC-UA Server Simulator
# Requiere: pip install asyncua
# Los NodeIds son strings (ns=<idx>;s=SIDESAL.despacho.<Nombre>), como en
# config/opcua_devices.yaml.

import asyncio
import random

from asyncua import Server, ua


async def main():
    server = Server()
    await server.init()

    # Configurar endpoint
    server.set_endpoint("opc.tcp://127.0.0.1:49320/freeopcua/server/")
    server.set_server_name("Sparkplug OPC-UA Test Server")

    # Configurar políticas de seguridad (None para testing)
    server.set_security_policy([ua.SecurityPolicyType.NoSecurity])

    # Registrar namespace
    uri = "http://sparkplug.test/opcua"
    idx = await server.register_namespace(uri)

    print("=" * 50)
    print("OPC-UA Server Simulator")
    print("=" * 50)
    print("Endpoint: opc.tcp://127.0.0.1:49320/freeopcua/server/")
    print(f"Namespace: {idx} ({uri})")
    print("Security: None (for testing)")
    print("")

    # Crear estructura de objetos
    # Root > SIDESAL > despacho
    sidesal = await server.nodes.objects.add_object(idx, "SIDESAL")
    despacho = await sidesal.add_object(idx, "despacho")

    # Agregar variables con valores simulados
    print("Creating variables:")

    # Variable Boolean
    alcohol_ft02 = await despacho.add_variable(
        ua.NodeId("SIDESAL.despacho.ALCOHOL_FT02_TOTAL", idx), "ALCOHOL_FT02_TOTAL",
        True
    )
    await alcohol_ft02.set_writable()
    print(f"  ✓ ns={idx};s=SIDESAL.despacho.ALCOHOL_FT02_TOTAL (Boolean)")

    # Variable Int32/UInt32
    estacion_comando = await despacho.add_variable(
        ua.NodeId("SIDESAL.despacho.ESTACION_A_COMANDO_ACCION", idx), "ESTACION_A_COMANDO_ACCION",
        ua.Variant(0, ua.VariantType.UInt32)
    )
    await estacion_comando.set_writable()
    print(f"  ✓ ns={idx};s=SIDESAL.despacho.ESTACION_A_COMANDO_ACCION (UInt32)")

    # Variables adicionales para pruebas
    temperature = await despacho.add_variable(
        ua.NodeId("SIDESAL.despacho.Temperature", idx), "Temperature", 25.5)
    await temperature.set_writable()
    print(f"  ✓ ns={idx};s=SIDESAL.despacho.Temperature (Double)")

    pressure = await despacho.add_variable(
        ua.NodeId("SIDESAL.despacho.Pressure", idx), "Pressure", 101.325)
    await pressure.set_writable()
    print(f"  ✓ ns={idx};s=SIDESAL.despacho.Pressure (Double)")

    flow_rate = await despacho.add_variable(
        ua.NodeId("SIDESAL.despacho.FlowRate", idx), "FlowRate", 150.0)
    await flow_rate.set_writable()
    print(f"  ✓ ns={idx};s=SIDESAL.despacho.FlowRate (Double)")

    status = await despacho.add_variable(
        ua.NodeId("SIDESAL.despacho.Status", idx), "Status", "Running")
    await status.set_writable()
    print(f"  ✓ ns={idx};s=SIDESAL.despacho.Status (String)")

    print("")
    print("Server started. Press Ctrl+C to stop.")
    print("=" * 50)
    print("")

    async with server:
        # Actualizar valores periódicamente
        counter = 0
        while True:
            await asyncio.sleep(2)

            # Simular cambios en valores
            temp_val = 20.0 + random.uniform(-5, 5)
            await temperature.write_value(temp_val)

            pressure_val = 101.0 + random.uniform(-2, 2)
            await pressure.write_value(pressure_val)

            flow_val = 150.0 + random.uniform(-20, 20)
            await flow_rate.write_value(flow_val)

            # Toggle boolean
            current_bool = await alcohol_ft02.read_value()
            await alcohol_ft02.write_value(not current_bool)

            # Incrementar contador
            counter += 1
            await estacion_comando.write_value(ua.Variant(counter, ua.VariantType.UInt32))

            if counter % 10 == 0:
                print(f"Values updated (cycle {counter})")

if __name__ == "__main__":
    try:
        asyncio.run(main())
    except KeyboardInterrupt:
        print("\nServer stopped by user")
