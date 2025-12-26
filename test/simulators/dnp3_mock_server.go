package main

import (
	"log"
	"net"
	"time"
)

// DNP3MockServer simula un DNP3 outstation para testing
// NOTA: Esta es una implementación mínima para mantener la conexión viva.
// No implementa el protocolo DNP3 completo.
func main() {
	listener, err := net.Listen("tcp", "127.0.0.1:20000")
	if err != nil {
		log.Fatalf("Failed to start DNP3 mock server: %v", err)
	}
	defer listener.Close()

	log.Println("===========================================")
	log.Println("DNP3 Mock Outstation Server")
	log.Println("===========================================")
	log.Println("Listening on: 127.0.0.1:20000")
	log.Println("Outstation Address: 10")
	log.Println("")
	log.Println("NOTA: Este es un stub que acepta conexiones")
	log.Println("pero no implementa el protocolo DNP3 completo.")
	log.Println("Para pruebas reales, usar OpenDNP3 o similar.")
	log.Println("===========================================")
	log.Println("")

	for {
		conn, err := listener.Accept()
		if err != nil {
			log.Printf("Accept error: %v", err)
			continue
		}

		go handleConnection(conn)
	}
}

func handleConnection(conn net.Conn) {
	defer conn.Close()
	log.Printf("✓ Client connected: %s", conn.RemoteAddr())

	buffer := make([]byte, 2048)
	for {
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		n, err := conn.Read(buffer)
		if err != nil {
			log.Printf("✗ Connection closed from %s: %v", conn.RemoteAddr(), err)
			return
		}

		// Log received data in hex
		log.Printf("← Received %d bytes from %s: %x", n, conn.RemoteAddr(), buffer[:n])

		// TODO: Parse DNP3 frame
		// DNP3 frame structure:
		// - Start bytes: 0x05 0x64
		// - Length: 1 byte
		// - Control: 1 byte
		// - Destination: 2 bytes
		// - Source: 2 bytes
		// - CRC: 2 bytes
		// - Data blocks (with CRC every 16 bytes)

		// For now, just acknowledge with a simple response
		// In real DNP3, you would parse the request and respond appropriately
		if n > 0 {
			log.Printf("  (Frame parsing not implemented - stub mode)")
			
			// Keep connection alive but don't send invalid DNP3 frames
			// A real implementation would parse function codes and respond:
			// - Function Code 1: Read Binary Inputs
			// - Function Code 2: Read Binary Outputs
			// - Function Code 3: Read Analog Inputs
			// - Function Code 4: Read Analog Outputs
			// etc.
		}
	}
}
