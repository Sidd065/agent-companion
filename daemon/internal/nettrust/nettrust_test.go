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
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A certificate authority of our own and a server certificate it signed for 127.0.0.1.
func testAuthority(t *testing.T) (caPEM []byte, server tls.Certificate) {
	t.Helper()
	return testAuthorityFor(t, "")
}

// The same, with the server certificate for a name instead ("" for the address 127.0.0.1).
func testAuthorityFor(t *testing.T, dnsName string) (caPEM []byte, server tls.Certificate) {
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
	}
	if dnsName != "" {
		leafTmpl.Subject = pkix.Name{CommonName: dnsName}
		leafTmpl.DNSNames = []string{dnsName}
	} else {
		leafTmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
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

// The case the variable is for: a named server, reached through a proxy, whose certificate comes from an
// authority only the file knows. (The first test reaches an address directly.) It also has to be quick: the
// system is asked first on a Mac, and must not sit on a certificate it does not know.
func TestANamedServerBehindAProxy(t *testing.T) {
	const name = "models.agentc-test.example"
	caPEM, cert := testAuthorityFor(t, name)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "reached")
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	target := srv.Listener.Addr().String()

	// A proxy that answers CONNECT for any name by connecting to the test server.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT only", http.StatusBadRequest)
			return
		}
		up, err := net.DialTimeout("tcp", target, 5*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, _ := w.(http.Hijacker)
		down, _, err := hj.Hijack()
		if err != nil {
			up.Close()
			return
		}
		_, _ = io.WriteString(down, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() { _, _ = io.Copy(up, down); up.Close() }()
		go func() { _, _ = io.Copy(down, up); down.Close() }()
	}))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)

	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	pool, err := Pool(file)
	if err != nil {
		t.Fatalf("Pool: %v", err)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	Apply(tr, pool)
	began := time.Now()
	res, err := (&http.Client{Transport: tr, Timeout: 60 * time.Second}).Get("https://" + name + "/")
	took := time.Since(began)
	if err != nil {
		t.Fatalf("after %s: %v", took.Round(time.Millisecond), err)
	}
	defer res.Body.Close()
	if b, _ := io.ReadAll(res.Body); string(b) != "reached" {
		t.Fatalf("body = %q", b)
	}
	t.Logf("reached in %s", took.Round(time.Millisecond))
	if took > 10*time.Second {
		t.Fatalf("it took %s to accept a certificate from an authority in the file", took.Round(time.Millisecond))
	}

	// And the name still has to match: the same certificate is not accepted for another server.
	if res, err := (&http.Client{Transport: tr, Timeout: 30 * time.Second}).Get("https://other.agentc-test.example/"); err == nil {
		res.Body.Close()
		t.Fatal("a certificate for one name was accepted for another")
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
