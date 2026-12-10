package crypto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestEncryptDecryptDefaultIterationsAndHeader(t *testing.T) {
	pass := "correct-horse-battery-staple"
	plain := []byte(`{"id":"evt1","ts":1796865120000,"model":"claude-sonnet-4-5"}`)

	env1, err := Encrypt(plain, pass)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	env2, err := Encrypt(plain, pass)
	if err != nil {
		t.Fatalf("Encrypt 2 failed: %v", err)
	}

	if len(env1) != HeaderSize+len(plain)+GCMTagSize {
		t.Fatalf("unexpected envelope length %d, want %d", len(env1), HeaderSize+len(plain)+GCMTagSize)
	}
	if string(env1[:8]) != Magic {
		t.Fatalf("magic = %q, want %q", string(env1[:8]), Magic)
	}
	if env1[8] != AlgPBKDF2AES256GCM {
		t.Fatalf("alg = 0x%02x, want 0x01", env1[8])
	}
	if gotIter := binary.BigEndian.Uint32(env1[9:13]); gotIter != DefaultIterations {
		t.Fatalf("iterations = %d, want %d", gotIter, DefaultIterations)
	}
	if bytes.Equal(env1[13:29], env2[13:29]) {
		t.Fatalf("expected random salt per encryption")
	}
	if bytes.Equal(env1[29:41], env2[29:41]) {
		t.Fatalf("expected random nonce per encryption")
	}

	got, err := Decrypt(env1, pass)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("decrypted mismatch: got %q, want %q", got, plain)
	}
}

func TestDecryptEmptyPlaintextAndTamperRejection(t *testing.T) {
	pass := "test-passphrase-123"
	env, err := EncryptWithIterations([]byte{}, pass, MinIterations)
	if err != nil {
		t.Fatalf("Encrypt empty failed: %v", err)
	}
	got, err := Decrypt(env, pass)
	if err != nil {
		t.Fatalf("Decrypt empty failed: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty plaintext, got %d bytes", len(got))
	}

	sample, err := EncryptWithIterations([]byte("sensitive-shard-payload"), pass, MinIterations)
	if err != nil {
		t.Fatal(err)
	}

	// Flip 1 bit in every header/payload region (Magic, Alg, Iter/AAD, Salt, Nonce, Tag).
	regions := []struct {
		name string
		idx  int
	}{
		{"magic", 2},
		{"alg", 8},
		{"iterations_aad", 11},
		{"salt", 20},
		{"nonce", 35},
		{"ciphertext", HeaderSize + 2},
		{"gcm_tag", len(sample) - 1},
	}
	for _, r := range regions {
		tampered := append([]byte(nil), sample...)
		tampered[r.idx] ^= 0x01
		if _, err := Decrypt(tampered, pass); err == nil {
			t.Fatalf("expected tamper in %s (byte %d) to fail decryption", r.name, r.idx)
		}
	}

	if _, err := Decrypt(sample, "wrong-pass"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase, got %v", err)
	}
}

func TestKeyCheckFastReject(t *testing.T) {
	pass := "sync-pass-987654"
	check, err := ComputeKeyCheckWithIterations(pass, MinIterations)
	if err != nil {
		t.Fatalf("ComputeKeyCheckWithIterations: %v", err)
	}
	if err := VerifyKeyCheck(pass, check); err != nil {
		t.Fatalf("VerifyKeyCheck valid failed: %v", err)
	}
	if err := VerifyKeyCheck("wrong-passphrase", check); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase on wrong passphrase, got %v", err)
	}
	if err := VerifyKeyCheck(pass, "not-valid-b64!!!"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase on malformed key_check, got %v", err)
	}
}
