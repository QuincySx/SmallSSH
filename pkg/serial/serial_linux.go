//go:build linux

package serial

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	ioctlTCGETS = 0x5401
	ioctlTCSETS = 0x5402
	cflagCBAUD  = 0x100F // CBAUD mask from Linux termbits.h
)

var linuxBaudMap = map[int]uint32{
	9600:   syscall.B9600,
	19200:  syscall.B19200,
	38400:  syscall.B38400,
	57600:  syscall.B57600,
	115200: syscall.B115200,
	230400: syscall.B230400,
	460800: syscall.B460800,
	921600: syscall.B921600,
}

type Port struct {
	mu     sync.Mutex
	file   *os.File
	closed bool
}

func ListPorts() ([]PortInfo, error) {
	entries, err := os.ReadDir("/dev")
	if err != nil {
		return nil, err
	}
	var ports []PortInfo
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "ttyUSB") || strings.HasPrefix(name, "ttyACM") || strings.HasPrefix(name, "ttyS") {
			ports = append(ports, PortInfo{Path: filepath.Join("/dev", name), Name: name})
		}
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Path < ports[j].Path })
	return ports, nil
}

func Open(rawCfg Config) (*Port, error) {
	cfg, err := rawCfg.Normalize()
	if err != nil {
		return nil, err
	}
	baud, ok := linuxBaudMap[cfg.BaudRate]
	if !ok {
		return nil, fmt.Errorf("serial: unsupported linux baud rate %d", cfg.BaudRate)
	}
	fd, err := syscall.Open(cfg.Path, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("serial: open %s: %w", cfg.Path, err)
	}
	fail := func(err error) (*Port, error) {
		_ = syscall.Close(fd)
		return nil, err
	}

	var t syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlTCGETS, uintptr(unsafe.Pointer(&t))); errno != 0 {
		return fail(fmt.Errorf("serial: get termios %s: %w", cfg.Path, errno))
	}

	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON | syscall.IXOFF | syscall.IXANY
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB | syscall.PARODD | syscall.CSTOPB | cflagCBAUD
	t.Cflag |= syscall.CREAD | syscall.CLOCAL | baud

	switch cfg.DataBits {
	case 5:
		t.Cflag |= syscall.CS5
	case 6:
		t.Cflag |= syscall.CS6
	case 7:
		t.Cflag |= syscall.CS7
	default:
		t.Cflag |= syscall.CS8
	}
	if cfg.StopBits == 2 {
		t.Cflag |= syscall.CSTOPB
	}
	switch cfg.Parity {
	case ParityOdd:
		t.Cflag |= syscall.PARENB | syscall.PARODD
	case ParityEven:
		t.Cflag |= syscall.PARENB
	}

	t.Cc[syscall.VMIN] = 1
	t.Cc[syscall.VTIME] = 0
	t.Ispeed = baud
	t.Ospeed = baud

	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlTCSETS, uintptr(unsafe.Pointer(&t))); errno != 0 {
		return fail(fmt.Errorf("serial: set termios %s: %w", cfg.Path, errno))
	}
	// Keep O_NONBLOCK enabled so os.NewFile uses Go's netpoller and Close()
	// immediately interrupts any in-flight Read().
	return &Port{file: os.NewFile(uintptr(fd), cfg.Path)}, nil
}

func (p *Port) Read(b []byte) (int, error)  { return p.file.Read(b) }
func (p *Port) Write(b []byte) (int, error) { return p.file.Write(b) }
func (p *Port) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	return p.file.Close()
}
