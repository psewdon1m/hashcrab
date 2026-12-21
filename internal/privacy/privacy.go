package privacy

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
)

type Protector struct {
	encryptionKey []byte
	currentHMAC   []byte
	previousHMAC  []byte
	keyEpoch      string
	previousEpoch string
	version       string
}

type ProtectedIP struct {
	Ciphertext                string
	Nonce                     string
	EncryptionKeyEpoch        string
	EndpointFingerprint       string
	PreviousBridgeFingerprint string
	FingerprintVersion        string
	KeyEpoch                  string
}

func New(encryptionKey, currentHMAC, previousHMAC []byte, keyEpoch, previousEpoch, version string) (*Protector, error) {
	if len(encryptionKey) != 32 {
		return nil, fmt.Errorf("encryption key must be 32 bytes, got %d", len(encryptionKey))
	}
	if len(currentHMAC) < 32 {
		return nil, errors.New("fingerprint key must be at least 32 bytes")
	}
	if len(previousHMAC) > 0 && len(previousHMAC) < 32 {
		return nil, errors.New("previous fingerprint key must be at least 32 bytes")
	}
	if keyEpoch == "" || version == "" {
		return nil, errors.New("key epoch and fingerprint version are required")
	}
	return &Protector{
		encryptionKey: append([]byte(nil), encryptionKey...),
		currentHMAC:   append([]byte(nil), currentHMAC...),
		previousHMAC:  append([]byte(nil), previousHMAC...),
		keyEpoch:      keyEpoch, previousEpoch: previousEpoch, version: version,
	}, nil
}

func DecodeKey(value string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("decode base64 key: %w", err)
	}
	return key, nil
}

func (p *Protector) Protect(requestID string, ip net.IP) (ProtectedIP, error) {
	if requestID == "" || ip == nil {
		return ProtectedIP{}, errors.New("request ID and IP are required")
	}
	block, err := aes.NewCipher(p.encryptionKey)
	if err != nil {
		return ProtectedIP{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return ProtectedIP{}, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return ProtectedIP{}, err
	}
	aad := []byte(requestID + "\x00" + p.keyEpoch)
	ciphertext := gcm.Seal(nil, nonce, []byte(ip.String()), aad)
	result := ProtectedIP{
		Ciphertext:          base64.StdEncoding.EncodeToString(ciphertext),
		Nonce:               base64.StdEncoding.EncodeToString(nonce),
		EncryptionKeyEpoch:  p.keyEpoch,
		EndpointFingerprint: fingerprint(p.currentHMAC, p.keyEpoch, ip),
		FingerprintVersion:  p.version,
		KeyEpoch:            p.keyEpoch,
	}
	if len(p.previousHMAC) > 0 {
		result.PreviousBridgeFingerprint = fingerprint(p.previousHMAC, p.previousEpoch, ip)
	}
	return result, nil
}

func (p *Protector) Unprotect(requestID string, value ProtectedIP) (net.IP, error) {
	if value.EncryptionKeyEpoch != p.keyEpoch {
		return nil, fmt.Errorf("unsupported encryption key epoch %q", value.EncryptionKeyEpoch)
	}
	ciphertext, err := base64.StdEncoding.DecodeString(value.Ciphertext)
	if err != nil {
		return nil, errors.New("invalid ciphertext encoding")
	}
	nonce, err := base64.StdEncoding.DecodeString(value.Nonce)
	if err != nil {
		return nil, errors.New("invalid nonce encoding")
	}
	block, err := aes.NewCipher(p.encryptionKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, []byte(requestID+"\x00"+p.keyEpoch))
	if err != nil {
		return nil, errors.New("decrypt private IP: authentication failed")
	}
	ip := net.ParseIP(string(plain))
	if ip == nil {
		return nil, errors.New("decrypted value is not an IP")
	}
	return ip, nil
}

func fingerprint(key []byte, epoch string, ip net.IP) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(epoch))
	mac.Write([]byte{0})
	mac.Write([]byte(ip.String()))
	return "hmac:" + hex.EncodeToString(mac.Sum(nil))
}
