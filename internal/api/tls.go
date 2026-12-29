package api

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"time"

	"software.sslmate.com/src/go-pkcs12"
)

// loadClientCertificate loads a PKCS12 client certificate bundle (matching olm's
// --tls-client-cert format) and returns a tls.Config that presents it.
func loadClientCertificate(p12Path string) (*tls.Config, error) {
	p12Data, err := os.ReadFile(p12Path)
	if err != nil {
		return nil, fmt.Errorf("failed to read PKCS12 file: %w", err)
	}

	privateKey, certificate, caCerts, err := pkcs12.DecodeChain(p12Data, "")
	if err != nil {
		return nil, fmt.Errorf("failed to decode PKCS12: %w", err)
	}

	chain := make([][]byte, 0, 1+len(caCerts))
	chain = append(chain, certificate.Raw)
	for _, caCert := range caCerts {
		chain = append(chain, caCert.Raw)
	}

	cert := tls.Certificate{
		Certificate: chain,
		PrivateKey:  privateKey,
		Leaf:        certificate,
	}

	rootCAs, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("failed to load system cert pool: %w", err)
	}
	if rootCAs == nil {
		rootCAs = x509.NewCertPool()
	}
	for _, caCert := range caCerts {
		rootCAs.AddCert(caCert)
	}

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      rootCAs,
	}, nil
}

// SetTLSClientCert configures a PKCS12 client certificate on the API client for mTLS.
func (c *Client) SetTLSClientCert(p12Path string) error {
	if p12Path == "" {
		return nil
	}
	tlsCfg, err := loadClientCertificate(p12Path)
	if err != nil {
		return err
	}
	if c.HTTPClient == nil {
		c.HTTPClient = &HTTPClient{Timeout: 30 * time.Second}
	}
	c.HTTPClient.TLSConfig = tlsCfg
	return nil
}

// newHTTPClient returns an *http.Client with the requested timeout and any
// configured TLS settings applied.
func (h *HTTPClient) newHTTPClient(timeout time.Duration) *http.Client {
	if h == nil || h.TLSConfig == nil {
		return &http.Client{Timeout: timeout}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = h.TLSConfig.Clone()
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}
}
