//go:build windows

package serial

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	advapi32          = syscall.NewLazyDLL("advapi32.dll")
	procGetComm       = kernel32.NewProc("GetCommState")
	procSetComm       = kernel32.NewProc("SetCommState")
	procSetTimeouts   = kernel32.NewProc("SetCommTimeouts")
	procCreateEventW  = kernel32.NewProc("CreateEventW")
	procGetOverlapped = kernel32.NewProc("GetOverlappedResult")
	procCancelIoEx    = kernel32.NewProc("CancelIoEx")
	procRegOpenKeyExW = advapi32.NewProc("RegOpenKeyExW")
	procRegEnumValueW = advapi32.NewProc("RegEnumValueW")
	procRegCloseKey   = advapi32.NewProc("RegCloseKey")
)

const (
	winFileFlagOverlapped    = 0x40000000
	winErrorIOPending        = 997
	winErrorOperationAborted = 995
	winHKeyLocalMachine      = 0x80000002
	winKeyRead               = 0x20019
	winRegSZ                 = 1
)

type winDCB struct {
	DCBlength  uint32
	BaudRate   uint32
	Flags      uint32
	wReserved  uint16
	XonLim     uint16
	XoffLim    uint16
	ByteSize   byte
	Parity     byte
	StopBits   byte
	XonChar    byte
	XoffChar   byte
	ErrorChar  byte
	EofChar    byte
	EvtChar    byte
	wReserved1 uint16
}

type winCommTimeouts struct {
	ReadIntervalTimeout         uint32
	ReadTotalTimeoutMultiplier  uint32
	ReadTotalTimeoutConstant    uint32
	WriteTotalTimeoutMultiplier uint32
	WriteTotalTimeoutConstant   uint32
}

type Port struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	handle syscall.Handle
	closed bool
}

func (p *Port) acquireHandle() (syscall.Handle, error) {
	p.mu.Lock()
	if p.closed || p.handle == 0 || p.handle == syscall.InvalidHandle {
		p.mu.Unlock()
		return syscall.InvalidHandle, io.EOF
	}
	h := p.handle
	p.wg.Add(1)
	p.mu.Unlock()
	return h, nil
}

// ListPorts enumerates serial devices from HKLM\HARDWARE\DEVICEMAP\SERIALCOMM
// without opening handles (so busy ports remain visible and DTR/RTS are never toggled).
func ListPorts() ([]PortInfo, error) {
	subKey, err := syscall.UTF16PtrFromString(`HARDWARE\DEVICEMAP\SERIALCOMM`)
	if err != nil {
		return nil, err
	}
	var hKey syscall.Handle
	if r, _, _ := procRegOpenKeyExW.Call(winHKeyLocalMachine, uintptr(unsafe.Pointer(subKey)), 0, winKeyRead, uintptr(unsafe.Pointer(&hKey))); r != 0 {
		return nil, nil
	}
	defer procRegCloseKey.Call(uintptr(hKey))

	var ports []PortInfo
	for idx := uint32(0); ; idx++ {
		var nameBuf [256]uint16
		nameLen := uint32(len(nameBuf))
		var dataBuf [256]uint16
		dataBytes := uint32(len(dataBuf) * 2)
		var valType uint32
		r, _, _ := procRegEnumValueW.Call(
			uintptr(hKey),
			uintptr(idx),
			uintptr(unsafe.Pointer(&nameBuf[0])),
			uintptr(unsafe.Pointer(&nameLen)),
			0,
			uintptr(unsafe.Pointer(&valType)),
			uintptr(unsafe.Pointer(&dataBuf[0])),
			uintptr(unsafe.Pointer(&dataBytes)),
		)
		if r != 0 {
			break
		}
		if valType == winRegSZ && dataBytes >= 2 {
			com := syscall.UTF16ToString(dataBuf[:dataBytes/2])
			if com != "" {
				ports = append(ports, PortInfo{Path: com, Name: com})
			}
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
	devPath := cfg.Path
	if !strings.HasPrefix(devPath, `\\.\`) {
		devPath = `\\.\` + devPath
	}
	p, err := syscall.UTF16PtrFromString(devPath)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, winFileFlagOverlapped, 0)
	if err != nil {
		return nil, fmt.Errorf("serial: open %s: %w", cfg.Path, err)
	}
	fail := func(err error) (*Port, error) {
		_ = syscall.CloseHandle(h)
		return nil, err
	}

	var dcb winDCB
	dcb.DCBlength = uint32(unsafe.Sizeof(dcb))
	if r, _, err := procGetComm.Call(uintptr(h), uintptr(unsafe.Pointer(&dcb))); r == 0 {
		return fail(fmt.Errorf("serial: get comm state: %w", err))
	}
	dcb.BaudRate = uint32(cfg.BaudRate)
	dcb.ByteSize = byte(cfg.DataBits)
	switch cfg.Parity {
	case ParityOdd:
		dcb.Parity = 1
	case ParityEven:
		dcb.Parity = 2
	default:
		dcb.Parity = 0
	}
	if cfg.StopBits == 2 {
		dcb.StopBits = 2
	} else {
		dcb.StopBits = 0
	}
	dcb.Flags = 0x0001 // fBinary
	if r, _, err := procSetComm.Call(uintptr(h), uintptr(unsafe.Pointer(&dcb))); r == 0 {
		return fail(fmt.Errorf("serial: set comm state: %w", err))
	}
	// Block until at least one byte arrives (ReadIntervalTimeout = MAXDWORD,
	// multiplier = MAXDWORD, constant = 0 -> immediate return once >=1 byte ready,
	// never returning (0, nil)).
	timeouts := winCommTimeouts{
		ReadIntervalTimeout:        0xFFFFFFFF,
		ReadTotalTimeoutMultiplier: 0,
		ReadTotalTimeoutConstant:   0,
	}
	if r, _, err := procSetTimeouts.Call(uintptr(h), uintptr(unsafe.Pointer(&timeouts))); r == 0 {
		return fail(fmt.Errorf("serial: set comm timeouts: %w", err))
	}
	return &Port{handle: h}, nil
}

func newOverlapped() (*syscall.Overlapped, error) {
	ev, _, err := procCreateEventW.Call(0, 1, 0, 0)
	if ev == 0 {
		return nil, err
	}
	return &syscall.Overlapped{HEvent: syscall.Handle(ev)}, nil
}

func (p *Port) waitOverlapped(h syscall.Handle, ov *syscall.Overlapped) (int, error) {
	var done uint32
	r, _, err := procGetOverlapped.Call(uintptr(h), uintptr(unsafe.Pointer(ov)), uintptr(unsafe.Pointer(&done)), 1)
	if r == 0 {
		if errno, ok := err.(syscall.Errno); ok && errno == winErrorOperationAborted {
			return int(done), io.EOF
		}
		return int(done), err
	}
	return int(done), nil
}

func (p *Port) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	h, err := p.acquireHandle()
	if err != nil {
		return 0, err
	}
	defer p.wg.Done()

	ov, err := newOverlapped()
	if err != nil {
		return 0, err
	}
	defer syscall.CloseHandle(ov.HEvent)
	for {
		var done uint32
		err := syscall.ReadFile(h, b, &done, ov)
		if err != nil {
			if errno, ok := err.(syscall.Errno); ok && errno == winErrorIOPending {
				n, werr := p.waitOverlapped(h, ov)
				if n > 0 || werr != nil {
					return n, werr
				}
				continue
			}
			if errno, ok := err.(syscall.Errno); ok && errno == winErrorOperationAborted {
				return 0, io.EOF
			}
			return int(done), err
		}
		if done > 0 {
			return int(done), nil
		}
	}
}

func (p *Port) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	h, err := p.acquireHandle()
	if err != nil {
		return 0, err
	}
	defer p.wg.Done()

	ov, err := newOverlapped()
	if err != nil {
		return 0, err
	}
	defer syscall.CloseHandle(ov.HEvent)
	var done uint32
	err = syscall.WriteFile(h, b, &done, ov)
	if err != nil {
		if errno, ok := err.(syscall.Errno); ok && errno == winErrorIOPending {
			return p.waitOverlapped(h, ov)
		}
		return int(done), err
	}
	return int(done), nil
}

func (p *Port) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	h := p.handle
	p.mu.Unlock()
	if h == 0 || h == syscall.InvalidHandle {
		return errors.New("serial: invalid handle")
	}
	// Cancel any pending overlapped Read/Write, wait for all in-flight syscalls
	// to exit so Windows cannot recycle the handle while still in use, then close.
	_, _, _ = procCancelIoEx.Call(uintptr(h), 0)
	p.wg.Wait()
	return syscall.CloseHandle(h)
}
