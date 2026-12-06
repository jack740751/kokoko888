package cert

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"testing"
	"time"
)

func TestEnsureGeneratesValidCert(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, err := Ensure(dir, "alibabacloud.com")
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatalf("LoadX509KeyPair: %v", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	if leaf.Subject.CommonName != "alibabacloud.com" {
		t.Fatalf("CN = %s", leaf.Subject.CommonName)
	}
	found := false
	for _, n := range leaf.DNSNames {
		if n == "alibabacloud.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("SAN missing domain: %v", leaf.DNSNames)
	}
	if time.Until(leaf.NotAfter) < 9*365*24*time.Hour {
		t.Fatalf("validity too short: %v", leaf.NotAfter)
	}
	// Key file must be 0600.
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key perms = %v, want 0600", info.Mode().Perm())
	}
}

func TestEnsureReusesExistingCert(t *testing.T) {
	dir := t.TempDir()
	certPath, _, err := Ensure(dir, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(certPath)
	// Second call must not regenerate.
	if _, _, err := Ensure(dir, "example.com"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(certPath)
	if string(before) != string(after) {
		t.Fatal("cert was regenerated unexpectedly")
	}
}

func TestEnsureRegeneratesOnDomainChange(t *testing.T) {
	dir := t.TempDir()
	certPath, _, err := Ensure(dir, "a.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Ensure(dir, "b.example.com"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(certPath)
	block, _ := pem.Decode(data)
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if leaf.Subject.CommonName != "b.example.com" {
		t.Fatalf("CN = %s, want b.example.com", leaf.Subject.CommonName)
	}
}

func TestEnsureEmptyDomain(t *testing.T) {
	if _, _, err := Ensure(t.TempDir(), ""); err == nil {
		t.Fatal("expected error for empty domain")
	}
}
