package botapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	neturl "net/url"
	"strings"
	"sync"

	"telesrv/internal/domain"
)

// setWebhook's certificate and ip_address (telegram-bot-api
// process_set_webhook_query, WebhookActor): an uploaded certificate is the
// only trust anchor for that webhook (SslCtx::create(cert_path, VerifyPeer::On)),
// and ip_address is dialled instead of resolving the URL host. The
// public-address check still applies to ip_address unless private webhook
// networks are allowed.

const maxWebhookCertificateBytes = 64 << 10

// webhookCertificateFromRequest returns the uploaded certificate, or nil when
// none was uploaded. A certificate given as a plain string is ignored, like
// Telegram does: it must be an InputFile.
func webhookCertificateFromRequest(raw string, files map[string]uploadedFile) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	field := "certificate"
	if name, ok := strings.CutPrefix(raw, "attach://"); ok {
		field = name
	}
	file, found := files[field]
	if !found || len(file.Bytes) == 0 {
		return nil, nil
	}
	if len(file.Bytes) > maxWebhookCertificateBytes {
		return nil, errors.New("CERTIFICATE_TOO_BIG")
	}
	if _, err := parseWebhookCertificates(file.Bytes); err != nil {
		return nil, errors.New("CERTIFICATE_INVALID")
	}
	return append([]byte(nil), file.Bytes...), nil
}

// parseWebhookCertificates accepts PEM (one or more CERTIFICATE blocks) or DER.
func parseWebhookCertificates(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, cert)
	}
	if len(certs) == 0 {
		der, err := x509.ParseCertificates(data)
		if err != nil {
			return nil, err
		}
		certs = der
	}
	if len(certs) == 0 {
		return nil, errors.New("no certificate")
	}
	return certs, nil
}

// webhookCustomTLS trusts only the uploaded certificates. Hostname checking
// also accepts the legacy subject CN when the certificate has no SANs, which
// is what the usual "openssl req -x509 -subj /CN=host" self-signed
// certificate from Telegram's own guide looks like and what Telegram accepts.
func webhookCustomTLS(certs []*x509.Certificate, host string) *tls.Config {
	roots := x509.NewCertPool()
	for _, cert := range certs {
		roots.AddCert(cert)
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: host,
		// Verification is done in VerifyConnection against the uploaded
		// certificate instead of the system roots.
		InsecureSkipVerify: true, //nolint:gosec
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("webhook presented no certificate")
			}
			leaf := state.PeerCertificates[0]
			pinned := false
			for _, cert := range certs {
				if bytes.Equal(cert.Raw, leaf.Raw) {
					pinned = true
					break
				}
			}
			if !pinned {
				intermediates := x509.NewCertPool()
				for _, cert := range state.PeerCertificates[1:] {
					intermediates.AddCert(cert)
				}
				if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates}); err != nil {
					return fmt.Errorf("webhook certificate is not signed by the uploaded certificate: %w", err)
				}
			}
			if leaf.VerifyHostname(host) == nil {
				return nil
			}
			if len(leaf.DNSNames) == 0 && len(leaf.IPAddresses) == 0 && strings.EqualFold(leaf.Subject.CommonName, host) {
				return nil
			}
			return fmt.Errorf("webhook certificate is not valid for %s", host)
		},
	}
}

type webhookClientCache struct {
	mu      sync.Mutex
	clients map[int64]cachedWebhookClient
}

type cachedWebhookClient struct {
	key    [32]byte
	client *http.Client
}

// clientFor returns the HTTP client for one webhook: the shared one, or one
// built for its certificate / ip_address (cached per bot so connections are
// reused between deliveries).
func (d *webhookDispatcher) clientFor(config domain.BotAPIWebhook) (*http.Client, error) {
	if len(config.Certificate) == 0 && config.IPAddress == "" {
		return d.client, nil
	}
	hash := sha256.New()
	hash.Write(config.Certificate)
	hash.Write([]byte{0})
	hash.Write([]byte(config.IPAddress))
	hash.Write([]byte{0})
	hash.Write([]byte(config.URL))
	var key [32]byte
	copy(key[:], hash.Sum(nil))
	d.custom.mu.Lock()
	defer d.custom.mu.Unlock()
	if cached, ok := d.custom.clients[config.BotUserID]; ok {
		if cached.key == key {
			return cached.client, nil
		}
		cached.client.CloseIdleConnections()
	}
	client, err := webhookClientForConfig(d.allowPrivate, config)
	if err != nil {
		return nil, err
	}
	if d.custom.clients == nil {
		d.custom.clients = make(map[int64]cachedWebhookClient)
	}
	d.custom.clients[config.BotUserID] = cachedWebhookClient{key: key, client: client}
	return client, nil
}

func webhookClientForConfig(allowPrivate bool, config domain.BotAPIWebhook) (*http.Client, error) {
	client := webhookHTTPClient(allowPrivate)
	transport := client.Transport.(*http.Transport)
	if config.IPAddress != "" {
		ip := net.ParseIP(config.IPAddress)
		if ip == nil {
			return nil, errors.New("invalid webhook ip_address")
		}
		dial := transport.DialContext
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			return dial(ctx, network, net.JoinHostPort(ip.String(), port))
		}
	}
	if len(config.Certificate) > 0 {
		certs, err := parseWebhookCertificates(config.Certificate)
		if err != nil {
			return nil, fmt.Errorf("Can't create an SSL connection: %w", err)
		}
		u, err := neturl.Parse(config.URL)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = webhookCustomTLS(certs, u.Hostname())
	}
	return client, nil
}
