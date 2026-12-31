package rdp

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"strings"
	"time"
	"unicode/utf16"
)

// --- Pure-Go stdlib MD4 (RFC 1320) for NTLMv2 NT hash ---

func md4Sum(data []byte) [16]byte {
	var h0 uint32 = 0x67452301
	var h1 uint32 = 0xefcdab89
	var h2 uint32 = 0x98badcfe
	var h3 uint32 = 0x10325476

	msgLen := uint64(len(data))
	padded := make([]byte, len(data)+1)
	copy(padded, data)
	padded[len(data)] = 0x80
	for len(padded)%64 != 56 {
		padded = append(padded, 0)
	}
	var bitLen [8]byte
	binary.LittleEndian.PutUint64(bitLen[:], msgLen*8)
	padded = append(padded, bitLen[:]...)

	var x [16]uint32
	for off := 0; off < len(padded); off += 64 {
		for i := 0; i < 16; i++ {
			x[i] = binary.LittleEndian.Uint32(padded[off+i*4 : off+i*4+4])
		}
		a, b, c, d := h0, h1, h2, h3

		r1 := [16]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
		s1 := [4]int{3, 7, 11, 19}
		for i := 0; i < 16; i++ {
			f := (b & c) | (^b & d)
			t := bits.RotateLeft32(a+f+x[r1[i]], s1[i%4])
			a, b, c, d = d, t, b, c
		}
		r2 := [16]int{0, 4, 8, 12, 1, 5, 9, 13, 2, 6, 10, 14, 3, 7, 11, 15}
		s2 := [4]int{3, 5, 9, 13}
		for i := 0; i < 16; i++ {
			g := (b & c) | (b & d) | (c & d)
			t := bits.RotateLeft32(a+g+x[r2[i]]+0x5a827999, s2[i%4])
			a, b, c, d = d, t, b, c
		}
		r3 := [16]int{0, 8, 4, 12, 2, 10, 6, 14, 1, 9, 5, 13, 3, 11, 7, 15}
		s3 := [4]int{3, 9, 11, 15}
		for i := 0; i < 16; i++ {
			h := b ^ c ^ d
			t := bits.RotateLeft32(a+h+x[r3[i]]+0x6ed9eba1, s3[i%4])
			a, b, c, d = d, t, b, c
		}

		h0 += a
		h1 += b
		h2 += c
		h3 += d
	}

	var out [16]byte
	binary.LittleEndian.PutUint32(out[0:4], h0)
	binary.LittleEndian.PutUint32(out[4:8], h1)
	binary.LittleEndian.PutUint32(out[8:12], h2)
	binary.LittleEndian.PutUint32(out[12:16], h3)
	return out
}

func encodeUTF16LE(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], v)
	}
	return out
}

func hmacMD5(key, data []byte) []byte {
	m := hmac.New(md5.New, key)
	m.Write(data)
	return m.Sum(nil)
}

func extractSubjectPublicKeyBits(spkiDER []byte) ([]byte, error) {
	var spki struct {
		Algorithm asn1.RawValue
		PublicKey asn1.BitString
	}
	if _, err := asn1.Unmarshal(spkiDER, &spki); err != nil {
		return nil, fmt.Errorf("rdp: parse server SubjectPublicKeyInfo: %w", err)
	}
	if len(spki.PublicKey.Bytes) == 0 {
		return nil, errors.New("rdp: empty server subjectPublicKey")
	}
	return spki.PublicKey.Bytes, nil
}

// --- SPNEGO (RFC 4178) encapsulation for NTLMSSP ---

var (
	oidSPNEGO  = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 2}
	oidNTLMSSP = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 311, 2, 1, 10}
)

type spnegoNegTokenInit struct {
	MechTypes []asn1.ObjectIdentifier `asn1:"explicit,tag:0"`
	MechToken []byte                  `asn1:"optional,explicit,tag:2"`
}

type spnegoNegTokenResp struct {
	NegState      asn1.Enumerated       `asn1:"optional,explicit,tag:0"`
	SupportedMech asn1.ObjectIdentifier `asn1:"optional,explicit,tag:1"`
	ResponseToken []byte                `asn1:"optional,explicit,tag:2"`
	MechListMIC   []byte                `asn1:"optional,explicit,tag:3"`
}

// wrapSPNEGOInit wraps an NTLM Type 1 token inside GSS-API InitialContextToken + SPNEGO NegTokenInit.
func wrapSPNEGOInit(ntlmToken []byte) ([]byte, error) {
	initDER, err := asn1.Marshal(spnegoNegTokenInit{
		MechTypes: []asn1.ObjectIdentifier{oidNTLMSSP},
		MechToken: ntlmToken,
	})
	if err != nil {
		return nil, err
	}
	// Context-specific [0] EXPLICIT around NegTokenInit
	taggedInit := berTag(0xA0, initDER)
	oidDER, err := asn1.Marshal(oidSPNEGO)
	if err != nil {
		return nil, err
	}
	body := append(oidDER, taggedInit...)
	// GSS-API Application [0] IMPLICIT (0x60)
	return berTag(0x60, body), nil
}

// wrapSPNEGOResp wraps an NTLM Type 3 token inside SPNEGO NegTokenResp ([1] EXPLICIT).
func wrapSPNEGOResp(ntlmToken []byte) ([]byte, error) {
	respDER, err := asn1.Marshal(spnegoNegTokenResp{
		ResponseToken: ntlmToken,
	})
	if err != nil {
		return nil, err
	}
	return berTag(0xA1, respDER), nil
}

// unwrapSPNEGOToken extracts the inner NTLMSSP token from either a SPNEGO
// NegTokenResp (0xA1...) or a raw NTLMSSP\x00 token.
func unwrapSPNEGOToken(raw []byte) ([]byte, bool, error) {
	if bytes.HasPrefix(raw, []byte("NTLMSSP\x00")) {
		return raw, false, nil
	}
	if len(raw) > 2 && raw[0] == 0xA1 {
		var inner asn1.RawValue
		if _, err := asn1.Unmarshal(raw, &inner); err != nil {
			return nil, true, fmt.Errorf("rdp: decode SPNEGO NegTokenResp wrapper: %w", err)
		}
		var resp spnegoNegTokenResp
		if _, err := asn1.Unmarshal(inner.Bytes, &resp); err != nil {
			return nil, true, fmt.Errorf("rdp: decode SPNEGO NegTokenResp: %w", err)
		}
		if len(resp.ResponseToken) == 0 {
			return nil, true, errors.New("rdp: SPNEGO response missing NTLM token")
		}
		return resp.ResponseToken, true, nil
	}
	return nil, false, errors.New("rdp: unsupported NegoToken format")
}

// --- MS-NLMP (NTLMv2) with Extended Session Security, Key Exchange & MIC ---

const (
	ntlmFlagUnicode    uint32 = 0x00000001
	ntlmFlagRequestTgt uint32 = 0x00000004
	ntlmFlagSign       uint32 = 0x00000010
	ntlmFlagSeal       uint32 = 0x00000020
	ntlmFlagNTLM       uint32 = 0x00000200
	ntlmFlagAlwaysSign uint32 = 0x00008000
	ntlmFlagExtSec     uint32 = 0x00080000
	ntlmFlagTargetInfo uint32 = 0x00800000
	ntlmFlagVersion    uint32 = 0x02000000
	ntlmFlag128        uint32 = 0x20000000
	ntlmFlagKeyExch    uint32 = 0x40000000
	ntlmFlag56         uint32 = 0x80000000

	avIDEOL       uint16 = 0x0000
	avIDFlags     uint16 = 0x0006
	avIDTimestamp uint16 = 0x0007
)

type ntlmSession struct {
	domain, user, password string
	workstation            string
	negFlags               uint32
	negMsg                 []byte
	clientSignKey          []byte
	serverSignKey          []byte
	clientSeal             *rc4.Cipher
	serverSeal             *rc4.Cipher
	clientSeqNum           uint32
	serverSeqNum           uint32
}

func (n *ntlmSession) negotiateMessage() []byte {
	flags := ntlmFlagUnicode | ntlmFlagRequestTgt | ntlmFlagSign | ntlmFlagSeal |
		ntlmFlagNTLM | ntlmFlagAlwaysSign | ntlmFlagExtSec | ntlmFlagVersion |
		ntlmFlag128 | ntlmFlagKeyExch | ntlmFlag56
	n.negFlags = flags
	// 32-byte header + 8-byte Version (Windows 10.0.19041, NTLM rev 15)
	msg := make([]byte, 40)
	copy(msg[0:8], "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(msg[8:12], 1) // Type 1
	binary.LittleEndian.PutUint32(msg[12:16], flags)
	msg[32] = 10 // MajorVersion
	msg[33] = 0  // MinorVersion
	binary.LittleEndian.PutUint16(msg[34:36], 19041)
	msg[39] = 15 // NTLMRevisionCurrent
	n.negMsg = append([]byte(nil), msg...)
	return msg
}

// patchTargetInfoForMIC extracts MsvAvTimestamp (if present) and returns a
// sanitized copy of targetInfo with MsvAvFlags |= 0x0002 (MIC present).
func patchTargetInfoForMIC(targetInfo []byte) (patched []byte, serverTimestamp uint64, hasTimestamp bool) {
	type avPair struct {
		id  uint16
		val []byte
	}
	var pairs []avPair
	off := 0
	foundFlags := false
	for off+4 <= len(targetInfo) {
		id := binary.LittleEndian.Uint16(targetInfo[off : off+2])
		l := int(binary.LittleEndian.Uint16(targetInfo[off+2 : off+4]))
		off += 4
		if id == avIDEOL {
			break
		}
		if off+l > len(targetInfo) {
			break
		}
		val := append([]byte(nil), targetInfo[off:off+l]...)
		off += l
		if id == avIDTimestamp && len(val) == 8 {
			serverTimestamp = binary.LittleEndian.Uint64(val)
			hasTimestamp = true
		}
		if id == avIDFlags && len(val) == 4 {
			v := binary.LittleEndian.Uint32(val) | 0x00000002 // MIC present
			binary.LittleEndian.PutUint32(val, v)
			foundFlags = true
		}
		pairs = append(pairs, avPair{id: id, val: val})
	}
	if !foundFlags {
		var f [4]byte
		binary.LittleEndian.PutUint32(f[:], 0x00000002)
		pairs = append(pairs, avPair{id: avIDFlags, val: f[:]})
	}
	var out bytes.Buffer
	for _, p := range pairs {
		_ = binary.Write(&out, binary.LittleEndian, p.id)
		_ = binary.Write(&out, binary.LittleEndian, uint16(len(p.val)))
		out.Write(p.val)
	}
	// MsvAvEOL
	out.Write([]byte{0, 0, 0, 0})
	return out.Bytes(), serverTimestamp, hasTimestamp
}

func (n *ntlmSession) processChallenge(challenge []byte) ([]byte, error) {
	if len(challenge) < 32 || !bytes.Equal(challenge[0:8], []byte("NTLMSSP\x00")) || binary.LittleEndian.Uint32(challenge[8:12]) != 2 {
		return nil, errors.New("rdp: invalid NTLM challenge message")
	}
	serverFlags := binary.LittleEndian.Uint32(challenge[20:24])
	if serverFlags&ntlmFlagExtSec == 0 {
		return nil, errors.New("rdp: server NTLM challenge does not support Extended Session Security")
	}
	serverChallenge := challenge[24:32]

	var targetInfo []byte
	if len(challenge) >= 48 && serverFlags&ntlmFlagTargetInfo != 0 {
		tiLen := uint64(binary.LittleEndian.Uint16(challenge[40:42]))
		tiOff := uint64(binary.LittleEndian.Uint32(challenge[44:48]))
		if tiOff <= uint64(len(challenge)) && tiLen <= uint64(len(challenge))-tiOff {
			targetInfo = challenge[int(tiOff):int(tiOff+tiLen)]
		}
	}

	patchedTI, serverTS, hasServerTS := patchTargetInfoForMIC(targetInfo)

	// NTLMv2 hash = HMAC-MD5(MD4(UTF16LE(password)), UTF16LE(UPPER(user) + domain))
	ntHash := md4Sum(encodeUTF16LE(n.password))
	ntlmv2Hash := hmacMD5(ntHash[:], encodeUTF16LE(strings.ToUpper(n.user)+n.domain))

	var clientChallenge [8]byte
	_, _ = io.ReadFull(rand.Reader, clientChallenge[:])

	filetime := uint64((time.Now().Unix() + 11644473600) * 10000000)
	if hasServerTS {
		filetime = serverTS
	}

	// Build NTLMv2 temp blob (MS-NLMP 2.2.2.7)
	blob := make([]byte, 28+len(patchedTI)+4)
	blob[0] = 1
	blob[1] = 1
	binary.LittleEndian.PutUint64(blob[8:16], filetime)
	copy(blob[16:24], clientChallenge[:])
	copy(blob[28:], patchedTI)

	ntProofStr := hmacMD5(ntlmv2Hash, append(append([]byte(nil), serverChallenge...), blob...))
	ntResponse := append(append([]byte(nil), ntProofStr...), blob...)
	lmResponse := make([]byte, 24) // Zeroed LMv2 response when MsvAvTimestamp is present

	sessionBaseKey := hmacMD5(ntlmv2Hash, ntProofStr)
	exportedSessionKey := sessionBaseKey
	var encryptedRandomSessionKey []byte
	flags := (n.negFlags & serverFlags) | ntlmFlagUnicode | ntlmFlagNTLM | ntlmFlagExtSec |
		ntlmFlagSign | ntlmFlagSeal | ntlmFlagAlwaysSign | ntlmFlagVersion | ntlmFlag128
	if len(patchedTI) > 0 {
		flags |= ntlmFlagTargetInfo
	}
	if serverFlags&ntlmFlagKeyExch != 0 {
		flags |= ntlmFlagKeyExch
		exportedSessionKey = make([]byte, 16)
		_, _ = io.ReadFull(rand.Reader, exportedSessionKey)
		c, err := rc4.NewCipher(sessionBaseKey)
		if err != nil {
			return nil, err
		}
		encryptedRandomSessionKey = make([]byte, 16)
		c.XORKeyStream(encryptedRandomSessionKey, exportedSessionKey)
	}

	// Derive signing & sealing keys (MS-NLMP 3.4.5.2 & 3.4.5.3)
	n.clientSignKey = md5Concat(exportedSessionKey, []byte("session key to client-to-server signing key magic constant\x00"))
	n.serverSignKey = md5Concat(exportedSessionKey, []byte("session key to server-to-client signing key magic constant\x00"))
	clientSealKey := md5Concat(exportedSessionKey, []byte("session key to client-to-server sealing key magic constant\x00"))
	serverSealKey := md5Concat(exportedSessionKey, []byte("session key to server-to-client sealing key magic constant\x00"))
	var err error
	if n.clientSeal, err = rc4.NewCipher(clientSealKey); err != nil {
		return nil, err
	}
	if n.serverSeal, err = rc4.NewCipher(serverSealKey); err != nil {
		return nil, err
	}

	workstation := n.workstation
	if workstation == "" {
		workstation = "RDPCLIENT"
	}
	domainBytes := encodeUTF16LE(n.domain)
	userBytes := encodeUTF16LE(n.user)
	workstationBytes := encodeUTF16LE(workstation)

	// Header = 64 bytes base + 8 bytes Version + 16 bytes MIC = 88 bytes
	const headerLen = 88
	off := headerLen
	putSecBuf := func(buf []byte, pos int, data []byte) {
		binary.LittleEndian.PutUint16(buf[pos:pos+2], uint16(len(data)))
		binary.LittleEndian.PutUint16(buf[pos+2:pos+4], uint16(len(data)))
		binary.LittleEndian.PutUint32(buf[pos+4:pos+8], uint32(off))
		off += len(data)
	}

	totalLen := headerLen + len(lmResponse) + len(ntResponse) + len(domainBytes) + len(userBytes) + len(workstationBytes) + len(encryptedRandomSessionKey)
	msg := make([]byte, totalLen)
	copy(msg[0:8], "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(msg[8:12], 3) // Type 3
	putSecBuf(msg, 12, lmResponse)
	putSecBuf(msg, 20, ntResponse)
	putSecBuf(msg, 28, domainBytes)
	putSecBuf(msg, 36, userBytes)
	putSecBuf(msg, 44, workstationBytes)
	putSecBuf(msg, 52, encryptedRandomSessionKey)
	binary.LittleEndian.PutUint32(msg[60:64], flags)
	// Version at 64..72
	msg[64] = 10
	msg[65] = 0
	binary.LittleEndian.PutUint16(msg[66:68], 19041)
	msg[71] = 15
	// MIC at 72..88 starts zeroed while computing MIC

	cursor := headerLen
	for _, part := range [][]byte{lmResponse, ntResponse, domainBytes, userBytes, workstationBytes, encryptedRandomSessionKey} {
		copy(msg[cursor:], part)
		cursor += len(part)
	}

	// Compute MIC = HMAC_MD5(ExportedSessionKey, NEGOTIATE || CHALLENGE || AUTHENTICATE_zero_mic)
	micInput := make([]byte, 0, len(n.negMsg)+len(challenge)+len(msg))
	micInput = append(micInput, n.negMsg...)
	micInput = append(micInput, challenge...)
	micInput = append(micInput, msg...)
	mic := hmacMD5(exportedSessionKey, micInput)
	copy(msg[72:88], mic[:16])

	return msg, nil
}

func md5Concat(a, b []byte) []byte {
	h := md5.New()
	h.Write(a)
	h.Write(b)
	return h.Sum(nil)
}

// seal encrypts plaintext with clientSeal and signs with clientSignKey -> [16-byte sig || ciphertext].
func (n *ntlmSession) seal(plaintext []byte) []byte {
	ciphertext := make([]byte, len(plaintext))
	n.clientSeal.XORKeyStream(ciphertext, plaintext)

	var seqBuf [4]byte
	binary.LittleEndian.PutUint32(seqBuf[:], n.clientSeqNum)
	mac := hmacMD5(n.clientSignKey, append(seqBuf[:], plaintext...))
	checksum := make([]byte, 8)
	n.clientSeal.XORKeyStream(checksum, mac[:8])

	sig := make([]byte, 16)
	binary.LittleEndian.PutUint32(sig[0:4], 1) // Version 1
	copy(sig[4:12], checksum)
	binary.LittleEndian.PutUint32(sig[12:16], n.clientSeqNum)
	n.clientSeqNum++
	return append(sig, ciphertext...)
}

// unseal decrypts [16-byte NTLM sig || ciphertext] from the server and verifies
// its HMAC-MD5 signature and sequence number before returning plaintext.
func (n *ntlmSession) unseal(sealed []byte) ([]byte, error) {
	if len(sealed) < 16 {
		return nil, errors.New("rdp: truncated NTLM sealed token")
	}
	sig := sealed[:16]
	ciphertext := sealed[16:]
	if binary.LittleEndian.Uint32(sig[0:4]) != 1 {
		return nil, errors.New("rdp: unsupported NTLM signature version")
	}
	seq := binary.LittleEndian.Uint32(sig[12:16])
	if seq != n.serverSeqNum {
		return nil, fmt.Errorf("rdp: unexpected NTLM server sequence %d (want %d)", seq, n.serverSeqNum)
	}
	plaintext := make([]byte, len(ciphertext))
	n.serverSeal.XORKeyStream(plaintext, ciphertext)

	var seqBuf [4]byte
	binary.LittleEndian.PutUint32(seqBuf[:], seq)
	mac := hmacMD5(n.serverSignKey, append(seqBuf[:], plaintext...))
	expectedChecksum := make([]byte, 8)
	n.serverSeal.XORKeyStream(expectedChecksum, mac[:8])
	if !hmac.Equal(sig[4:12], expectedChecksum) {
		return nil, errors.New("rdp: NTLM server signature verification failed")
	}
	n.serverSeqNum++
	return plaintext, nil
}

// --- MS-CSSP CredSSP (TSRequest ASN.1 DER) ---

type tsNegoDataItem struct {
	NegoToken []byte `asn1:"explicit,tag:0"`
}

type tsRequest struct {
	Version     int              `asn1:"explicit,tag:0"`
	NegoTokens  []tsNegoDataItem `asn1:"optional,explicit,tag:1"`
	AuthInfo    []byte           `asn1:"optional,explicit,tag:2"`
	PubKeyAuth  []byte           `asn1:"optional,explicit,tag:3"`
	ErrorCode   int64            `asn1:"optional,explicit,tag:4"`
	ClientNonce []byte           `asn1:"optional,explicit,tag:5"`
}

type tsCredentials struct {
	CredType    int    `asn1:"explicit,tag:0"`
	Credentials []byte `asn1:"explicit,tag:1"`
}

type tsPasswordCreds struct {
	DomainName []byte `asn1:"explicit,tag:0"`
	UserName   []byte `asn1:"explicit,tag:1"`
	Password   []byte `asn1:"explicit,tag:2"`
}

func credSSPBindingHash(label string, nonce, subjectPubKey []byte) []byte {
	h := sha256.New()
	h.Write([]byte(label))
	h.Write(nonce)
	h.Write(subjectPubKey)
	return h.Sum(nil)
}

func performCredSSP(rw io.ReadWriter, domain, user, password, clientName string, serverSubjectPubKey []byte) error {
	if len(serverSubjectPubKey) == 0 {
		return errors.New("rdp: missing server subjectPublicKey for CredSSP binding")
	}
	sess := &ntlmSession{domain: domain, user: user, password: password, workstation: clientName}

	// Step 1: Send TSRequest with SPNEGO-wrapped NTLM Type 1 (Negotiate)
	var clientNonce [32]byte
	_, _ = io.ReadFull(rand.Reader, clientNonce[:])

	spnegoInit, err := wrapSPNEGOInit(sess.negotiateMessage())
	if err != nil {
		return err
	}
	req1, err := asn1.Marshal(tsRequest{
		Version:     6,
		NegoTokens:  []tsNegoDataItem{{NegoToken: spnegoInit}},
		ClientNonce: clientNonce[:],
	})
	if err != nil {
		return err
	}
	if _, err := rw.Write(req1); err != nil {
		return fmt.Errorf("rdp: credssp send negotiate: %w", err)
	}

	// Step 2: Receive TSRequest with SPNEGO/NTLM Type 2 (Challenge)
	rawResp1, err := readDERElement(rw)
	if err != nil {
		return fmt.Errorf("rdp: credssp read challenge: %w", err)
	}
	var resp1 tsRequest
	if _, err := asn1.Unmarshal(rawResp1, &resp1); err != nil {
		return fmt.Errorf("rdp: credssp decode challenge: %w", err)
	}
	if resp1.ErrorCode != 0 {
		return fmt.Errorf("rdp: credssp server error (NTSTATUS 0x%08x)", uint32(resp1.ErrorCode))
	}
	if len(resp1.NegoTokens) == 0 {
		return errors.New("rdp: credssp challenge missing NegoToken")
	}
	ntlmChallenge, usedSPNEGO, err := unwrapSPNEGOToken(resp1.NegoTokens[0].NegoToken)
	if err != nil {
		return err
	}

	// Step 3: Send NTLM Type 3 (Authenticate) + PubKeyAuth
	authToken, err := sess.processChallenge(ntlmChallenge)
	if err != nil {
		return err
	}
	wireAuthToken := authToken
	if usedSPNEGO {
		wireAuthToken, err = wrapSPNEGOResp(authToken)
		if err != nil {
			return err
		}
	}

	if resp1.Version < 5 {
		return fmt.Errorf("rdp: credssp server version %d is insecure (version >= 5 required to prevent CVE-2018-0886)", resp1.Version)
	}
	protoVer := min(resp1.Version, 6)
	pubKeyPlain := credSSPBindingHash("CredSSP Client-To-Server Binding Hash\x00", clientNonce[:], serverSubjectPubKey)
	pubKeyAuth := sess.seal(pubKeyPlain)

	req2, err := asn1.Marshal(tsRequest{
		Version:     protoVer,
		NegoTokens:  []tsNegoDataItem{{NegoToken: wireAuthToken}},
		PubKeyAuth:  pubKeyAuth,
		ClientNonce: clientNonce[:],
	})
	if err != nil {
		return err
	}
	if _, err := rw.Write(req2); err != nil {
		return fmt.Errorf("rdp: credssp send authenticate: %w", err)
	}

	// Step 4: Receive and strictly verify server PubKeyAuth BEFORE sending credentials!
	rawResp2, err := readDERElement(rw)
	if err != nil {
		return fmt.Errorf("rdp: credssp read pubkey verify: %w", err)
	}
	var resp2 tsRequest
	if _, err := asn1.Unmarshal(rawResp2, &resp2); err != nil {
		return fmt.Errorf("rdp: credssp decode pubkey verify: %w", err)
	}
	if resp2.ErrorCode != 0 {
		return fmt.Errorf("rdp: credssp authentication failed (NTSTATUS 0x%08x)", uint32(resp2.ErrorCode))
	}
	if len(resp2.PubKeyAuth) == 0 {
		return errors.New("rdp: credssp authentication rejected by server")
	}
	serverPubKeyPlain, err := sess.unseal(resp2.PubKeyAuth)
	if err != nil {
		return fmt.Errorf("rdp: credssp verify server PubKeyAuth: %w", err)
	}
	want := credSSPBindingHash("CredSSP Server-To-Client Binding Hash\x00", clientNonce[:], serverSubjectPubKey)
	if !hmac.Equal(serverPubKeyPlain, want) {
		return errors.New("rdp: credssp server channel binding hash mismatch (possible MitM)")
	}

	// Step 5: Send encrypted TSCredentials (TSPasswordCreds)
	pwCredsDER, err := asn1.Marshal(tsPasswordCreds{
		DomainName: encodeUTF16LE(domain),
		UserName:   encodeUTF16LE(user),
		Password:   encodeUTF16LE(password),
	})
	if err != nil {
		return err
	}
	tsCredsDER, err := asn1.Marshal(tsCredentials{
		CredType:    1, // TSPasswordCreds
		Credentials: pwCredsDER,
	})
	if err != nil {
		return err
	}
	authInfo := sess.seal(tsCredsDER)
	req3, err := asn1.Marshal(tsRequest{
		Version:  protoVer,
		AuthInfo: authInfo,
	})
	if err != nil {
		return err
	}
	if _, err := rw.Write(req3); err != nil {
		return fmt.Errorf("rdp: credssp send credentials: %w", err)
	}
	return nil
}

// readDERElement reads a single ASN.1 DER TLV element from r.
func readDERElement(r io.Reader) ([]byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	out := append([]byte(nil), hdr[:]...)
	var bodyLen int
	if hdr[1]&0x80 == 0 {
		bodyLen = int(hdr[1])
	} else {
		nBytes := int(hdr[1] & 0x7F)
		if nBytes == 0 || nBytes > 4 {
			return nil, errors.New("rdp: invalid ASN.1 DER length")
		}
		lenBuf := make([]byte, nBytes)
		if _, err := io.ReadFull(r, lenBuf); err != nil {
			return nil, err
		}
		out = append(out, lenBuf...)
		for _, b := range lenBuf {
			bodyLen = (bodyLen << 8) | int(b)
		}
	}
	if bodyLen > 1<<20 {
		return nil, errors.New("rdp: ASN.1 DER element too large")
	}
	body := make([]byte, bodyLen)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return append(out, body...), nil
}
