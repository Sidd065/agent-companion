// Package nettrust makes the daemon accept, on macOS, the extra certificate
// authorities the user names in SSL_CERT_FILE, as it does on Linux.
//
// SSL_CERT_FILE is how a program is told to accept the certificate of a
// company proxy that inspects traffic (or of a test server). On Linux Go reads
// it by itself. On macOS Go asks the system and ignores the variable, while
// the programs the daemon starts (codex, git, curl) honour it there too. With
// a setup that works for everything else, the daemon alone could not reach
// OpenRouter on a Mac.
//
// The authorities in the file are added to the ones the system trusts; nothing
// the system trusts is taken away.
package nettrust

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sync"
)

var (
	mu    sync.Mutex
	extra *x509.CertPool // nil until Install added something
)

// Pool returns what the system trusts plus the certificates in file (PEM).
func Pool(file string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no certificate", file)
	}
	return pool, nil
}

// fileFor returns the file to add for this system: none where Go reads the
// variable by itself.
func fileFor(goos, env string) string {
	if goos != "darwin" {
		return ""
	}
	return env
}

// Install adds the authorities named by SSL_CERT_FILE to what the daemon's
// own connections trust. It does nothing on Linux, or when the variable is not
// set. An unreadable file is reported and otherwise ignored: the system's own
// authorities still apply.
func Install() error {
	file := fileFor(runtime.GOOS, os.Getenv("SSL_CERT_FILE"))
	if file == "" {
		return nil
	}
	pool, err := Pool(file)
	if err != nil {
		return fmt.Errorf("SSL_CERT_FILE: %w", err)
	}
	tr, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return errors.New("SSL_CERT_FILE: the default transport was replaced")
	}
	mu.Lock()
	defer mu.Unlock()
	extra = pool
	Apply(tr, pool)
	return nil
}

// Apply makes a transport trust pool.
func Apply(tr *http.Transport, pool *x509.CertPool) {
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{}
	}
	tr.TLSClientConfig.RootCAs = pool
}

// TLSConfig is for the connections that do not use the default transport: nil
// (the system's authorities, as before) unless Install added some.
func TLSConfig() *tls.Config {
	mu.Lock()
	defer mu.Unlock()
	if extra == nil {
		return nil
	}
	return &tls.Config{RootCAs: extra}
}
