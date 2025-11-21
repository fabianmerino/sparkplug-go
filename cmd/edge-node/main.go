package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/modbus"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/mqtt"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/repository"
	"github.com/fabianmerino/sparkplug-go/internal/application"
	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
)

func main() {
	// Definir banderas de línea de comandos
	brokerURL := flag.String("broker", "tcp://localhost:1883", "MQTT broker URL")
	clientID := flag.String("client-id", "edge-node-client", "MQTT client ID")
	username := flag.String("username", "", "MQTT username")
	password := flag.String("password", "", "MQTT password")
	groupID := flag.String("group", "edge-nodes", "Sparkplug Group ID")
	nodeID := flag.String("node", "edge-node-1", "Sparkplug Edge Node ID")
	modbusConfig := flag.String("modbus-config", "", "Ruta al archivo de configuración de registros Modbus (TOML)")

	flag.Parse()

	// Crear repositorios en memoria
	nodeRepo := repository.NewMemoryNodeRepository()
	deviceRepo := repository.NewMemoryDeviceRepository()
	metricRepo := repository.NewMemoryMetricRepository()

	// Crear cliente Edge Node
	edgeNodeClient, err := mqtt.NewEdgeNodeClient(
		*brokerURL,
		*clientID,
		*username,
		*password,
		*groupID,
		*nodeID,
	)
	if err != nil {
		log.Fatalf("Error creating Edge Node client: %v", err)
	}

	// Crear servicio Edge Node
	edgeNodeService := application.NewEdgeNodeService(
		edgeNodeClient,
		nodeRepo,
		deviceRepo,
		metricRepo,
	)

	// Configurar cliente Modbus TCP
	mbClient, err := modbus.NewModbusTCPClient("tcp://127.0.0.1:5020")
	if err != nil {
		log.Fatalf("Error creando cliente Modbus TCP: %v", err)
	}
	if err := mbClient.InitClient(); err != nil {
		log.Fatalf("Error inicializando cliente Modbus TCP: %v", err)
	}

	// Cargar configuración de registros Modbus desde archivo TOML
	configPath := *modbusConfig
	if configPath == "" {
		configPath = modbus.ConfigFileName() // Usar la función para encontrar el archivo en ubicaciones predeterminadas
	}

	log.Printf("Cargando configuración Modbus desde %s", configPath)
	if err := mbClient.LoadDevicesFromConfig(configPath); err != nil {
		log.Printf("Error cargando configuración Modbus: %v", err)
		log.Println("Se usará configuración de dispositivos hardcodeada")

		// Configuración manual de dispositivos fallback (como estaba antes)
		meterRegs := []modbus.RegisterConfig{
			{Name: "Voltage", Address: 40000, Quantity: 1, Type: "holding", DataType: "uint16", Scale: 0.1, Offset: 0, Unit: "V", Writable: false, ByteOrder: "big-endian"},
			{Name: "Current", Address: 40001, Quantity: 1, Type: "holding", DataType: "uint16", Scale: 0.01, Offset: 0, Unit: "A", Writable: false, ByteOrder: "big-endian"},
		}
		meterCfg := modbus.ModbusDeviceConfig{
			ID: "meter-1", Name: "EnergyMeter1", Type: modbus.DeviceTypeMeter,
			SlaveID: 1, PollInterval: 5 * time.Second, Registers: meterRegs,
		}

		if err := mbClient.AddDevice(meterCfg); err != nil {
			log.Fatalf("Error agregando medidor Modbus: %v", err)
		}

		recloserRegs := []modbus.RegisterConfig{
			{Name: "Status", Address: 0, Quantity: 1, Type: "coil", DataType: "bool", Writable: false},
			{Name: "Control", Address: 1, Quantity: 1, Type: "coil", DataType: "bool", Writable: true},
		}
		recloserCfg := modbus.ModbusDeviceConfig{
			ID: "recloser-1", Name: "Recloser1", Type: modbus.DeviceTypeRecloser,
			SlaveID: 2, PollInterval: 5 * time.Second, Registers: recloserRegs,
		}

		if err := mbClient.AddDevice(recloserCfg); err != nil {
			log.Fatalf("Error agregando recloser Modbus: %v", err)
		}
	}

	// Registrar handlers para todos los dispositivos Modbus
	log.Println("Registrando handlers para todos los dispositivos Modbus")
	for id, device := range mbClient.GetAllDevices() {
		// Handler para publicar datos de dispositivo
		deviceID := id // Crear copia local para la clausura
		deviceName := device.Name

		log.Printf("Registrando handler para dispositivo %s (%s)", deviceID, deviceName)

		mbClient.RegisterDeviceHandler(deviceID, func(devID string, metrics []ports.MetricPayload) error {
			return edgeNodeService.PublishDeviceData(devID, metrics)
		})

		// Handler de comandos para dispositivo
		mbClient.RegisterCommandHandler(deviceID, func(devID, command string, value interface{}) error {
			return mbClient.ExecuteCommand(devID, command, value)
		})
	}

	// Iniciar polling de Modbus
	log.Println("Iniciando polling de dispositivos Modbus")
	mbClient.StartPolling()

	// Definir un dispositivo de ejemplo
	deviceID := "device-1"
	log.Printf("Adding device %s to Edge Node %s/%s", deviceID, *groupID, *nodeID)
	if err := edgeNodeService.AddDevice(deviceID); err != nil {
		log.Fatalf("Error adding device: %v", err)
	}

	// Registrar un handler para comandos de dispositivo
	edgeNodeService.RegisterDeviceCommandHandler(deviceID, func(metrics []*domain.Metric) error {
		log.Printf("Received device command for %s with %d metrics", deviceID, len(metrics))
		for _, m := range metrics {
			log.Printf("  Metric: %s = %v (%s)", m.Name, m.Value, m.DataType)
		}
		return nil
	})

	// Conectar al broker MQTT
	log.Printf("Connecting to MQTT broker at %s...", *brokerURL)
	if err := edgeNodeService.Connect(); err != nil {
		log.Fatalf("Failed to connect to MQTT broker: %v", err)
	}

	// Esperar a que la conexión se establezca
	log.Println("Waiting for MQTT connection...")
	<-edgeNodeService.Connected()
	log.Println("MQTT connection established")

	// Métricas de ejemplo para el dispositivo
	deviceMetrics := []ports.MetricPayload{
		{
			Name:      "Temperature",
			DataType:  "Float",
			Value:     float32(23.5),
			Timestamp: time.Now().UnixMilli(),
		},
		{
			Name:      "Humidity",
			DataType:  "Float",
			Value:     float32(45.2),
			Timestamp: time.Now().UnixMilli(),
		},
		{
			Name:      "Status",
			DataType:  "Boolean",
			Value:     true,
			Timestamp: time.Now().UnixMilli(),
		},
		{
			Name:      "DeviceName",
			DataType:  "String",
			Value:     "SensorHub001",
			Timestamp: time.Now().UnixMilli(),
		},
	}

	// Publicar DBIRTH para el dispositivo con las métricas iniciales
	log.Printf("Publishing DBIRTH for device %s with initial metrics", deviceID)
	if err := edgeNodeService.PublishDeviceBirth(deviceID, deviceMetrics); err != nil {
		log.Fatalf("Error publishing device birth: %v", err)
	}

	// Simulación de actualización de métricas
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		counter := 0
		for {
			select {
			case <-ticker.C:
				counter++
				temperature := float32(23.5) + float32(counter%5)
				humidity := float32(45.2) + float32(counter%10)

				// Actualizar solo las métricas que cambian
				updatedMetrics := []ports.MetricPayload{
					{
						Name:      "Temperature",
						DataType:  "Float",
						Value:     temperature,
						Timestamp: time.Now().UnixMilli(),
					},
					{
						Name:      "Humidity",
						DataType:  "Float",
						Value:     humidity,
						Timestamp: time.Now().UnixMilli(),
					},
				}

				log.Printf("Publishing DDATA with updated metrics (Temperature: %.1f, Humidity: %.1f)", temperature, humidity)
				if err := edgeNodeService.PublishDeviceData(deviceID, updatedMetrics); err != nil {
					log.Printf("Error publishing device data: %v", err)
				}

			case <-ctx.Done():
				return
			}
		}
	}()

	// Esperar a señal de interrupción para cerrar correctamente
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down...")
	cancel() // Detener la goroutine de actualización de métricas
	wg.Wait()

	// Publicar DDEATH para el dispositivo
	log.Printf("Publishing DDEATH for device %s", deviceID)
	if err := edgeNodeService.PublishDeviceDeath(deviceID); err != nil {
		log.Printf("Error publishing device death: %v", err)
	}

	// Desconectar el Edge Node
	log.Printf("Disconnecting Edge Node %s/%s", *groupID, *nodeID)
	if err := edgeNodeService.Disconnect(); err != nil {
		log.Printf("Error disconnecting: %v", err)
	}

	log.Println("Edge Node exiting")
}
