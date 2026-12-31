package rdp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// T.125 MCS Domain PDU types (PER-encoded high 6 bits)
	mcsErectDomainRequest = 0x04
	mcsAttachUserRequest  = 0x28
	mcsAttachUserConfirm  = 0x2E
	mcsChannelJoinRequest = 0x38
	mcsChannelJoinConfirm = 0x3E
	mcsSendDataRequest    = 0x64
	mcsSendDataIndication = 0x68
	mcsDisconnectProvider = 0x21

	// GCC User Data block types (MS-RDPBCGR 2.2.1.3)
	csCore     uint16 = 0xC001
	csSecurity uint16 = 0xC002
	csNet      uint16 = 0xC003
	scCore     uint16 = 0x0C01
	scSecurity uint16 = 0x0C02
	scNet      uint16 = 0x0C03

	mcsBaseChannel uint16 = 1001
	mcsIOChannel   uint16 = 1003
)

func berLength(n int) []byte {
	if n < 0x80 {
		return []byte{byte(n)}
	}
	if n <= 0xFF {
		return []byte{0x81, byte(n)}
	}
	return []byte{0x82, byte(n >> 8), byte(n)}
}

func berTag(tag byte, body []byte) []byte {
	out := make([]byte, 0, 1+3+len(body))
	out = append(out, tag)
	out = append(out, berLength(len(body))...)
	out = append(out, body...)
	return out
}

func berInt(v int) []byte {
	var b []byte
	switch {
	case v <= 0x7F:
		b = []byte{byte(v)}
	case v <= 0x7FFF:
		b = []byte{byte(v >> 8), byte(v)}
	default:
		b = []byte{byte(v >> 16), byte(v >> 8), byte(v)}
	}
	return berTag(0x02, b)
}

func berOctetString(data []byte) []byte {
	return berTag(0x04, data)
}

func berDomainParams(maxChannels, maxUsers, maxTokens, maxPDUSize int) []byte {
	var body bytes.Buffer
	body.Write(berInt(maxChannels))
	body.Write(berInt(maxUsers))
	body.Write(berInt(maxTokens))
	body.Write(berInt(1)) // numPriorities
	body.Write(berInt(0)) // minThroughput
	body.Write(berInt(1)) // maxHeight
	body.Write(berInt(maxPDUSize))
	body.Write(berInt(2)) // protocolVersion
	return berTag(0x30, body.Bytes())
}

// buildMCSConnectInitial builds the T.125 Connect-Initial + GCC Conference Create Request.
func buildMCSConnectInitial(width, height int, selectedProto uint32, clientName string) []byte {
	if clientName == "" {
		clientName = "RDPCLIENT"
	}
	if len(clientName) > 15 {
		clientName = clientName[:15]
	}
	// CS_CORE (216 bytes)
	csCoreData := make([]byte, 216)
	binary.LittleEndian.PutUint16(csCoreData[0:2], csCore)
	binary.LittleEndian.PutUint16(csCoreData[2:4], uint16(len(csCoreData)))
	binary.LittleEndian.PutUint32(csCoreData[4:8], 0x00080004) // RDP 5.0+
	binary.LittleEndian.PutUint16(csCoreData[8:10], uint16(width))
	binary.LittleEndian.PutUint16(csCoreData[10:12], uint16(height))
	binary.LittleEndian.PutUint16(csCoreData[12:14], 0xCA01)     // RNS_UD_COLOR_8BPP
	binary.LittleEndian.PutUint16(csCoreData[14:16], 0xAA03)     // SASSequence
	binary.LittleEndian.PutUint32(csCoreData[16:20], 0x00000409) // US English keyboard
	binary.LittleEndian.PutUint32(csCoreData[20:24], 2600)       // clientBuild
	copy(csCoreData[24:56], encodeUTF16LE(clientName))           // clientName (32 bytes)
	binary.LittleEndian.PutUint32(csCoreData[56:60], 4)          // keyboardType (IBM enhanced)
	binary.LittleEndian.PutUint32(csCoreData[60:64], 0)          // keyboardSubType
	binary.LittleEndian.PutUint32(csCoreData[64:68], 12)         // keyboardFunctionKey
	binary.LittleEndian.PutUint16(csCoreData[132:134], 0xCA01)   // postBeta2ColorDepth
	binary.LittleEndian.PutUint16(csCoreData[134:136], 1)        // clientProductId
	binary.LittleEndian.PutUint32(csCoreData[136:140], 0)        // serialNumber
	binary.LittleEndian.PutUint16(csCoreData[140:142], 24)       // highColorDepth (24bpp)
	binary.LittleEndian.PutUint16(csCoreData[142:144], 0x0007)   // supportedColorDepths (24|16|15)
	binary.LittleEndian.PutUint16(csCoreData[144:146], 0x0001)   // earlyCapabilityFlags (RNS_UD_CS_SUPPORT_ERRINFO_PDU)
	// serverSelectedProtocol at offset 212
	binary.LittleEndian.PutUint32(csCoreData[212:216], selectedProto)

	// CS_SECURITY (12 bytes)
	csSecData := make([]byte, 12)
	binary.LittleEndian.PutUint16(csSecData[0:2], csSecurity)
	binary.LittleEndian.PutUint16(csSecData[2:4], 12)
	// encryptionMethods = 0 when using TLS/CredSSP

	// CS_NET (8 bytes, 0 static channels for core desktop)
	csNetData := make([]byte, 8)
	binary.LittleEndian.PutUint16(csNetData[0:2], csNet)
	binary.LittleEndian.PutUint16(csNetData[2:4], 8)
	binary.LittleEndian.PutUint32(csNetData[4:8], 0)

	gccUserData := append(append(csCoreData, csSecData...), csNetData...)

	// GCC Conference Create Request (PER-encoded T.124)
	var gcc bytes.Buffer
	gcc.Write([]byte{
		0x00, 0x05, 0x00, 0x14, 0x7C, 0x00, 0x01,
	})
	gccTailLen := 14 + len(gccUserData)
	gcc.WriteByte(byte(0x80 | ((gccTailLen >> 8) & 0x3F)))
	gcc.WriteByte(byte(gccTailLen & 0xFF))
	gcc.Write([]byte{
		0x00, 0x08, 0x00, 0x10, 0x00, 0x01, 0xC0, 0x00,
		0x44, 0x75, 0x63, 0x61, // "Duca" (H.221 client key)
	})
	gcc.WriteByte(byte(0x80 | ((len(gccUserData) >> 8) & 0x3F)))
	gcc.WriteByte(byte(len(gccUserData) & 0xFF))
	gcc.Write(gccUserData)

	// MCS Connect-Initial (Application 101 = 0x7F 0x65)
	var body bytes.Buffer
	body.Write(berOctetString([]byte{0x01})) // callingDomainSelector
	body.Write(berOctetString([]byte{0x01})) // calledDomainSelector
	body.Write([]byte{0x01, 0x01, 0xFF})     // upwardFlag = true
	body.Write(berDomainParams(34, 2, 0, 0xFFFF))
	body.Write(berDomainParams(1, 1, 1, 0x0420))
	body.Write(berDomainParams(0xFFFF, 0xFC17, 0xFFFF, 0xFFFF))
	body.Write(berOctetString(gcc.Bytes()))

	out := []byte{0x7F, 0x65}
	out = append(out, berLength(body.Len())...)
	out = append(out, body.Bytes()...)
	return out
}

func mcsHandshake(rw io.ReadWriter, width, height int, selectedProto uint32, clientName string) (userID uint16, ioChannel uint16, err error) {
	// 1. MCS Connect-Initial
	if err = writeX224Data(rw, buildMCSConnectInitial(width, height, selectedProto, clientName)); err != nil {
		return 0, 0, fmt.Errorf("rdp: send MCS Connect-Initial: %w", err)
	}
	resp, err := readX224Data(rw)
	if err != nil {
		return 0, 0, fmt.Errorf("rdp: read MCS Connect-Response: %w", err)
	}
	if len(resp) < 4 || resp[0] != 0x7F || resp[1] != 0x66 {
		return 0, 0, errors.New("rdp: invalid MCS Connect-Response header")
	}
	ioChannel = mcsIOChannel
	if parsedIO := parseSCNetIOChannel(resp); parsedIO != 0 {
		ioChannel = parsedIO
	}

	// 2. MCS Erect Domain Request
	if err = writeX224Data(rw, []byte{mcsErectDomainRequest, 0x01, 0x00, 0x01, 0x00}); err != nil {
		return 0, 0, fmt.Errorf("rdp: send ErectDomain: %w", err)
	}

	// 3. MCS Attach User Request / Confirm
	if err = writeX224Data(rw, []byte{mcsAttachUserRequest}); err != nil {
		return 0, 0, fmt.Errorf("rdp: send AttachUser: %w", err)
	}
	auResp, err := readX224Data(rw)
	if err != nil {
		return 0, 0, fmt.Errorf("rdp: read AttachUserConfirm: %w", err)
	}
	if len(auResp) < 4 || (auResp[0]&0xFC) != (mcsAttachUserConfirm&0xFC) || auResp[1] != 0 {
		return 0, 0, errors.New("rdp: MCS AttachUserConfirm rejected")
	}
	userID = binary.BigEndian.Uint16(auResp[2:4]) + mcsBaseChannel

	// 4. MCS Channel Join for userID and ioChannel
	for _, ch := range []uint16{userID, ioChannel} {
		var req [5]byte
		req[0] = mcsChannelJoinRequest
		binary.BigEndian.PutUint16(req[1:3], userID-mcsBaseChannel)
		binary.BigEndian.PutUint16(req[3:5], ch)
		if err = writeX224Data(rw, req[:]); err != nil {
			return 0, 0, fmt.Errorf("rdp: send ChannelJoin %d: %w", ch, err)
		}
		cjResp, err := readX224Data(rw)
		if err != nil {
			return 0, 0, fmt.Errorf("rdp: read ChannelJoinConfirm %d: %w", ch, err)
		}
		if len(cjResp) < 2 || (cjResp[0]&0xFC) != (mcsChannelJoinConfirm&0xFC) || cjResp[1] != 0 {
			return 0, 0, fmt.Errorf("rdp: MCS ChannelJoin %d rejected", ch)
		}
	}
	return userID, ioChannel, nil
}

func parseSCNetIOChannel(resp []byte) uint16 {
	// Locate "McDn" (server GCC H.221 key) and scan SC_* blocks for SC_NET (0x0C03).
	idx := bytes.Index(resp, []byte("McDn"))
	if idx < 0 || idx+6 >= len(resp) {
		return 0
	}
	p := resp[idx+4:]
	// Skip PER length (1 or 2 bytes)
	if len(p) > 0 && p[0]&0x80 != 0 {
		if len(p) < 2 {
			return 0
		}
		p = p[2:]
	} else if len(p) > 0 {
		p = p[1:]
	}
	for len(p) >= 4 {
		blockType := binary.LittleEndian.Uint16(p[0:2])
		blockLen := int(binary.LittleEndian.Uint16(p[2:4]))
		if blockLen < 4 || blockLen > len(p) {
			break
		}
		if blockType == scNet && blockLen >= 6 {
			return binary.LittleEndian.Uint16(p[4:6])
		}
		p = p[blockLen:]
	}
	return 0
}

// writeMCSSendData sends an MCS SendDataRequest carrying payload on channelID.
func writeMCSSendData(w io.Writer, userID, channelID uint16, payload []byte) error {
	var hdr [8]byte
	hdr[0] = mcsSendDataRequest
	binary.BigEndian.PutUint16(hdr[1:3], userID-mcsBaseChannel)
	binary.BigEndian.PutUint16(hdr[3:5], channelID)
	hdr[5] = 0x70 // high priority + segmentation begin|end
	var frame []byte
	if len(payload) < 0x80 {
		hdr[6] = byte(len(payload))
		frame = make([]byte, 7+len(payload))
		copy(frame[:7], hdr[:7])
		copy(frame[7:], payload)
	} else {
		hdr[6] = byte(0x80 | ((len(payload) >> 8) & 0x7F))
		hdr[7] = byte(len(payload) & 0xFF)
		frame = make([]byte, 8+len(payload))
		copy(frame[:8], hdr[:8])
		copy(frame[8:], payload)
	}
	return writeX224Data(w, frame)
}

// parseMCSSendDataIndication strips the MCS SendDataIndication header from an X.224 Data payload.
func parseMCSSendDataIndication(data []byte) (channelID uint16, payload []byte, disconnected bool, err error) {
	if len(data) < 1 {
		return 0, nil, false, errors.New("rdp: empty MCS PDU")
	}
	if data[0]>>2 == mcsDisconnectProvider>>2 {
		return 0, nil, true, nil
	}
	if len(data) < 7 || (data[0]&0xFC) != (mcsSendDataIndication&0xFC) {
		return 0, nil, false, fmt.Errorf("rdp: unexpected MCS PDU 0x%02x", data[0])
	}
	channelID = binary.BigEndian.Uint16(data[3:5])
	off := 6
	if data[off]&0x80 != 0 {
		if len(data) < off+2 {
			return 0, nil, false, errors.New("rdp: truncated MCS length")
		}
		off += 2
	} else {
		off++
	}
	return channelID, data[off:], false, nil
}
