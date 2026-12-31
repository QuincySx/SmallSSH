package rfb

import (
	"context"
	"crypto/des"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

func (c *Client) handshake(ctx context.Context) error {
	var versionBuf [12]byte
	if _, err := io.ReadFull(c.r, versionBuf[:]); err != nil {
		return fmt.Errorf("读取 RFB 版本失败: %w", err)
	}
	versionStr := string(versionBuf[:])
	if !strings.HasPrefix(versionStr, "RFB ") || len(versionStr) != 12 {
		return fmt.Errorf("非有效 RFB 服务器响应: %q", versionStr)
	}
	var major, minor int
	if _, err := fmt.Sscanf(versionStr, "RFB %03d.%03d\n", &major, &minor); err != nil || major != 3 {
		return fmt.Errorf("不支持的 RFB 协议版本: %q", strings.TrimSpace(versionStr))
	}
	c.serverProtoMinor = minor
	switch {
	case minor >= 8:
		c.protoMinor = 8
	case minor >= 7:
		c.protoMinor = 7
	default:
		c.protoMinor = 3
	}
	reply := fmt.Sprintf("RFB 003.%03d\n", c.protoMinor)
	if _, err := c.conn.Write([]byte(reply)); err != nil {
		return fmt.Errorf("发送 RFB 版本失败: %w", err)
	}

	if err := c.authenticate(ctx); err != nil {
		return err
	}

	// ClientInit: shared flag.
	var shared byte
	if c.cfg.Shared {
		shared = 1
	}
	if _, err := c.conn.Write([]byte{shared}); err != nil {
		return fmt.Errorf("发送 ClientInit 失败: %w", err)
	}

	// ServerInit: width(2), height(2), pixelFormat(16), nameLength(4), name.
	var initHdr [24]byte
	if _, err := io.ReadFull(c.r, initHdr[:]); err != nil {
		return fmt.Errorf("读取 ServerInit 失败: %w", err)
	}
	w := int(binary.BigEndian.Uint16(initHdr[0:2]))
	h := int(binary.BigEndian.Uint16(initHdr[2:4]))
	if w <= 0 || h <= 0 || w > maxRFBDesktopDim || h > maxRFBDesktopDim {
		return fmt.Errorf("远端桌面尺寸异常: %dx%d", w, h)
	}
	nameLen := binary.BigEndian.Uint32(initHdr[20:24])
	if nameLen > 1<<16 {
		return fmt.Errorf("远端桌面名称过长: %d", nameLen)
	}
	nameBytes := make([]byte, nameLen)
	if _, err := io.ReadFull(c.r, nameBytes); err != nil {
		return fmt.Errorf("读取远端桌面名称失败: %w", err)
	}

	c.mu.Lock()
	c.desktopName = string(nameBytes)
	c.remoteOS = DetectRemoteOS(c.serverProtoMinor, c.serverSecTypes, c.desktopName)
	c.fb = imageRGBA(w, h)
	c.backFB = imageRGBA(w, h)
	c.pf = canonicalPixelFormat
	c.mu.Unlock()
	return nil
}

func (c *Client) authenticate(ctx context.Context) error {
	if c.protoMinor == 3 {
		var secType uint32
		if err := binary.Read(c.r, binary.BigEndian, &secType); err != nil {
			return fmt.Errorf("读取安全类型失败: %w", err)
		}
		if secType == 0 {
			return fmt.Errorf("服务器拒绝连接: %s", c.readReason())
		}
		return c.runSecurityType(ctx, uint8(secType))
	}

	count, err := c.r.ReadByte()
	if err != nil {
		return fmt.Errorf("读取安全类型数量失败: %w", err)
	}
	if count == 0 {
		return fmt.Errorf("服务器拒绝连接: %s", c.readReason())
	}
	types := make([]uint8, count)
	if _, err := io.ReadFull(c.r, types); err != nil {
		return fmt.Errorf("读取安全类型列表失败: %w", err)
	}
	c.serverSecTypes = append([]uint8(nil), types...)
	chosen, ok := pickSecurityType(types)
	if !ok {
		return fmt.Errorf("不支持的 VNC 认证类型: %v", types)
	}
	if _, err := c.conn.Write([]byte{chosen}); err != nil {
		return fmt.Errorf("发送安全类型失败: %w", err)
	}
	return c.runSecurityType(ctx, chosen)
}

func pickSecurityType(offered []uint8) (uint8, bool) {
	// Prefer VNCAuth when offered so servers advertising anonymous-DH TLSVnc
	// inside VeNCrypt (e.g. TigerVNC defaults) succeed cleanly with Go crypto/tls;
	// VeNCrypt is selected whenever the server requires X509/TLS/Plain auth.
	for _, pref := range []uint8{SecVNCAuth, SecVeNCrypt, SecNone} {
		for _, t := range offered {
			if t == pref {
				return pref, true
			}
		}
	}
	return 0, false
}

func (c *Client) runSecurityType(ctx context.Context, sec uint8) error {
	switch sec {
	case SecNone:
		if c.protoMinor >= 8 {
			return c.readSecurityResult()
		}
		return nil
	case SecVNCAuth:
		if err := c.runVNCAuth(ctx); err != nil {
			return err
		}
		return c.readSecurityResult()
	case SecVeNCrypt:
		return c.runVeNCrypt(ctx)
	default:
		return fmt.Errorf("不支持的安全类型: %d", sec)
	}
}

func (c *Client) runVNCAuth(ctx context.Context) error {
	var challenge [16]byte
	if _, err := io.ReadFull(c.r, challenge[:]); err != nil {
		return fmt.Errorf("读取 VNC 认证挑战失败: %w", err)
	}
	if c.cfg.OnCredentials == nil {
		return errors.New("服务器需要 VNC 密码")
	}
	creds, err := c.cfg.OnCredentials(ctx, CredentialRequest{NeedPassword: true})
	if err != nil {
		return err
	}
	resp, err := vncDESResponse(creds.Password, challenge[:])
	if err != nil {
		return err
	}
	if _, err := c.conn.Write(resp[:]); err != nil {
		return fmt.Errorf("发送 VNC 认证响应失败: %w", err)
	}
	return nil
}

func (c *Client) runPlainAuth(ctx context.Context) error {
	if c.cfg.OnCredentials == nil {
		return errors.New("服务器需要 VNC 用户名和密码")
	}
	creds, err := c.cfg.OnCredentials(ctx, CredentialRequest{NeedUsername: true, NeedPassword: true})
	if err != nil {
		return err
	}
	user := []byte(creds.Username)
	pass := []byte(creds.Password)
	buf := make([]byte, 8+len(user)+len(pass))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(user)))
	binary.BigEndian.PutUint32(buf[4:8], uint32(len(pass)))
	copy(buf[8:], user)
	copy(buf[8+len(user):], pass)
	if _, err := c.conn.Write(buf); err != nil {
		return fmt.Errorf("发送 Plain 凭据失败: %w", err)
	}
	return c.readSecurityResult()
}

func (c *Client) runVeNCrypt(ctx context.Context) error {
	var ver [2]byte
	if _, err := io.ReadFull(c.r, ver[:]); err != nil {
		return fmt.Errorf("读取 VeNCrypt 版本失败: %w", err)
	}
	if ver[0] != 0 || ver[1] < 2 {
		return fmt.Errorf("不支持的 VeNCrypt 版本: %d.%d", ver[0], ver[1])
	}
	if _, err := c.conn.Write([]byte{0, 2}); err != nil {
		return err
	}
	status, err := c.r.ReadByte()
	if err != nil {
		return err
	}
	if status != 0 {
		return errors.New("服务器拒绝 VeNCrypt 0.2")
	}
	count, err := c.r.ReadByte()
	if err != nil {
		return err
	}
	if count == 0 {
		return errors.New("VeNCrypt 未提供可用认证子类型")
	}
	subtypes := make([]uint32, count)
	for i := range subtypes {
		if err := binary.Read(c.r, binary.BigEndian, &subtypes[i]); err != nil {
			return err
		}
	}
	chosen, ok := pickVeNCryptSubtype(subtypes, c.cfg.AllowInsecurePlainAuth)
	if !ok {
		return fmt.Errorf("不支持的 VeNCrypt 子类型: %v", subtypes)
	}
	if err := binary.Write(c.conn, binary.BigEndian, chosen); err != nil {
		return err
	}
	ack, err := c.r.ReadByte()
	if err != nil {
		return err
	}
	if ack != 1 {
		return fmt.Errorf("服务器拒绝 VeNCrypt 子类型 %d", chosen)
	}

	switch chosen {
	case VeNCryptX509None, VeNCryptX509Vnc, VeNCryptX509Plain, VeNCryptTLSNone, VeNCryptTLSVnc, VeNCryptTLSPlain:
		if err := c.upgradeTLS(ctx); err != nil {
			return err
		}
	}

	switch chosen {
	case VeNCryptTLSNone, VeNCryptX509None:
		return c.readSecurityResult()
	case VeNCryptTLSVnc, VeNCryptX509Vnc:
		if err := c.runVNCAuth(ctx); err != nil {
			return err
		}
		return c.readSecurityResult()
	case VeNCryptPlain, VeNCryptTLSPlain, VeNCryptX509Plain:
		return c.runPlainAuth(ctx)
	case uint32(SecVNCAuth):
		if err := c.runVNCAuth(ctx); err != nil {
			return err
		}
		return c.readSecurityResult()
	case uint32(SecNone):
		return c.readSecurityResult()
	default:
		return fmt.Errorf("未处理的 VeNCrypt 子类型: %d", chosen)
	}
}

func pickVeNCryptSubtype(offered []uint32, allowPlain bool) (uint32, bool) {
	// Prefer X509-based TLS (supported by Go crypto/tls with standard certs) and
	// fallback to VNCAuth / None. Unencrypted VeNCryptPlain (plaintext password
	// over raw TCP) is disabled unless explicitly allowed via Config.
	prefs := []uint32{
		VeNCryptX509Vnc,
		VeNCryptX509Plain,
		VeNCryptX509None,
		uint32(SecVNCAuth),
	}
	if allowPlain {
		prefs = append(prefs, VeNCryptPlain)
	}
	prefs = append(prefs,
		uint32(SecNone),
		VeNCryptTLSVnc,
		VeNCryptTLSPlain,
		VeNCryptTLSNone,
	)
	for _, pref := range prefs {
		for _, s := range offered {
			if s == pref {
				return pref, true
			}
		}
	}
	return 0, false
}

func (c *Client) upgradeTLS(ctx context.Context) error {
	baseConn := c.conn
	if buffered := c.r.Buffered(); buffered > 0 {
		peeked, _ := c.r.Peek(buffered)
		extra := append([]byte(nil), peeked...)
		baseConn = &prefixConn{Conn: baseConn, prefix: extra}
	}
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: c.cfg.ServerName,
	}
	if c.cfg.OnVerifyCertificate != nil {
		// Caller explicitly performs SHA-256 fingerprint / TOFU verification.
		tlsCfg.InsecureSkipVerify = true
	}
	tlsConn := tls.Client(baseConn, tlsCfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("VNC TLS 握手失败: %w", err)
	}
	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		_ = tlsConn.Close()
		return errors.New("VNC 服务器未提供 TLS 证书")
	}
	if c.cfg.OnVerifyCertificate != nil {
		fp := sha256Fingerprint(state.PeerCertificates[0].Raw)
		if err := c.cfg.OnVerifyCertificate(ctx, fp); err != nil {
			_ = tlsConn.Close()
			return err
		}
	}
	c.setConn(tlsConn)
	return nil
}

func (c *Client) readSecurityResult() error {
	var code uint32
	if err := binary.Read(c.r, binary.BigEndian, &code); err != nil {
		return fmt.Errorf("读取 VNC 认证结果失败: %w", err)
	}
	if code == 0 {
		return nil
	}
	reason := ""
	if c.protoMinor >= 8 {
		reason = c.readReason()
	}
	if reason != "" {
		return fmt.Errorf("VNC 登录失败: %s", reason)
	}
	return errors.New("VNC 登录失败：密码或凭据不正确")
}

func (c *Client) readReason() string {
	var length uint32
	if err := binary.Read(c.r, binary.BigEndian, &length); err != nil || length == 0 || length > 4096 {
		return ""
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(c.r, buf); err != nil {
		return ""
	}
	return strings.TrimSpace(string(buf))
}

// vncDESResponse implements the classic RFB VNCAuth DES challenge-response with
// bit-reversed key bytes (RFC 6143 §7.2.2).
func vncDESResponse(password string, challenge []byte) ([16]byte, error) {
	var out [16]byte
	var key [8]byte
	for i := 0; i < 8 && i < len(password); i++ {
		key[i] = reverseBits(password[i])
	}
	block, err := des.NewCipher(key[:])
	if err != nil {
		return out, err
	}
	block.Encrypt(out[0:8], challenge[0:8])
	block.Encrypt(out[8:16], challenge[8:16])
	return out, nil
}

func reverseBits(b byte) byte {
	b = (b&0xF0)>>4 | (b&0x0F)<<4
	b = (b&0xCC)>>2 | (b&0x33)<<2
	b = (b&0xAA)>>1 | (b&0x55)<<1
	return b
}

type prefixConn struct {
	net.Conn
	prefix []byte
}

func (p *prefixConn) Read(b []byte) (int, error) {
	if len(p.prefix) > 0 {
		n := copy(b, p.prefix)
		p.prefix = p.prefix[n:]
		return n, nil
	}
	return p.Conn.Read(b)
}
