// Package serial provides a standalone pure-Go serial port (UART/RS-232/USB-Serial)
// io.ReadWriteCloser implementation with zero external dependencies.
package serial

import (
	"errors"
	"fmt"
	"strings"
)

// Parity configures serial frame parity checking.
type Parity uint8

const (
	ParityNone Parity = iota
	ParityOdd
	ParityEven
)

// Config describes how to open a local serial port.
type Config struct {
	Path     string
	BaudRate int
	DataBits int
	StopBits int
	Parity   Parity
}

// PortInfo describes a discovered serial device on the local machine.
type PortInfo struct {
	Path string
	Name string
}

// Normalize validates and applies sensible defaults (115200 8N1) to Config.
func (c Config) Normalize() (Config, error) {
	c.Path = strings.TrimSpace(c.Path)
	if c.Path == "" {
		return Config{}, errors.New("serial: port path is required")
	}
	if c.BaudRate == 0 {
		c.BaudRate = 115200
	}
	if c.BaudRate < 300 || c.BaudRate > 4000000 {
		return Config{}, fmt.Errorf("serial: unsupported baud rate %d", c.BaudRate)
	}
	if c.DataBits == 0 {
		c.DataBits = 8
	}
	if c.DataBits < 5 || c.DataBits > 8 {
		return Config{}, fmt.Errorf("serial: unsupported data bits %d", c.DataBits)
	}
	if c.StopBits == 0 {
		c.StopBits = 1
	}
	if c.StopBits != 1 && c.StopBits != 2 {
		return Config{}, fmt.Errorf("serial: unsupported stop bits %d", c.StopBits)
	}
	if c.Parity != ParityNone && c.Parity != ParityOdd && c.Parity != ParityEven {
		return Config{}, fmt.Errorf("serial: unsupported parity %d", c.Parity)
	}
	return c, nil
}

// StandardBaudRates lists commonly used UART baud rates.
var StandardBaudRates = []int{9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600}
