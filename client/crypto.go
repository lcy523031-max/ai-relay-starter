package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
)

const DefaultKDFIterations = 310000

type DerivedKeys struct {
	AuthKeyHex  string
	VaultEncKey []byte
}

func deriveKeys(passphrase string, saltHex string, iterations int) (*DerivedKeys, error) {
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return nil, err
	}
	masterKey, err := pbkdf2.Key(sha256.New, passphrase, salt, iterations, 32)
	if err != nil {
		return nil, err
	}
	authMac := hmac.New(sha256.New, masterKey)
	authMac.Write([]byte("relay-auth-key"))
	authKey := authMac.Sum(nil)

	encMac := hmac.New(sha256.New, masterKey)
	encMac.Write([]byte("relay-vault-enc-key"))
	vaultEncKey := encMac.Sum(nil)

	return &DerivedKeys{
		AuthKeyHex:  hex.EncodeToString(authKey),
		VaultEncKey: vaultEncKey,
	}, nil
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, err
	}
	return b, nil
}

func encryptJSON(key []byte, v any) (ciphertextB64 string, nonceB64 string, err error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return "", "", err
	}
	ct := gcm.Seal(nil, nonce, plain, nil)
	return base64.StdEncoding.EncodeToString(ct), base64.StdEncoding.EncodeToString(nonce), nil
}

func decryptJSON(key []byte, ciphertextB64 string, nonceB64 string, out any) error {
	ct, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		return err
	}
	nonce, err := base64.StdEncoding.DecodeString(nonceB64)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return errors.New("decryption failed (wrong passphrase or log key)")
	}
	return json.Unmarshal(plain, out)
}
