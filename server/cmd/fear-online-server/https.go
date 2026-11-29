package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"strings"

	"golang.org/x/crypto/acme/autocert"
)

// HTTPS for the launcher endpoints. The launcher's login request carries the
// player's Steam ID and Steam session ticket, and the answer carries the
// one-time game login code; over plain HTTP anyone on the path can read both.
//
// Automatic certificates (recommended for a public server): set ACME_DOMAINS
// to the server's domain name(s) and ACME_ACCEPT_TOS=1 (agreeing to Let's
// Encrypt's subscriber agreement). The server then gets and renews a Let's
// Encrypt certificate by itself, answering the TLS-ALPN-01 challenge on the
// HTTPS port, which must therefore be 443 as seen from the internet. The
// domain's DNS must point at this server. Certificates are kept in
// ACME_CACHE_DIR (default "certs"); ACME_EMAIL (optional) gets expiry notices.
//
// Or set HTTPS_PORT, TLS_CERT_FILE and TLS_KEY_FILE to serve HTTPS. The
// certificate must be one the players' Windows trusts (for example a Let's
// Encrypt certificate for the server's domain), because the launcher refuses
// untrusted certificates. While HTTPS is on, plain HTTP is only served on
// 127.0.0.1 (local admin endpoints and a launcher on this machine) unless
// HTTP_PUBLIC=1.

// httpsListener opens a TLS listener (TLS 1.2 or newer) on port with the
// given certificate and key files.
func httpsListener(port, certFile, keyFile string) (net.Listener, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load TLS certificate: %w", err)
	}
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return nil, err
	}
	return tls.NewListener(ln, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}), nil
}

// httpAddress is where plain HTTP listens: everywhere, or only on loopback
// once HTTPS carries the public traffic.
func httpAddress(port string, httpsOn, httpPublic bool) string {
	if httpsOn && !httpPublic {
		return "127.0.0.1:" + port
	}
	return ":" + port
}

// acmeListener opens a TLS listener whose certificates come from Let's
// Encrypt for the given domains only.
func acmeListener(port string, domains []string, cacheDir, email string) (net.Listener, error) {
	if len(domains) == 0 {
		return nil, fmt.Errorf("no ACME domains")
	}
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		HostPolicy: autocert.HostWhitelist(domains...),
		Cache:      autocert.DirCache(cacheDir),
		Email:      email,
	}
	cfg := m.TLSConfig() // includes the acme-tls/1 protocol for the challenge
	cfg.MinVersion = tls.VersionTLS12
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return nil, err
	}
	return tls.NewListener(ln, cfg), nil
}

// splitDomains reads a comma-separated domain list.
func splitDomains(v string) []string {
	var out []string
	for _, d := range strings.Split(v, ",") {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			out = append(out, d)
		}
	}
	return out
}
