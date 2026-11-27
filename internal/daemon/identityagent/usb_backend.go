package identityagent

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"time"

	"sshclient/internal/platform/privatefs"
	"sshclient/internal/shared/identitymodel"
)

var missingUSBTools = errors.New("使用 USB 安全密钥需要系统安装 libfido2 工具。")

type usbRecord struct {
	Key    nativeKey
	Handle []byte
}
type usbBackend struct {
	file  string
	proof func([]byte) ([]byte, error)
	audit func(identitymodel.AuditEvent) error
	tools func() (usbTools, error)
	gate  chan struct{}
}

func (b *usbBackend) availability(ctx context.Context) error {
	h, err := b.tools()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	_, err = h.device(ctx)
	return err
}
func (b *usbBackend) Close() error                                    { return nil }
func (b *usbBackend) setAudit(f func(identitymodel.AuditEvent) error) { b.audit = f }
func (b *usbBackend) records() (cipher.AEAD, []usbRecord, error) {
	key, err := b.proof([]byte("smallssh/usb-identity-records/v1"))
	if err != nil {
		return nil, nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, nil, err
	}
	raw, err := privatefs.ReadFile(b.file, 2<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return aead, nil, nil
	}
	if err != nil {
		return nil, nil, errors.New("USB 密钥记录读取失败")
	}
	plain, err := aead.Open(nil, nil, raw, nil)
	if err != nil {
		return nil, nil, errors.New("USB 密钥记录验证失败")
	}
	defer clear(plain)
	var records []usbRecord
	err = json.Unmarshal(plain, &records)
	return aead, records, err
}
func (b *usbBackend) save(aead cipher.AEAD, records []usbRecord) error {
	plain, err := json.Marshal(records)
	if err != nil {
		return err
	}
	defer clear(plain)
	return privatefs.WriteFileAtomic(b.file, aead.Seal(nil, nil, plain, nil))
}
func (b *usbBackend) commit(aead cipher.AEAD, before, after []usbRecord, kind string, k nativeKey) error {
	if err := b.save(aead, after); err != nil {
		return err
	}
	if b.audit == nil {
		return nil
	}
	var id [16]byte
	rand.Read(id[:])
	err := b.audit(identitymodel.AuditEvent{ID: hex.EncodeToString(id[:]), Time: time.Now().UnixMilli(), Event: kind, Key: k.ID, Name: k.Name, Authorization: "hardware_touch"})
	if err != nil {
		return errors.Join(err, b.save(aead, before))
	}
	return nil
}
func (b *usbBackend) call(ctx context.Context, c command) (reply, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	select {
	case b.gate <- struct{}{}:
		defer func() { <-b.gate }()
	case <-ctx.Done():
		return reply{}, ctx.Err()
	}
	aead, records, err := b.records()
	if err != nil {
		return reply{}, err
	}
	h, toolErr := b.tools()
	if c.Action == "list" {
		r := reply{Supported: toolErr == nil || len(records) > 0}
		for _, record := range records {
			r.Keys = append(r.Keys, record.Key)
		}
		return r, nil
	}
	if c.Action == "clear" {
		return reply{}, nil
	}
	if c.Action == "create" {
		if c.Authentication != "touch" || len(records) >= 1024 {
			return reply{}, errors.New("USB 安全密钥要求每次触碰确认，最多可保存 1024 把。")
		}
		if toolErr != nil {
			return reply{}, toolErr
		}
		device, err := h.device(ctx)
		if err != nil {
			return reply{}, err
		}
		point, handle, err := h.enroll(ctx, device)
		if err != nil {
			return reply{}, err
		}
		if err = ctx.Err(); err != nil {
			return reply{}, err
		}
		var id [16]byte
		rand.Read(id[:])
		k := nativeKey{ID: hex.EncodeToString(id[:]), Name: c.Name, Public: point, Authentication: "touch", Application: usbApplication}
		return reply{}, b.commit(aead, records, append(records, usbRecord{k, handle}), "ssh_key_created", k)
	}
	for i, r := range records {
		if r.Key.ID != c.Key {
			continue
		}
		switch c.Action {
		case "delete":
			return reply{}, b.commit(aead, records, slices.Delete(slices.Clone(records), i, i+1), "ssh_key_deleted", r.Key)
		case "sign":
			if toolErr != nil {
				return reply{}, toolErr
			}
			device, err := h.device(ctx)
			if err != nil {
				return reply{}, err
			}
			return h.sign(ctx, device, r.Handle, c.Data)
		}
	}
	return reply{}, errors.New("找不到指定的 USB 密钥或该操作不受支持。")
}
