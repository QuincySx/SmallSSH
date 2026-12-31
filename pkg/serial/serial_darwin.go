//go:build darwin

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
	ioctlTIOCGETA    = 0x40487413
	ioctlTIOCSETA    = 0x80487414
	ioctlTIOCEXCL    = 0x2000740d
	ioctlIOSSIOSPEED = 0x80085402 // _IOW('T', 2, speed_t) where sizeof(speed_t) == 8 on 64-bit macOS
	cflagCRTSCTS     = 0x00030000 // CCTS_OFLOW | CRTS_IFLOW
)

// Port represents an open macOS serial device implementing io.ReadWriteCloser.
type Port struct {
	mu     sync.Mutex
	file   *os.File
	closed bool
}

// ListPorts discovers local callout serial devices under /dev/cu.*.
func ListPorts() ([]PortInfo, error) {
	entries, err := os.ReadDir("/dev")
	if err != nil {
		return nil, err
	}
	var usbPorts, otherPorts []PortInfo
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "cu.") {
			continue
		}
		if strings.HasPrefix(name, "cu.Bluetooth") || strings.Contains(name, "AirPods") || strings.Contains(name, "debug-console") {
			continue
		}
		info := PortInfo{
			Path: filepath.Join("/dev", name),
			Name: strings.TrimPrefix(name, "cu."),
		}
		lower := strings.ToLower(name)
		if strings.Contains(lower, "usb") || strings.Contains(lower, "slab") || strings.Contains(lower, "wch") || strings.Contains(lower, "modem") || strings.Contains(lower, "serial") {
			usbPorts = append(usbPorts, info)
		} else {
			otherPorts = append(otherPorts, info)
		}
	}
	sort.Slice(usbPorts, func(i, j int) bool { return usbPorts[i].Path < usbPorts[j].Path })
	sort.Slice(otherPorts, func(i, j int) bool { return otherPorts[i].Path < otherPorts[j].Path })
	return append(usbPorts, otherPorts...), nil
}

// Open opens and configures a macOS serial port in raw mode.
func Open(rawCfg Config) (*Port, error) {
	cfg, err := rawCfg.Normalize()
	if err != nil {
		return nil, err
	}
	fd, err := syscall.Open(cfg.Path, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("serial: open %s: %w", cfg.Path, err)
	}
	fail := func(err error) (*Port, error) {
		_ = syscall.Close(fd)
		return nil, err
	}

	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlTIOCEXCL, 0)
	if errno != 0 {
		return fail(fmt.Errorf("serial: exclusive lock %s: %w", cfg.Path, errno))
	}

	var t syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlTIOCGETA, uintptr(unsafe.Pointer(&t))); errno != 0 {
		return fail(fmt.Errorf("serial: get termios %s: %w", cfg.Path, errno))
	}

	// Configure raw mode (cfmakeraw equivalent).
	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON | syscall.IXOFF | syscall.IXANY
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB | syscall.PARODD | syscall.CSTOPB | cflagCRTSCTS
	t.Cflag |= syscall.CREAD | syscall.CLOCAL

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
	t.Ispeed = 9600
	t.Ospeed = 9600

	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlTIOCSETA, uintptr(unsafe.Pointer(&t))); errno != 0 {
		return fail(fmt.Errorf("serial: set termios %s: %w", cfg.Path, errno))
	}

	speed := uint64(cfg.BaudRate)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), ioctlIOSSIOSPEED, uintptr(unsafe.Pointer(&speed))); errno != 0 {
		return fail(fmt.Errorf("serial: set baud rate %d on %s: %w", cfg.BaudRate, cfg.Path, errno))
	}

	// Keep O_NONBLOCK enabled so os.NewFile registers fd with Go's runtime
	// netpoller: Read() blocks efficiently without pinning an OS thread, and
	// Close() immediately wakes any blocked Read() without deadlocking.
	return &Port{file: os.NewFile(uintptr(fd), cfg.Path)}, nil
}

func (p *Port) Read(b []byte) (int, error) {
	return p.file.Read(b)
}

func (p *Port) Write(b []byte) (int, error) {
	return p.file.Write(b)
}

func (p *Port) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	return p.file.Close()
}
