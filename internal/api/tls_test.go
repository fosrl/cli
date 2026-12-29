package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"software.sslmate.com/src/go-pkcs12"
)

func generateTestMTLSBundle(t *testing.T) (serverTLS *tls.Config, p12Path string) {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test mTLS CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate server key: %v", err)
	}
	serverTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTmpl, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create server cert: %v", err)
	}

	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	clientTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "test-client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTmpl, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create client cert: %v", err)
	}
	clientCert, err := x509.ParseCertificate(clientDER)
	if err != nil {
		t.Fatalf("parse client cert: %v", err)
	}

	p12Bytes, err := pkcs12.Passwordless.Encode(clientKey, clientCert, []*x509.Certificate{caCert}, "")
	if err != nil {
		t.Fatalf("encode PKCS12: %v", err)
	}
	p12Path = filepath.Join(t.TempDir(), "client.p12")
	if err := os.WriteFile(p12Path, p12Bytes, 0o600); err != nil {
		t.Fatalf("write PKCS12: %v", err)
	}

	clientCAs := x509.NewCertPool()
	clientCAs.AddCert(caCert)

	serverTLS = &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{serverDER, caDER},
			PrivateKey:  serverKey,
		}},
		ClientCAs:  clientCAs,
		ClientAuth: tls.RequireAndVerifyClientCert,
	}
	return serverTLS, p12Path
}

func TestCheckHealthWithMTLSClientCert(t *testing.T) {
	serverTLS, p12Path := generateTestMTLSBundle(t)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "client certificate required", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	srv.TLS = serverTLS
	srv.StartTLS()
	t.Cleanup(srv.Close)

	// Without a client certificate, CheckHealth must fail against an mTLS server.
	plainClient, err := NewClient(ClientConfig{BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient without cert: %v", err)
	}
	if ok, err := plainClient.CheckHealth(); ok || err == nil {
		t.Fatalf("expected CheckHealth without client cert to fail, got ok=%v err=%v", ok, err)
	}

	// With SetTLSClientCert, CheckHealth must present the PKCS12 client cert and succeed.
	mtlsClient, err := NewClient(ClientConfig{BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := mtlsClient.SetTLSClientCert(p12Path); err != nil {
		t.Fatalf("SetTLSClientCert: %v", err)
	}
	ok, err := mtlsClient.CheckHealth()
	if err != nil || !ok {
		t.Fatalf("CheckHealth with mTLS client cert failed: ok=%v err=%v", ok, err)
	}
}

func TestSetTLSClientCertInvalidPath(t *testing.T) {
	client, err := NewClient(ClientConfig{BaseURL: "https://example.com"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := client.SetTLSClientCert(filepath.Join(t.TempDir(), "missing.p12")); err == nil {
		t.Fatal("expected error for missing PKCS12 file, got nil")
	}
}
