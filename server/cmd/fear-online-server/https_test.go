package main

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
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

// selfSigned writes a throwaway certificate for 127.0.0.1 and returns the
// file paths and a pool that trusts it.
func selfSigned(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600)
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return certFile, keyFile, pool
}

func get(t *testing.T, client *http.Client, url string) string {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

func TestServesHTTPSAlongsideLocalHTTP(t *testing.T) {
	certFile, keyFile, pool := selfSigned(t)
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	app.Get("/base", func(c *fiber.Ctx) error { return c.SendString(c.BaseURL()) })
	defer app.Shutdown()

	tlsLn, err := httpsListener("0", certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	plainLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go app.Listener(tlsLn)
	go app.Listener(plainLn)

	_, tlsPort, _ := net.SplitHostPort(tlsLn.Addr().String())
	secure := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	// The launcher's URLs (config.xml) are built from BaseURL, so over HTTPS
	// they must come out as https.
	if got := get(t, secure, "https://127.0.0.1:"+tlsPort+"/base"); got != "https://127.0.0.1:"+tlsPort {
		t.Fatalf("BaseURL over TLS = %q", got)
	}
	if got := get(t, &http.Client{Timeout: 5 * time.Second}, "http://"+plainLn.Addr().String()+"/base"); got != "http://"+plainLn.Addr().String() {
		t.Fatalf("BaseURL over HTTP = %q", got)
	}

	// TLS 1.1 and older are refused.
	old := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MaxVersion: tls.VersionTLS11}}}
	if _, err := old.Get("https://127.0.0.1:" + tlsPort + "/base"); err == nil {
		t.Fatal("TLS 1.1 was accepted")
	}
}

func TestHTTPAddress(t *testing.T) {
	for _, c := range []struct {
		https, public bool
		want          string
	}{
		{false, false, ":8080"},
		{true, false, "127.0.0.1:8080"},
		{true, true, ":8080"},
	} {
		if got := httpAddress("8080", c.https, c.public); got != c.want {
			t.Errorf("httpAddress(https=%t, public=%t) = %s, want %s", c.https, c.public, got, c.want)
		}
	}
	if _, err := httpsListener("0", "missing.pem", "missing.key"); err == nil {
		t.Error("a missing certificate must fail at startup")
	}
}

func TestACMEListener(t *testing.T) {
	if got := splitDomains(" Play.Example.com, ,fear.example.org "); len(got) != 2 || got[0] != "play.example.com" || got[1] != "fear.example.org" {
		t.Fatalf("splitDomains = %v", got)
	}
	if _, err := acmeListener("0", nil, t.TempDir(), ""); err == nil {
		t.Fatal("no domains must be refused")
	}
	ln, err := acmeListener("0", []string{"play.example.com"}, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { c.(*tls.Conn).Handshake(); c.Close() }()
		}
	}()
	// A name that is not ours is refused locally, without asking Let's Encrypt.
	conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{ServerName: "other.example.com", InsecureSkipVerify: true})
	if err == nil {
		conn.Close()
		t.Fatal("a certificate was served for a domain that is not configured")
	}
}
