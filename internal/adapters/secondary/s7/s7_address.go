package s7

import (
	"fmt"
	"strconv"
	"strings"
)

// S7 memory areas (as used by the S7 protocol)
const (
	areaInputs  = 0x81 // PE: process inputs (I/E)
	areaOutputs = 0x82 // PA: process outputs (Q/A)
	areaMarkers = 0x83 // MK: markers/flags (M)
)

// s7Address is a parsed S7 absolute address.
type s7Address struct {
	Area  int  // areaInputs, areaOutputs or areaMarkers
	Start int  // byte offset
	Bit   uint // bit number (0-7) when IsBit
	Width int  // width in bytes from the size letter (1 for bit addresses)
	IsBit bool
}

// parseS7Address parses absolute addresses in the common Siemens notation:
//
//	Bit:   I0.0, Q1.2, M10.7  (also E/A German mnemonics)
//	Byte:  IB0,  QB1,  MB10
//	Word:  IW2,  QW10, MW20
//	DWord: ID4,  QD20, MD30
func parseS7Address(address string) (s7Address, error) {
	addr := strings.ToUpper(strings.TrimSpace(address))
	if len(addr) < 2 {
		return s7Address{}, fmt.Errorf("address %q too short", address)
	}

	var parsed s7Address

	switch addr[0] {
	case 'I', 'E':
		parsed.Area = areaInputs
	case 'Q', 'A':
		parsed.Area = areaOutputs
	case 'M':
		parsed.Area = areaMarkers
	default:
		return s7Address{}, fmt.Errorf("address %q has unknown area prefix %q", address, addr[0])
	}

	rest := addr[1:]

	// Optional size letter
	switch rest[0] {
	case 'B':
		parsed.Width = 1
		rest = rest[1:]
	case 'W':
		parsed.Width = 2
		rest = rest[1:]
	case 'D':
		parsed.Width = 4
		rest = rest[1:]
	default:
		parsed.Width = 1
		parsed.IsBit = true
	}

	if parsed.IsBit {
		bytePart, bitPart, found := strings.Cut(rest, ".")
		if !found {
			return s7Address{}, fmt.Errorf("bit address %q must be in the form %c<byte>.<bit>", address, addr[0])
		}

		start, err := strconv.Atoi(bytePart)
		if err != nil || start < 0 {
			return s7Address{}, fmt.Errorf("address %q has invalid byte offset %q", address, bytePart)
		}

		bit, err := strconv.Atoi(bitPart)
		if err != nil || bit < 0 || bit > 7 {
			return s7Address{}, fmt.Errorf("address %q has invalid bit number %q (must be 0-7)", address, bitPart)
		}

		parsed.Start = start
		parsed.Bit = uint(bit)
		return parsed, nil
	}

	if strings.Contains(rest, ".") {
		return s7Address{}, fmt.Errorf("address %q mixes a size letter with a bit number", address)
	}

	start, err := strconv.Atoi(rest)
	if err != nil || start < 0 {
		return s7Address{}, fmt.Errorf("address %q has invalid byte offset %q", address, rest)
	}

	parsed.Start = start
	return parsed, nil
}
