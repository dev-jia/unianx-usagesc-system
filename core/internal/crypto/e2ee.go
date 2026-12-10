package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	Magic                = "USAGSC01"
	AlgPBKDF2AES256GCM   = byte(0x01)
	SaltSize             = 16
	NonceSize            = 12
	HeaderSize           = 41 // 8B magic + 1B alg + 4B uint32BE iter + 16B salt + 12B nonce
	GCMTagSize           = 16
	DefaultIterations    = uint32(600000)
	MinIterations        = uint32(1000)
	MaxIterations        = uint32(5000000)
	keyCheckPlaintext    = "usagesc-key-check-v1"
)

var (
	ErrEmptyPassphrase      = errors.New("e2ee passphrase cannot be empty")
	ErrInvalidEnvelope      = errors.New("invalid USAGSC01 encrypted envelope")
	ErrUnsupportedAlgorithm = errors.New("unsupported USAGSC01 algorithm")
	ErrInvalidIterations    = errors.New("invalid PBKDF2 iteration count")
	ErrWrongPassphrase      = errors.New("wrong passphrase or corrupted ciphertext")
)

// Encrypt encrypts plaintext into the USAGSC01 binary envelope using DefaultIterations.
func Encrypt(plaintext []byte, passphrase string) ([]byte, error) {
	return EncryptWithIterations(plaintext, passphrase, DefaultIterations)
}

// EncryptWithIterations encrypts plaintext into the USAGSC01 binary envelope with the given PBKDF2 iterations.
func EncryptWithIterations(plaintext []byte, passphrase string, iterations uint32) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrEmptyPassphrase
	}
	if iterations < MinIterations || iterations > MaxIterations {
		return nil, fmt.Errorf("%w: %d", ErrInvalidIterations, iterations)
	}

	header := make([]byte, HeaderSize)
	copy(header[:8], Magic)
	header[8] = AlgPBKDF2AES256GCM
	binary.BigEndian.PutUint32(header[9:13], iterations)

	salt := header[13:29]
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}
	nonce := header[29:41]
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}

	key, err := pbkdf2.Key(sha256.New, passphrase, salt, int(iterations), 32)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("aes-gcm: %w", err)
	}

	// Authenticate the entire 41-byte header as GCM AAD to prevent header tampering.
	out := gcm.Seal(header, nonce, plaintext, header)
	return out, nil
}

// Decrypt validates and decrypts a USAGSC01 binary envelope using passphrase.
func Decrypt(envelope []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrEmptyPassphrase
	}
	if len(envelope) < HeaderSize+GCMTagSize {
		return nil, ErrInvalidEnvelope
	}
	if string(envelope[:8]) != Magic {
		return nil, ErrInvalidEnvelope
	}
	if envelope[8] != AlgPBKDF2AES256GCM {
		return nil, fmt.Errorf("%w: 0x%02x", ErrUnsupportedAlgorithm, envelope[8])
	}

	iter := binary.BigEndian.Uint32(envelope[9:13])
	if iter < MinIterations || iter > MaxIterations {
		return nil, fmt.Errorf("%w: %d", ErrInvalidIterations, iter)
	}

	header := envelope[:HeaderSize]
	salt := envelope[13:29]
	nonce := envelope[29:41]
	ciphertext := envelope[HeaderSize:]

	key, err := pbkdf2.Key(sha256.New, passphrase, salt, int(iter), 32)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("aes-gcm: %w", err)
	}

	plain, err := gcm.Open(nil, nonce, ciphertext, header)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWrongPassphrase, err)
	}
	return plain, nil
}

// ComputeKeyCheck encrypts the fixed verification marker using DefaultIterations for fast passphrase verification in meta.json.
func ComputeKeyCheck(passphrase string) (string, error) {
	return ComputeKeyCheckWithIterations(passphrase, DefaultIterations)
}

// ComputeKeyCheckWithIterations encrypts the fixed verification marker using the specified iteration count.
func ComputeKeyCheckWithIterations(passphrase string, iterations uint32) (string, error) {
	env, err := EncryptWithIterations([]byte(keyCheckPlaintext), passphrase, iterations)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(env), nil
}

// VerifyKeyCheck verifies passphrase against the encrypted key_check string stored in meta.json.
func VerifyKeyCheck(passphrase, keyCheckB64 string) error {
	if passphrase == "" {
		return ErrEmptyPassphrase
	}
	raw, err := base64.StdEncoding.DecodeString(keyCheckB64)
	if err != nil {
		return ErrWrongPassphrase
	}
	plain, err := Decrypt(raw, passphrase)
	if err != nil || string(plain) != keyCheckPlaintext {
		return ErrWrongPassphrase
	}
	return nil
}
