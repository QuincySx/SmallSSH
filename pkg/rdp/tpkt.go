// Package rdp implements a standalone pure-Go Microsoft Remote Desktop Protocol
// (MS-RDPBCGR + TLS + CredSSP/NTLMv2) client with zero external dependencies.
package rdp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	tpktVersion = 3

	x224ConnectionRequest = 0xE0
	x224ConnectionConfirm = 0xD0
	x224DisconnectRequest = 0x80
	x224Data              = 0xF0

	// RDP Negotiation protocol flags (MS-RDPBCGR 2.2.1.1.1)
	ProtoRDP    uint32 = 0x00000000
	ProtoSSL    uint32 = 0x00000001
	ProtoHybrid uint32 = 0x00000002

	negTypeReq     = 0x01
	negTypeRsp     = 0x02
	negTypeFailure = 0x03
)

// writeTPKT frames payload in a 4-byte RFC 1006 TPKT header.
func writeTPKT(w io.Writer, payload []byte) error {
	total := len(payload) + 4
	if total > 0xFFFF {
		return fmt.Errorf("rdp: TPKT payload too large (%d)", total)
	}
	var hdr [4]byte
	hdr[0] = tpktVersion
	hdr[1] = 0
	binary.BigEndian.PutUint16(hdr[2:4], uint16(total))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

// readPacket reads either a TPKT-framed PDU (fastPath == false) or an RDP
// Fast-Path Output PDU (fastPath == true, action byte & 0x03 == 0x00).
func readPacket(r io.Reader) (fastPath bool, fpHeader byte, payload []byte, err error) {
	var b [2]byte
	if _, err = io.ReadFull(r, b[:]); err != nil {
		return false, 0, nil, err
	}
	if b[0] == tpktVersion {
		// TPKT: read remaining 2 bytes of length
		var lenBytes [2]byte
		if _, err = io.ReadFull(r, lenBytes[:]); err != nil {
			return false, 0, nil, err
		}
		total := int(binary.BigEndian.Uint16(lenBytes[:]))
		if total < 4 {
			return false, 0, nil, fmt.Errorf("rdp: invalid TPKT length %d", total)
		}
		buf := make([]byte, total-4)
		if _, err = io.ReadFull(r, buf); err != nil {
			return false, 0, nil, err
		}
		return false, 0, buf, nil
	}

	// Fast-Path Output PDU (MS-RDPBCGR 2.2.9.1.2)
	action := b[0] & 0x03
	if action != 0x00 {
		return false, 0, nil, fmt.Errorf("rdp: unexpected packet header 0x%02x", b[0])
	}
	length := int(b[1])
	headerBytes := 2
	if length&0x80 != 0 {
		var len2 [1]byte
		if _, err = io.ReadFull(r, len2[:]); err != nil {
			return false, 0, nil, err
		}
		length = ((length & 0x7F) << 8) | int(len2[0])
		headerBytes = 3
	}
	if length < headerBytes {
		return false, 0, nil, fmt.Errorf("rdp: invalid fast-path length %d", length)
	}
	buf := make([]byte, length-headerBytes)
	if _, err = io.ReadFull(r, buf); err != nil {
		return false, 0, nil, err
	}
	return true, b[0], buf, nil
}

// writeX224Data sends an X.224 Data TPDU wrapped in TPKT.
func writeX224Data(w io.Writer, data []byte) error {
	buf := make([]byte, 3+len(data))
	buf[0] = 2 // LI
	buf[1] = x224Data
	buf[2] = 0x80 // EOT
	copy(buf[3:], data)
	return writeTPKT(w, buf)
}

// readX224Data reads a TPKT packet and strips the X.224 Data header.
func readX224Data(r io.Reader) ([]byte, error) {
	fp, _, pkt, err := readPacket(r)
	if err != nil {
		return nil, err
	}
	if fp {
		return nil, errors.New("rdp: unexpected fast-path packet during X.224 handshake")
	}
	if len(pkt) < 3 {
		return nil, errors.New("rdp: truncated X.224 packet")
	}
	if pkt[1] == x224DisconnectRequest {
		return nil, errors.New("rdp: server disconnected (X.224 DR)")
	}
	if pkt[1] != x224Data {
		return nil, fmt.Errorf("rdp: expected X.224 Data (0xF0), got 0x%02x", pkt[1])
	}
	li := int(pkt[0])
	if li+1 > len(pkt) {
		return nil, errors.New("rdp: invalid X.224 length indicator")
	}
	return pkt[li+1:], nil
}

// negotiateX224 performs the X.224 Connection Request / Confirm exchange and
// returns the server-selected security protocol (ProtoRDP, ProtoSSL, or ProtoHybrid).
func negotiateX224(rw io.ReadWriter, username string, requestedProto uint32) (uint32, error) {
	// Cookie (optional; sanitize to printable ASCII <= 9 chars without CR/LF)
	var cookie []byte
	if username != "" {
		var clean []byte
		for i := 0; i < len(username) && len(clean) < 9; i++ {
			b := username[i]
			if b >= 0x21 && b <= 0x7E {
				clean = append(clean, b)
			}
		}
		if len(clean) > 0 {
			cookie = []byte("Cookie: mstshash=" + string(clean) + "\r\n")
		}
	}

	// RDP Negotiation Request (8 bytes)
	var negReq [8]byte
	negReq[0] = negTypeReq
	negReq[1] = 0
	binary.LittleEndian.PutUint16(negReq[2:4], 8)
	binary.LittleEndian.PutUint32(negReq[4:8], requestedProto)

	// X.224 CR TPDU: LI (1) + CR (1) + DST-REF (2) + SRC-REF (2) + CLASS (1) + cookie + negReq
	payloadLen := 6 + len(cookie) + len(negReq)
	cr := make([]byte, 1+payloadLen)
	cr[0] = byte(payloadLen)
	cr[1] = x224ConnectionRequest
	// dst-ref = 0, src-ref = 0, class = 0
	copy(cr[7:], cookie)
	copy(cr[7+len(cookie):], negReq[:])

	if err := writeTPKT(rw, cr); err != nil {
		return 0, fmt.Errorf("rdp: send X.224 CR: %w", err)
	}

	fp, _, resp, err := readPacket(rw)
	if err != nil {
		return 0, fmt.Errorf("rdp: read X.224 CC: %w", err)
	}
	if fp || len(resp) < 7 {
		return 0, errors.New("rdp: invalid X.224 CC response")
	}
	if resp[1] != x224ConnectionConfirm {
		return 0, fmt.Errorf("rdp: expected X.224 CC (0xD0), got 0x%02x", resp[1])
	}
	if len(resp) >= 15 {
		neg := resp[7:]
		switch neg[0] {
		case negTypeRsp:
			return binary.LittleEndian.Uint32(neg[4:8]), nil
		case negTypeFailure:
			code := binary.LittleEndian.Uint32(neg[4:8])
			return 0, fmt.Errorf("rdp: server rejected security negotiation (code 0x%08x)", code)
		}
	}
	return ProtoRDP, nil
}
