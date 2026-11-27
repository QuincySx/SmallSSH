// Package terminalcodec translates terminal text, leaving file-transfer bytes alone.
package terminalcodec

import (
	"errors"
	"io"
	"sshclient/internal/shared/connectcfg"
	"sync"
	"unicode/utf8"
)

type converter interface {
	convert([]byte) ([]byte, error)
	Close() error
}
type choice struct {
	sync.Mutex
	mode string
}

func (c *choice) current() string { c.Lock(); defer c.Unlock(); return c.mode }
func (c *choice) selectMode(mode string) string {
	c.Lock()
	defer c.Unlock()
	if c.mode == "" {
		c.mode = mode
	}
	return c.mode
}

type reader struct {
	source          io.Reader
	state           *choice
	pending, output []byte
	failure         error
	codec           converter
	mu              sync.Mutex
	closed          bool
	// Multi-byte units seen by auto detection before it commits.
	utf8Units, gbUnits int
}

// autoEvidence is the number of multi-byte units needed before auto mode
// commits to an encoding. Until then each unit is decoded on its own merits,
// so a stray byte neither ends the stream nor fixes the wrong encoding.
const autoEvidence = 2

var replacement = []byte("\uFFFD")

func (r *reader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	for len(r.output) == 0 {
		if len(r.pending) > 0 {
			if e := r.decode(); e != nil {
				return 0, e
			}
			if len(r.output) > 0 {
				break
			}
		}
		if r.failure != nil {
			return 0, r.failure
		}
		var b [4096]byte
		n, e := r.source.Read(b[:])
		r.pending = append(r.pending, b[:n]...)
		r.failure = e
		if n == 0 && e == nil {
			return 0, nil
		}
	}
	n := copy(p, r.output)
	r.output = r.output[n:]
	return n, nil
}

// decode moves complete units from pending to output. Once the source has
// failed, an incomplete trailing unit is replaced instead of kept.
func (r *reader) decode() error {
	final := r.failure != nil
	if r.state.current() == "" {
		if e := r.decodeAuto(final); e != nil {
			return e
		}
	}
	switch mode := r.state.current(); mode {
	case "":
		return nil
	case "utf-8":
		r.output = append(r.output, r.pending...)
		r.pending = nil
		return nil
	default:
		return r.decodeLegacy(mode, final)
	}
}

func (r *reader) decodeAuto(final bool) error {
	for len(r.pending) > 0 && r.state.current() == "" {
		b := r.pending
		if b[0] < 0x80 {
			n := 1
			for n < len(b) && b[n] < 0x80 {
				n++
			}
			r.output = append(r.output, b[:n]...)
			r.pending = b[n:]
			continue
		}
		if !utf8.FullRune(b) && !final {
			return nil
		}
		if value, n := utf8.DecodeRune(b); value != utf8.RuneError || n > 1 {
			r.output = append(r.output, b[:n]...)
			r.pending = b[n:]
			if r.utf8Units++; r.utf8Units >= autoEvidence {
				r.state.selectMode("utf-8")
			}
			continue
		}
		width, status := gbUnit(b, true)
		if status == unitIncomplete && !final {
			return nil
		}
		if status != unitValid {
			r.output = append(r.output, replacement...)
			r.pending = b[1:]
			continue
		}
		decoded, e := r.convert("gb18030", b[:width])
		if e != nil {
			return e
		}
		r.output = append(r.output, decoded...)
		r.pending = b[width:]
		// A trail byte below 0x80 also follows many stray bytes in UTF-8 or
		// ASCII text, so only full-range units count as evidence.
		if width == 4 || b[1] >= 0x80 {
			if r.gbUnits++; r.gbUnits >= autoEvidence {
				r.state.selectMode("gb18030")
			}
		}
	}
	return nil
}

func (r *reader) decodeLegacy(mode string, final bool) error {
	b := r.pending
	start, i := 0, 0
	flush := func() error {
		if start == i {
			return nil
		}
		decoded, e := r.convert(mode, b[start:i])
		r.output = append(r.output, decoded...)
		return e
	}
	for i < len(b) {
		if b[i] < 0x80 {
			i++
			continue
		}
		width, status := gbUnit(b[i:], mode == "gb18030")
		if status == unitValid {
			i += width
			continue
		}
		if status == unitIncomplete && !final {
			break
		}
		if e := flush(); e != nil {
			return e
		}
		r.output = append(r.output, replacement...)
		i++
		start = i
	}
	if e := flush(); e != nil {
		return e
	}
	r.pending = b[i:]
	return nil
}

// convert decodes structurally valid GB units. A run the system tables reject
// is retried unit by unit, replacing only the units that cannot be mapped.
func (r *reader) convert(mode string, src []byte) ([]byte, error) {
	if r.codec == nil {
		var e error
		if r.codec, e = newConverter(mode, "utf-8"); e != nil {
			return nil, e
		}
	}
	if decoded, e := r.codec.convert(src); e == nil {
		return decoded, nil
	}
	var out []byte
	for i := 0; i < len(src); {
		if src[i] < 0x80 {
			out = append(out, src[i])
			i++
			continue
		}
		width, _ := gbUnit(src[i:], mode == "gb18030")
		if decoded, e := r.codec.convert(src[i : i+width]); e == nil {
			out = append(out, decoded...)
		} else {
			out = append(out, replacement...)
		}
		i += width
	}
	return out, nil
}

const (
	unitInvalid = iota
	unitIncomplete
	unitValid
)

// gbUnit classifies the GBK or GB18030 unit starting with a non-ASCII byte.
// GB encodings are stateless, so at most one partial unit is retained.
func gbUnit(b []byte, four bool) (int, int) {
	if b[0] < 0x81 || b[0] > 0xfe {
		return 1, unitInvalid
	}
	if len(b) < 2 {
		return 1, unitIncomplete
	}
	if four && b[1] >= '0' && b[1] <= '9' {
		if len(b) < 3 {
			return 1, unitIncomplete
		}
		if b[2] < 0x81 || b[2] > 0xfe {
			return 1, unitInvalid
		}
		if len(b) < 4 {
			return 1, unitIncomplete
		}
		if b[3] < '0' || b[3] > '9' {
			return 1, unitInvalid
		}
		return 4, unitValid
	}
	if b[1] >= 0x40 && b[1] <= 0xfe && b[1] != 0x7f {
		return 2, unitValid
	}
	return 1, unitInvalid
}
func (r *reader) Close() error {
	if closer, ok := r.source.(io.Closer); ok {
		closer.Close()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.codec != nil {
		return r.codec.Close()
	}
	return nil
}

type writer struct {
	target  io.Writer
	state   *choice
	erase   byte
	pending []byte
	codec   converter
	mu      sync.Mutex
	closed  bool
}

func (w *writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	b := append([]byte(nil), p...)
	for i, v := range b {
		if v == 127 {
			b[i] = w.erase
		}
	}
	mode := w.state.current()
	if mode == "" {
		for _, v := range b {
			if v >= 128 {
				mode = w.state.selectMode("utf-8")
				break
			}
		}
	}
	if mode == "" || mode == "utf-8" {
		n, e := writeAll(w.target, b)
		return n, e
	}
	w.pending = append(w.pending, b...)
	n := 0
	for n < len(w.pending) {
		if !utf8.FullRune(w.pending[n:]) {
			break
		}
		v, size := utf8.DecodeRune(w.pending[n:])
		if v == utf8.RuneError && size == 1 {
			return 0, errors.New("终端输入不是有效 UTF-8")
		}
		n += size
	}
	if n == 0 {
		return len(p), nil
	}
	if w.codec == nil {
		var e error
		w.codec, e = newConverter("utf-8", mode)
		if e != nil {
			return 0, e
		}
	}
	output, e := w.codec.convert(w.pending[:n])
	if e != nil {
		return 0, e
	}
	w.pending = w.pending[n:]
	if _, e = writeAll(w.target, output); e != nil {
		return 0, e
	}
	return len(p), nil
}
func writeAll(w io.Writer, p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		m, e := w.Write(p)
		n += m
		p = p[m:]
		if e != nil {
			return n, e
		}
		if m == 0 {
			return n, io.ErrShortWrite
		}
	}
	return n, nil
}
func (w *writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.codec != nil {
		return w.codec.Close()
	}
	return nil
}

// Auto decodes each non-ASCII unit as UTF-8 when valid, otherwise GB18030, and
// commits to that encoding after a few such units. Bytes neither
// explains become U+FFFD. Ambiguous legacy data requires an explicit saved
// encoding; no detector can infer an encoding from ASCII alone or distinguish
// every valid byte sequence.
func New(output io.Reader, input io.Writer, settings connectcfg.Terminal) (io.ReadCloser, io.WriteCloser, error) {
	if e := settings.Validate(); e != nil {
		return nil, nil, e
	}
	mode := settings.Encoding
	if mode == "auto" {
		mode = ""
	}
	state := &choice{mode: mode}
	return &reader{source: output, state: state}, &writer{target: input, state: state, erase: settings.Erase()}, nil
}
