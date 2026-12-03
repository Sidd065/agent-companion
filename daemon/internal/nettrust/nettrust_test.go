package nettrust

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A certificate authority of our own and a server certificate it signed for 127.0.0.1.
func testAuthority(t *testing.T) (caPEM []byte, server tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "agentc test authority"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
}

func TestAuthoritiesFromTheFileAreTrusted(t *testing.T) {
	caPEM, cert := testAuthority(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "reached")
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()

	// Without the file the server's certificate is nobody's: this is what the daemon met on a Mac.
	plain := &http.Client{Transport: &http.Transport{}, Timeout: 10 * time.Second}
	if res, err := plain.Get(srv.URL); err == nil {
		res.Body.Close()
		t.Fatal("a certificate signed by an unknown authority was accepted")
	}

	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	pool, err := Pool(file)
	if err != nil {
		t.Fatalf("Pool: %v", err)
	}
	tr := &http.Transport{}
	Apply(tr, pool)
	res, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Get(srv.URL)
	if err != nil {
		t.Fatalf("with the authority's certificate added: %v", err)
	}
	defer res.Body.Close()
	if b, _ := io.ReadAll(res.Body); string(b) != "reached" {
		t.Fatalf("body = %q", b)
	}
}

func TestAFileWithoutCertificatesIsAnError(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(empty, []byte("not a certificate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Pool(empty); err == nil {
		t.Fatal("a file with no certificate in it gave a pool")
	}
	if _, err := Pool(filepath.Join(dir, "missing.pem")); err == nil {
		t.Fatal("a file that is not there gave a pool")
	}
}

func TestOnlyMacOSNeedsTheFileRead(t *testing.T) {
	// Linux reads SSL_CERT_FILE by itself (and there it replaces the system's list, which is not ours to change).
	if got := fileFor("linux", "/etc/ssl/corp.pem"); got != "" {
		t.Fatalf("linux: %q", got)
	}
	if got := fileFor("darwin", "/etc/ssl/corp.pem"); got != "/etc/ssl/corp.pem" {
		t.Fatalf("darwin: %q", got)
	}
	if got := fileFor("darwin", ""); got != "" {
		t.Fatalf("darwin, variable not set: %q", got)
	}
}

func TestNothingChangesUntilSomethingIsInstalled(t *testing.T) {
	if cfg := TLSConfig(); cfg != nil {
		t.Fatalf("TLSConfig() = %+v before anything was installed", cfg)
	}
}
