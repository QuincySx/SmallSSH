package identityagent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/asn1"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"os/exec"
	"strings"
)

// An OpenSSH security key signs the application hash, a presence flag,
// a counter, and the SHA-256 digest of the SSH authentication payload.
const usbApplication = "ssh:smallssh"

// Public manufacturer roots from developers.yubico.com/U2F/Attestation_and_Metadata/.
// Never use the OS web PKI for authenticator attestation.
//
//go:embed yubico-fido-roots.crt
var usbRoots []byte

type usbTools struct {
	token, cred, assert string
	configure           func(*exec.Cmd)
}

var noUSB = errors.New("请连接一把支持 U2F 的 YubiKey，再重试。")
var invalidUSB = errors.New("安全密钥未通过硬件验证。")

// Limit device-controlled output while allowing the child to exit normally.
type boundedOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 128<<10 {
		b.overflow = true
		return len(p), nil
	}
	return b.buf.Write(p)
}
func (h usbTools) run(ctx context.Context, path, input string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	h.configure(cmd)
	cmd.Stdin = strings.NewReader(input)
	var out boundedOutput
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("安全密钥操作未完成，请检查设备、访问权限和触碰确认。")
	}
	if out.overflow {
		return "", invalidUSB
	}
	return strings.ReplaceAll(out.buf.String(), "\r\n", "\n"), nil
}
func (h usbTools) device(ctx context.Context) (string, error) {
	listing, err := h.run(ctx, h.token, "", "-L")
	if err != nil {
		return "", err
	}
	found := ""
	for line := range strings.SplitSeq(listing, "\n") {
		path, _, ok := strings.Cut(line, ": ")
		if !ok || !(strings.HasPrefix(path, "/dev/hidraw") || strings.HasPrefix(strings.ToLower(path), `\\?\hid#`)) {
			continue
		}
		if found != "" {
			return "", errors.New("请只连接本次要使用的 USB 安全密钥。")
		}
		found = path
	}
	if found == "" {
		return "", noUSB
	}
	return found, nil
}
func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
func (h usbTools) enroll(ctx context.Context, device string) (point, handle []byte, err error) {
	var challenge, user [32]byte
	rand.Read(challenge[:])
	rand.Read(user[:])
	input := strings.Join([]string{b64(challenge[:]), usbApplication, "SmallSSH", b64(user[:]), ""}, "\n")
	made, err := h.run(ctx, h.cred, input, "-M", "-q", "-u", device, "es256")
	if err != nil {
		return nil, nil, err
	}
	expectedID, err := attestedUSBID(made, challenge)
	if err != nil {
		return nil, nil, err
	}
	// libfido2 verifies the registration signature using that same certificate.
	verified, err := h.run(ctx, h.cred, made, "-V", "es256")
	if err != nil {
		return nil, nil, invalidUSB
	}
	id, key, ok := strings.Cut(verified, "\n")
	if !ok || id != expectedID {
		return nil, nil, invalidUSB
	}
	handle, err = base64.StdEncoding.DecodeString(id)
	if err != nil || len(handle) == 0 || len(handle) > 255 {
		return nil, nil, invalidUSB
	}
	block, rest := pem.Decode([]byte(key))
	if block == nil || block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, nil, invalidUSB
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, nil, invalidUSB
	}
	ec, ok := pub.(*ecdsa.PublicKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, nil, invalidUSB
	}
	return elliptic.Marshal(ec.Curve, ec.X, ec.Y), handle, nil
}
func attestedUSBID(made string, challenge [32]byte) (string, error) {
	fields := strings.Split(strings.TrimSpace(made), "\n")
	if len(fields) != 7 || fields[0] != b64(challenge[:]) || fields[1] != usbApplication || fields[2] != "fido-u2f" {
		return "", invalidUSB
	}
	der, err := base64.StdEncoding.DecodeString(fields[6])
	if err != nil {
		return "", invalidUSB
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil || cert.IsCA {
		return "", invalidUSB
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(usbRoots) {
		return "", invalidUSB
	}
	if _, err = cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		return "", invalidUSB
	}
	return fields[4], nil
}
func (h usbTools) sign(ctx context.Context, device string, handle, data []byte) (reply, error) {
	digest := sha256.Sum256(data)
	input := b64(digest[:]) + "\n" + usbApplication + "\n" + b64(handle) + "\n"
	output, err := h.run(ctx, h.assert, input, "-G", "-u", "-p", device)
	if err != nil {
		return reply{}, err
	}
	return usbAssertion(output, digest)
}
func usbAssertion(output string, digest [32]byte) (reply, error) {
	parts := strings.Split(strings.TrimSpace(output), "\n")
	if len(parts) != 4 || parts[0] != b64(digest[:]) || parts[1] != usbApplication {
		return reply{}, invalidUSB
	}
	auth, err := base64.StdEncoding.DecodeString(parts[2])
	rp := sha256.Sum256([]byte(usbApplication))
	// libfido2 encodes the 37-byte U2F authenticator data as a CBOR byte string.
	if err != nil || len(auth) != 39 || auth[0] != 0x58 || auth[1] != 37 || !bytes.Equal(auth[2:34], rp[:]) || auth[34] != 1 {
		return reply{}, invalidUSB
	}
	der, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil {
		return reply{}, invalidUSB
	}
	var pair struct{ R, S *big.Int }
	rest, err := asn1.Unmarshal(der, &pair)
	if err != nil || len(rest) != 0 || pair.R == nil || pair.S == nil || pair.R.Sign() <= 0 || pair.S.Sign() <= 0 || pair.R.BitLen() > 256 || pair.S.BitLen() > 256 {
		return reply{}, invalidUSB
	}
	signature := make([]byte, 64)
	pair.R.FillBytes(signature[:32])
	pair.S.FillBytes(signature[32:])
	return reply{Signature: signature, SKDetails: auth[34:], Authorization: "hardware_touch"}, nil
}
