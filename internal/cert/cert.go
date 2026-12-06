// Package cert generates and manages the self-signed TLS certificate
// used by the AnyTLS inbound when the panel cert_mode is "self".
package cert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// Paths returns the cert/key file paths inside dataDir.
func Paths(dataDir string) (certPath, keyPath string) {
	return filepath.Join(dataDir, "cert.pem"), filepath.Join(dataDir, "key.pem")
}

// Ensure makes sure a valid self-signed cert for domain exists in dataDir.
// An existing cert is reused when it covers domain and is not near expiry.
// Returns the cert and key file paths.
func Ensure(dataDir, domain string) (string, string, error) {
	if domain == "" {
		return "", "", errors.New("cert: empty domain")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", "", err
	}
	certPath, keyPath := Paths(dataDir)
	if ok := reusable(certPath, domain); ok {
		if _, err := os.Stat(keyPath); err == nil {
			return certPath, keyPath, nil
		}
	}
	if err := generate(certPath, keyPath, domain); err != nil {
		return "", "", err
	}
	return certPath, keyPath, nil
}

func reusable(certPath, domain string) bool {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return false
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return false
	}
	crt, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	if time.Until(crt.NotAfter) < 30*24*time.Hour {
		return false
	}
	if crt.Subject.CommonName == domain {
		return true
	}
	for _, name := range crt.DNSNames {
		if name == domain {
			return true
		}
	}
	return false
}

func generate(certPath, keyPath, domain string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("cert: generate key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: domain},
		DNSNames:     []string{domain},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(10 * 365 * 24 * time.Hour), // 10 years
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return fmt.Errorf("cert: create certificate: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return err
	}
	return nil
}
